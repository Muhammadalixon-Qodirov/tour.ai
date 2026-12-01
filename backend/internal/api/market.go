package api

import (
	"net/http"
	"sort"
	"strings"

	"yoldosh/internal/pricing"
)

// Bozor narxi (matn bo'yicha): foydalanuvchi mahsulot/xizmat nomini yozadi → O'zbekiston onlayn
// marketlaridan (OLX, Texnomart, Asaxiy, Olcha, Idea, Uzum) o'rtacha/median narx. Lens oqimi rasm
// orqali ishlaydi; bu esa yozilgan nom uchun — xuddi o'sha pricing.Searcher ishlatiladi (O'zbekiston
// proksisi orqali, chunki marketlar xorijiy IP ni bloklaydi).

type marketStatDTO struct {
	Count  int   `json:"count"`
	Avg    int64 `json:"avg"`
	Median int64 `json:"median"`
	Min    int64 `json:"min"`
	Max    int64 `json:"max"`
}

type marketSourceDTO struct {
	Source string `json:"source"` // olx, uzum, texnomart, ...
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Count  int    `json:"count"`
	Avg    int64  `json:"avg"`
	Median int64  `json:"median"`
}

type marketListingDTO struct {
	Price  int64  `json:"price"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Source string `json:"source"`
}

type marketRespDTO struct {
	Query       string            `json:"query"`
	Region      *struct{}         `json:"region"` // matnli qidiruvda hudud yo'q — ilova mosligi uchun null
	Currency    string            `json:"currency"`
	Overall     *marketStatDTO    `json:"overall"` // mos e'lon topilmasa null
	Cheapest    *marketListingDTO `json:"cheapest"`
	Sources     []marketSourceDTO `json:"sources"`
	Attribution string            `json:"attribution"`
}

// GET /api/v1/prices/market?q=iphone+13
func (s *Server) priceMarket(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, r, http.StatusBadRequest, "query_required", false)
		return
	}
	if rs := []rune(q); len(rs) > 120 {
		q = string(rs[:120])
	}
	if s.markets == nil {
		writeError(w, r, http.StatusServiceUnavailable, "price_unavailable", true)
		return
	}

	quotes := s.markets.Quote(r.Context(), q)

	out := marketRespDTO{Query: q, Currency: "UZS", Sources: []marketSourceDTO{}}
	var allPrices []int64
	var cheapest *marketListingDTO
	var names []string
	for _, qt := range quotes {
		src := marketSourceDTO{Source: qt.Market.ID, Name: qt.Market.Name, OK: qt.Err == nil, Count: qt.Stats.Count,
			Avg: qt.Stats.Average, Median: qt.Stats.Median}
		out.Sources = append(out.Sources, src)
		if qt.Stats.Count == 0 {
			continue
		}
		names = append(names, qt.Market.Name)
		for _, l := range qt.Listings {
			allPrices = append(allPrices, l.Price)
			if cheapest == nil || l.Price < cheapest.Price {
				cheapest = &marketListingDTO{Price: l.Price, Title: l.Title, URL: l.URL, Source: qt.Market.ID}
			}
		}
	}

	if len(allPrices) > 0 {
		st, _ := pricing.Compute(allPrices)
		out.Overall = &marketStatDTO{Count: st.Count, Avg: st.Average, Median: st.Median, Min: st.Min, Max: st.Max}
		out.Cheapest = cheapest
		sort.Strings(names)
		out.Attribution = strings.Join(dedupe(names), ", ")
	}

	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, out)
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	out := xs[:0]
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
