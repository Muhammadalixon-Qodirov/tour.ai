package assistant

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"

	"yoldosh/internal/domain"
	"yoldosh/internal/fx"
	"yoldosh/internal/i18n"
	"yoldosh/internal/pricing"
	"yoldosh/internal/store"
)

// Qo'shimcha asboblar (sinovda AI javob bera olmagan savollar uchun):
//   get_route         — ikki joy (yoki "men turgan joy") orasidagi masofa, piyoda va taksi vaqti/narxi (taxminiy)
//   get_exchange_rate — Markaziy bankning rasmiy kursi ("100 dollar necha so'm?")
//   market_price      — mahsulot narxi O'zbekiston do'kon/e'lonlarida (OLX, Uzum, Texnomart...)

// MarketQuoter — pricing.Searcher (matn bo'yicha bozor narxi).
type MarketQuoter interface {
	Quote(ctx context.Context, q string) []pricing.MarketQuote
}

// RateSource — fx.CBU.
type RateSource interface {
	Rates(ctx context.Context) (map[string]fx.Rate, error)
}

// ---------- get_route ----------

type GetRouteInput struct {
	From string `json:"from,omitempty"` // joy nomi yoki id; bo'sh yoki "here" — foydalanuvchi turgan joy
	To   string `json:"to"`
	City string `json:"city,omitempty"`
}

type point struct {
	name string
	loc  domain.LatLng
	city string
}

func isHere(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "here", "me", "my location", "men", "shu yer", "shu yerdan", "я", "здесь", "отсюда":
		return true
	}
	return false
}

// resolvePoint — id yoki nom bo'yicha joyni topadi (shahar ichida birinchi navbatda).
func (t *Tools) resolvePoint(ctx context.Context, s, city string) (point, bool) {
	s = strings.TrimSpace(s)
	if isHere(s) {
		if t.Here != nil {
			return point{name: "user_location", loc: *t.Here}, true
		}
		return point{}, false
	}
	if p, err := t.Store.Place(ctx, s, i18n.Chain(t.Lang)); err == nil && p.Status == "published" {
		t.remember(p)
		return point{name: p.Name, loc: p.Loc, city: p.CityID}, true
	}
	list, err := t.Store.ListPlaces(ctx, store.PlaceFilter{City: NormCity(city), Q: s, Limit: 3}, i18n.Chain(t.Lang))
	if (err != nil || len(list) == 0) && city != "" { // shahar noto'g'ri bo'lsa — butun bazadan
		list, err = t.Store.ListPlaces(ctx, store.PlaceFilter{Q: s, Limit: 3}, i18n.Chain(t.Lang))
	}
	if err != nil || len(list) == 0 {
		return point{}, false
	}
	t.remember(list[0])
	return point{name: list[0].Name, loc: list[0].Loc, city: list[0].CityID}, true
}

func (t *Tools) GetRoute(ctx context.Context, in GetRouteInput) (any, error) {
	from, ok := t.resolvePoint(ctx, in.From, in.City)
	if !ok {
		if isHere(in.From) {
			return map[string]string{"error": "user_location_unknown", "hint": "ask the user to share location or name the start place"}, nil
		}
		return map[string]string{"error": "from_not_found", "from": in.From}, nil
	}
	to, ok := t.resolvePoint(ctx, in.To, in.City)
	if !ok {
		return map[string]string{"error": "to_not_found", "to": in.To}, nil
	}
	straight := domain.DistanceM(from.loc, to.loc)
	street := straight * 1.35 // ko'cha bo'ylab taxminan
	cityID := to.city
	if cityID == "" {
		cityID = from.city
	}
	if cityID == "" {
		cityID = NormCity(in.City)
	}
	base, perKm := int64(4600), int64(2400)
	if c, err := t.Store.City(ctx, cityID, []string{"en"}); err == nil {
		if c.TaxiBase > 0 {
			base = c.TaxiBase
		}
		if c.TaxiPerKm > 0 {
			perKm = c.TaxiPerKm
		}
	}
	km := street / 1000
	fare := float64(base) + float64(perKm)*km
	round := func(v float64) int64 { return int64(math.Ceil(v/1000)) * 1000 }
	out := map[string]any{
		"from": from.name, "to": to.name,
		"distance_km":   math.Round(km*10) / 10,
		"taxi_minutes":  int(math.Ceil(km/22*60)) + 3,
		"taxi_fare_uzs": map[string]int64{"min": round(fare), "max": round(fare * 1.3)},
		"estimate":      true,
		"note":          "rough estimate from distance (street length about 1.35x straight line, city taxi tariff); exact route and price: Yandex Maps / Yandex Go",
	}
	if walk := int(math.Ceil(street / 80)); walk <= 120 {
		out["walk_minutes"] = walk
	}
	return out, nil
}

// ---------- get_exchange_rate ----------

type GetExchangeRateInput struct {
	Currency string  `json:"currency"` // USD, EUR, RUB, KZT, CNY, GBP, TRY ...
	Amount   float64 `json:"amount,omitempty"`
}

var currencyWords = map[string]string{
	"DOLLAR": "USD", "$": "USD", "ДОЛЛАР": "USD", "EURO": "EUR", "YEVRO": "EUR", "€": "EUR", "ЕВРО": "EUR",
	"RUBL": "RUB", "РУБЛЬ": "RUB", "TENGE": "KZT", "ТЕНГЕ": "KZT", "YUAN": "CNY", "ЮАНЬ": "CNY", "LIRA": "TRY", "FUNT": "GBP",
}

