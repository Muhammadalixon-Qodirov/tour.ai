package pricing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Uzum — eng katta market. Ochiq API yo'q: web ilova GraphQL (graphql.uzum.uz, makeSearch) ni anonim Bearer token
// bilan chaqiradi. Token ~12 soatda eskiradi, shuning uchun sozlamadan (UZUM_BEARER) yoki admin orqali olinadi;
// bo'sh yoki muddati o'tgan bo'lsa Uzum o'tkazib yuboriladi. So'rov market-fetch yordamchisi orqali (brauzer TLS izi).

var uzumCfg = struct {
	mu                            sync.RWMutex
	bearer, clientName, clientVer string
	expiry                        time.Time // JWT exp (0 — noma'lum)
}{clientName: "web-customers", clientVer: "1.63.2"}

// SetUzum — anonim Bearer token va Apollo client ma'lumotini o'rnatadi (startupda env dan yoki admin orqali).
func SetUzum(bearer, clientName, clientVer string) {
	uzumCfg.mu.Lock()
	defer uzumCfg.mu.Unlock()
	uzumCfg.bearer = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(bearer), "Bearer "))
	uzumCfg.expiry = uzumTokenExpiry(uzumCfg.bearer)
	if clientName != "" {
		uzumCfg.clientName = clientName
	}
	if clientVer != "" {
		uzumCfg.clientVer = clientVer
	}
}

// UzumTokenExpiry — tokenning amal qilish muddati (JWT exp). Noma'lum bo'lsa nol vaqt.
func UzumTokenExpiry(bearer string) time.Time {
	return uzumTokenExpiry(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(bearer), "Bearer ")))
}

// uzumTokenExpiry — JWT payload'idagi exp (Unix soniya). Buzuq/yo'q bo'lsa nol vaqt.
func uzumTokenExpiry(tok string) time.Time {
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return time.Time{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var p struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(p.Exp, 0)
}

// UzumExpiry — joriy tokenning amal qilish muddati (0 — token yo'q yoki exp noma'lum).
func UzumExpiry() time.Time {
	uzumCfg.mu.RLock()
	defer uzumCfg.mu.RUnlock()
	return uzumCfg.expiry
}

// UzumReady — token bor va muddati o'tmaganmi (admin/diagnostika uchun).
func UzumReady() bool {
	uzumCfg.mu.RLock()
	defer uzumCfg.mu.RUnlock()
	return uzumCfg.bearer != "" && !uzumExpired()
}

// uzumExpired — lock ushlab turilgan holda chaqiriladi.
func uzumExpired() bool {
	return !uzumCfg.expiry.IsZero() && time.Now().After(uzumCfg.expiry)
}

const uzumQuery = `query getMakeSearch($queryInput: MakeSearchQueryInput!) {
  makeSearch(query: $queryInput) {
    total
    items {
      catalogCard {
        minSellPrice
        discovery {
          title
          ... on DiscoveryProductCard { id }
          ... on DiscoverySkuCard { id productId }
          ... on DiscoverySkuGroupCard { id productId }
        }
      }
    }
  }
}`

func uzumMarket() Market {
	return Market{
		ID: "uzum", Name: "Uzum",
		SearchURL: func(q string) string {
			return "https://uzum.uz/uz/search?query=" + strings.ReplaceAll(strings.TrimSpace(q), " ", "%20")
		},
		Fetch: func(ctx context.Context, c *Client, q string) ([]Listing, error) {
			uzumCfg.mu.RLock()
			bearer, name, ver, expired := uzumCfg.bearer, uzumCfg.clientName, uzumCfg.clientVer, uzumExpired()
			uzumCfg.mu.RUnlock()
			if bearer == "" || expired {
				uzumWarnOnce(expired) // token yo'q yoki muddati o'tgan — Uzum o'tkazib yuboriladi (behuda so'rov yo'q)
				return nil, nil
			}
			body, _ := json.Marshal(map[string]any{
				"operationName": "getMakeSearch",
				"query":         uzumQuery,
				"variables": map[string]any{"queryInput": map[string]any{
					"text": q, "pagination": map[string]int{"offset": 0, "limit": 15},
					"showAdultContent": "NONE", "sort": "BY_RELEVANCE_DESC", "filters": []any{}}},
			})
			headers := map[string]string{
				"Authorization":                "Bearer " + bearer,
				"Apollographql-Client-Name":    name,
				"Apollographql-Client-Version": ver,
				"x-iid":                        "safar-price-safar",
				"Origin":                       "https://uzum.uz",
				"Referer":                      "https://uzum.uz/",
			}
			data, err := c.PostJSON(ctx, "https://graphql.uzum.uz/", body, headers)
			if err != nil {
				return nil, err
			}
			var d struct {
				Data struct {
					MakeSearch struct {
						Items []struct {
							CatalogCard struct {
								MinSellPrice any `json:"minSellPrice"`
								Discovery    struct {
									Title     string `json:"title"`
									ID        any    `json:"id"`
									ProductID any    `json:"productId"`
								} `json:"discovery"`
							} `json:"catalogCard"`
						} `json:"items"`
					} `json:"makeSearch"`
				} `json:"data"`
				Errors []struct {
					Message string `json:"message"`
				} `json:"errors"`
			}
			if err := json.Unmarshal(data, &d); err != nil {
				return nil, err
			}
			if len(d.Errors) > 0 {
				return nil, fmt.Errorf("uzum: %s", d.Errors[0].Message)
			}
			seen := map[string]bool{}
			var out []Listing
			for _, it := range d.Data.MakeSearch.Items {
				cc := it.CatalogCard
				pid := idStr(firstNonNil(cc.Discovery.ProductID, cc.Discovery.ID))
				if pr := num(cc.MinSellPrice); pr > 0 && cc.Discovery.Title != "" && pid != "" && !seen[pid] {
					seen[pid] = true
					out = append(out, Listing{Market: "uzum", Title: cc.Discovery.Title, Price: pr,
						URL: "https://uzum.uz/uz/product/" + pid})
				}
			}
			return out, nil
		},
	}
}

// uzumWarnOnce — token eskirganda (yoki yo'qligida) logga bir marta yozadi; token yangilanganda qayta ogohlantiradi.
var uzumWarned struct {
	mu   sync.Mutex
	when time.Time // oxirgi ogohlantirilgan token muddati (takrorlanmasin)
}

func uzumWarnOnce(expired bool) {
	if !expired {
		return
	}
	uzumCfg.mu.RLock()
	exp := uzumCfg.expiry
	uzumCfg.mu.RUnlock()
	uzumWarned.mu.Lock()
	defer uzumWarned.mu.Unlock()
	if uzumWarned.when.Equal(exp) {
		return
	}
	uzumWarned.when = exp
	slog.Warn("Uzum tokeni eskirgan — narx solishtirishda Uzum ko'rsatilmaydi; admin orqali yangilang",
		"muddati", exp.Format(time.RFC3339))
}

// idStr — JSON raqamini (float64) butun son satriga; satr bo'lsa o'zicha.
func idStr(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case json.Number:
		return x.String()
	case string:
		return x
	case nil:
		return ""
	}
	return fmt.Sprintf("%v", v)
}

func firstNonNil(xs ...any) any {
	for _, x := range xs {
		if x != nil {
			return x
		}
	}
	return nil
}
