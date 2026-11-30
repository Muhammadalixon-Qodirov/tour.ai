// Package livefill — joy OCHILGANDA tashqi xaritadan (hozircha Google Places API) jonli boyitish:
// rasm, reyting, "hozir ochiq". Bu scraping EMAS — rasmiy API, rasm ko'rsatishga ruxsat (atribut bilan).
// Kalit sozlanmagan bo'lsa Provider nil bo'ladi va hech qanday chaqiruv/xarajat bo'lmaydi.
//
// Nega bazani almashtirmaydi: ToS tashqi ma'lumotni o'z bazangizga ko'chirib saqlashni taqiqlaydi, planner
// butun shaharni lokal hisoblaydi, oflayn kerak. Shuning uchun bu faqat BITTA joy ochilganda, keshlab ishlatiladi.
package livefill

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"yoldosh/internal/domain"
)

// Result — tashqi manbadan olingan boyitish.
type Result struct {
	Found       bool
	PhotoBytes  []byte // rasm baytlari (o'zimizning media'ga saqlanadi); bo'sh — rasm yo'q
	PhotoType   string // "image/jpeg" ...
	Attribution string // rasm muallifi/manbasi (ToS)
	Rating      *float64
	OpenNow     *bool
	Source      string // "google" | "yandex"
}

// Provider — joyni nomi va joylashuvi bo'yicha tashqi manbadan qidiradi.
type Provider interface {
	Lookup(ctx context.Context, name string, loc domain.LatLng) (*Result, error)
	Source() string
}

// New — mavjud kalitga qarab provider qaytaradi; kalit bo'sh bo'lsa nil (funksiya o'chiq).
func New(googleKey string) Provider {
	if strings.TrimSpace(googleKey) != "" {
		return &Google{key: googleKey, hc: &http.Client{Timeout: 15 * time.Second}}
	}
	return nil
}

// ── Google Places API (New) ──────────────────────────────────────────────────────────────────
// searchText → joy (id, reyting, hozir ochiq, birinchi rasm) → rasm media baytlari.

type Google struct {
	key string
	hc  *http.Client
}

func (g *Google) Source() string { return "google" }

func (g *Google) Lookup(ctx context.Context, name string, loc domain.LatLng) (*Result, error) {
	body, _ := json.Marshal(map[string]any{
		"textQuery":      name,
		"maxResultCount": 1,
		"locationBias": map[string]any{
			"circle": map[string]any{
				"center": map[string]float64{"latitude": loc.Lat, "longitude": loc.Lng},
				"radius": 500.0,
			},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://places.googleapis.com/v1/places:searchText", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", g.key)
	// FieldMask xarajatni belgilaydi — faqat keragini so'raymiz.
	req.Header.Set("X-Goog-FieldMask",
		"places.id,places.displayName,places.location,places.rating,places.currentOpeningHours.openNow,places.photos")
	resp, err := g.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("google searchText: %d %s", resp.StatusCode, truncate(string(raw), 200))
	}
	var sr struct {
		Places []struct {
			Location struct{ Latitude, Longitude float64 } `json:"location"`
			Rating   *float64                              `json:"rating"`
			Current  struct {
				OpenNow *bool `json:"openNow"`
			} `json:"currentOpeningHours"`
			Photos []struct {
				Name               string `json:"name"`
				AuthorAttributions []struct {
					DisplayName string `json:"displayName"`
				} `json:"authorAttributions"`
			} `json:"photos"`
		} `json:"places"`
	}
	if err := json.Unmarshal(raw, &sr); err != nil {
		return nil, err
	}
	if len(sr.Places) == 0 {
		return &Result{Found: false, Source: "google"}, nil
	}
	p := sr.Places[0]
	// Topilgan joy haqiqatan yaqinmi? (noto'g'ri moslik oldini olish — 1 km dan uzoq bo'lsa rad etamiz.)
	if p.Location.Latitude != 0 && domain.DistanceM(loc, domain.LatLng{Lat: p.Location.Latitude, Lng: p.Location.Longitude}) > 1000 {
		return &Result{Found: false, Source: "google"}, nil
	}
	out := &Result{Found: true, Rating: p.Rating, OpenNow: p.Current.OpenNow, Source: "google"}
	if len(p.Photos) > 0 && p.Photos[0].Name != "" {
		data, ctype, attr, err := g.photo(ctx, p.Photos[0].Name)
		if err == nil {
			out.PhotoBytes, out.PhotoType = data, ctype
			if len(p.Photos[0].AuthorAttributions) > 0 {
				attr = p.Photos[0].AuthorAttributions[0].DisplayName
			}
			out.Attribution = strings.TrimSpace(attr + " · Google")
		}
	}
	return out, nil
}

// photo — rasm media baytlari (skipHttpRedirect=true bilan avval photoUri, keyin yuklab olish).
func (g *Google) photo(ctx context.Context, photoName string) (data []byte, ctype, attr string, err error) {
	u := "https://places.googleapis.com/v1/" + photoName + "/media?maxWidthPx=800&skipHttpRedirect=true&key=" + url.QueryEscape(g.key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", "", err
	}
	resp, err := g.hc.Do(req)
	if err != nil {
		return nil, "", "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, "", "", fmt.Errorf("google photo meta: %d", resp.StatusCode)
	}
	var meta struct {
		PhotoURI string `json:"photoUri"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil || meta.PhotoURI == "" {
		return nil, "", "", fmt.Errorf("google photo: uri yo'q")
	}
	ireq, err := http.NewRequestWithContext(ctx, http.MethodGet, meta.PhotoURI, nil)
	if err != nil {
		return nil, "", "", err
	}
	iresp, err := g.hc.Do(ireq)
	if err != nil {
		return nil, "", "", err
	}
	defer iresp.Body.Close()
	img, _ := io.ReadAll(io.LimitReader(iresp.Body, 6<<20))
	if iresp.StatusCode != 200 || len(img) == 0 {
		return nil, "", "", fmt.Errorf("google photo bytes: %d", iresp.StatusCode)
	}
	ctype = iresp.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "image/jpeg"
	}
	return img, ctype, "", nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