func (t *Tools) GetExchangeRate(ctx context.Context, in GetExchangeRateInput) (any, error) {
	if t.FX == nil {
		return map[string]string{"error": "unavailable"}, nil
	}
	code := strings.ToUpper(strings.TrimSpace(in.Currency))
	if c, ok := currencyWords[code]; ok {
		code = c
	}
	rates, err := t.FX.Rates(ctx)
	if err != nil {
		return map[string]string{"error": "unavailable"}, nil
	}
	r, ok := rates[code]
	if !ok {
		return map[string]string{"error": "unknown_currency", "currency": code}, nil
	}
	out := map[string]any{"currency": r.Code, "uzs_per_unit": math.Round(r.UZS*100) / 100, "date": r.Date,
		"source": "Central Bank of Uzbekistan official rate (cbu.uz)",
		"note":   "banks and exchange offices buy/sell at a slightly different rate"}
	if in.Amount > 0 {
		out["amount"] = in.Amount
		out["amount_uzs"] = math.Round(in.Amount * r.UZS)
	}
	return out, nil
}

// ---------- market_price ----------

type MarketPriceInput struct {
	Query string `json:"query"` // mahsulot nomi: "Samsung Galaxy A15", "atlas ko'ylak", "do'ppi"
}

func (t *Tools) MarketPrice(ctx context.Context, in MarketPriceInput) (any, error) {
	q := strings.TrimSpace(in.Query)
	if t.Market == nil {
		return map[string]string{"error": "unavailable"}, nil
	}
	if len([]rune(q)) < 2 {
		return map[string]string{"error": "query_too_short"}, nil
	}
	quotes := t.Market.Quote(ctx, q)
	type mk struct {
		Name   string `json:"name"`
		Count  int    `json:"count"`
		Median int64  `json:"median_uzs"`
	}
	var by []mk
	var all []int64
	var cheapest *pricing.Listing
	cheapestMarket := ""
	for _, qt := range quotes {
		if qt.Stats.Count == 0 {
			continue
		}
		by = append(by, mk{qt.Market.Name, qt.Stats.Count, qt.Stats.Median})
		for i, l := range qt.Listings {
			all = append(all, l.Price)
			if cheapest == nil || l.Price < cheapest.Price {
				cheapest, cheapestMarket = &qt.Listings[i], qt.Market.Name
			}
		}
	}
	if len(all) == 0 {
		return map[string]any{"query": q, "found": 0}, nil
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	out := map[string]any{
		"query": q, "found": len(all),
		"median_uzs": all[len(all)/2], "min_uzs": all[0], "max_uzs": all[len(all)-1],
		"by_market": by,
		"estimate":  true,
		"note":      "prices from Uzbek online shops and classifieds (new and used mixed); approximate",
	}
	if cheapest != nil {
		out["cheapest"] = map[string]any{"title": cheapest.Title, "price_uzs": cheapest.Price, "market": cheapestMarket, "used": cheapest.Used}
	}
	return out, nil
}

// ---------- search_places yordamchilari ----------

// nearPlace — search_places dagi near_place (joy nomi yoki id) ni koordinataga aylantiradi.
func (t *Tools) nearPlace(ctx context.Context, s, city string) (*domain.LatLng, bool) {
	if strings.TrimSpace(s) == "" {
		return nil, false
	}
	p, ok := t.resolvePoint(ctx, s, city)
	if !ok {
		return nil, false
	}
	return &p.loc, true
}

// placeExtra — nom bilan qidirilgan (aniq) joy uchun tarix va kirish narxi: model get_place ni chaqirmasa ham
// javob bera olsin ("kim qurgan", "kirish qancha").
type placeExtra struct {
	History  string   `json:"history,omitempty"`
	EntryFee any      `json:"entry_fee,omitempty"`
	Hours    []string `json:"opening_hours,omitempty"`
}

func (t *Tools) extra(ctx context.Context, id string) *placeExtra {
	p, err := t.Store.Place(ctx, id, i18n.Chain(t.Lang))
	if err != nil {
		return nil
	}
	e := &placeExtra{}
	if p.HistorySummary != nil {
		h := *p.HistorySummary
		if r := []rune(h); len(r) > 300 {
			h = string(r[:300]) + "…"
		}
		e.History = h
	}
	if len(p.EntryFee) > 0 && string(p.EntryFee) != "null" {
		e.EntryFee = p.EntryFee
	}
	days := []string{"Ya", "Du", "Se", "Ch", "Pa", "Ju", "Sh"} // get_place bilan bir xil
	for _, h := range p.Hours {
		e.Hours = append(e.Hours, days[h.Day%7]+" "+h.Open+"-"+h.Close)
	}
	if e.History == "" && e.EntryFee == nil && len(e.Hours) == 0 {
		return nil
	}
	return e
}

// ViewingPlaceDetails — joy sahifasidan so'ralganda o'sha joy tafsiloti (get_place bilan bir xil) JSON matn sifatida;
// kontekstga qo'shiladi, shunda model asbobni chaqirmasa ham "qachon ochiq / kirish qancha / tarixi" ga javob bera oladi.
// Joy kartochkasi faqat javobda tilga olinsa chiqadi (Preload).
func (t *Tools) ViewingPlaceDetails(ctx context.Context, id string) string {
	p, err := t.Store.Place(ctx, id, i18n.Chain(t.Lang))
	if err != nil || p.Status != "published" {
		return ""
	}
	t.Preload([]store.Place{p})
	res, err := t.GetPlace(ctx, GetPlaceInput{ID: id})
	if err != nil {
		return ""
	}
	b, err := json.Marshal(res)
	if err != nil {
		return ""
	}
	if len(b) > 2500 { // token tejash
		b = b[:2500]
	}
	return string(b)
}
