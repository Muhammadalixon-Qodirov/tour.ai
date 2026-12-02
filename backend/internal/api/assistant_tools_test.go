package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"yoldosh/internal/assistant"
	"yoldosh/internal/domain"
	"yoldosh/internal/fx"
	"yoldosh/internal/i18n"
	"yoldosh/internal/pricing"
	"yoldosh/internal/store"
)

type fakeRates struct{}

func (fakeRates) Rates(context.Context) (map[string]fx.Rate, error) {
	return map[string]fx.Rate{"USD": {Code: "USD", UZS: 12850.5, Date: "02.12.2026"}, "EUR": {Code: "EUR", UZS: 13900, Date: "02.12.2026"}}, nil
}

type fakeMarket struct{}

func (fakeMarket) Quote(context.Context, string) []pricing.MarketQuote {
	return []pricing.MarketQuote{
		{Market: pricing.Market{ID: "olx", Name: "OLX"}, Stats: pricing.Stats{Count: 3, Median: 1500000},
			Listings: []pricing.Listing{{Title: "Samsung A15 128GB", Price: 1400000}, {Title: "A15", Price: 1500000}, {Title: "A15 yangi", Price: 1700000}}},
		{Market: pricing.Market{ID: "uzum", Name: "Uzum"}, Stats: pricing.Stats{}},
	}
}

func asJSON(t *testing.T, v any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func TestAssistantNewTools(t *testing.T) {
	ctx := context.Background()
	tools := assistant.NewTools(testAPI.store, "uz", time.Now)
	tools.FX = fakeRates{}
	tools.Market = fakeMarket{}

	// get_route: Registon dan boshqa Samarqand joyigacha — masofa, piyoda, taksi narxi
	others, err := testAPI.store.ListPlaces(ctx, store.PlaceFilter{City: "samarkand", Limit: 5}, i18n.Chain("uz"))
	if err != nil || len(others) < 2 {
		t.Fatalf("seed joylar: %v %d", err, len(others))
	}
	var other store.Place
	for _, p := range others {
		if p.ID != "registan" {
			other = p
			break
		}
	}
	r := asJSON(t, must(tools.GetRoute(ctx, assistant.GetRouteInput{From: "registan", To: other.ID})))
	if r["distance_km"] == nil || r["taxi_fare_uzs"] == nil || r["estimate"] != true {
		t.Fatalf("get_route: %v", r)
	}
	// "here" — foydalanuvchi joylashuvi yo'q bo'lsa aniq xato
	if r := asJSON(t, must(tools.GetRoute(ctx, assistant.GetRouteInput{From: "here", To: "registan"}))); r["error"] != "user_location_unknown" {
		t.Fatalf("here siz: %v", r)
	}
	tools.Here = &domain.LatLng{Lat: 39.6542, Lng: 66.9597}
	if r := asJSON(t, must(tools.GetRoute(ctx, assistant.GetRouteInput{From: "here", To: "registan"}))); r["walk_minutes"] == nil {
		t.Fatalf("here bilan: %v", r)
	}

	// get_exchange_rate: 100 USD
	fxr := asJSON(t, must(tools.GetExchangeRate(ctx, assistant.GetExchangeRateInput{Currency: "dollar", Amount: 100})))
	if fxr["currency"] != "USD" || fxr["amount_uzs"].(float64) != 1285050 {
		t.Fatalf("kurs: %v", fxr)
	}
	tools.FX = nil
	if r := asJSON(t, must(tools.GetExchangeRate(ctx, assistant.GetExchangeRateInput{Currency: "USD"}))); r["error"] != "unavailable" {
		t.Fatalf("kurs manbasi yo'q: %v", r)
	}

	// market_price
	mp := asJSON(t, must(tools.MarketPrice(ctx, assistant.MarketPriceInput{Query: "Samsung Galaxy A15"})))
	if mp["median_uzs"].(float64) != 1500000 || mp["min_uzs"].(float64) != 1400000 || mp["cheapest"] == nil {
		t.Fatalf("bozor narxi: %v", mp)
	}

	// search_places near_place: Registon yonidagi ovqatlanish
	sp := asJSON(t, must(tools.SearchPlaces(ctx, assistant.SearchPlacesInput{NearPlace: "registan", Categories: []string{"restaurant", "cafe"}})))
	if sp["count"].(float64) == 0 {
		t.Fatalf("near_place: %v", sp)
	}
	for _, p := range sp["places"].([]any) {
		if d, ok := p.(map[string]any)["distance_m"].(float64); !ok || d > 4500 {
			t.Fatalf("near_place masofa: %v", p)
		}
	}

	// joy sahifasi: tafsilot kontekstga
	if v := tools.ViewingPlaceDetails(ctx, "registan"); !strings.Contains(v, "\"place\"") {
		t.Fatalf("viewing place: %q", v)
	}
}

func must(v any, err error) any {
	if err != nil {
		panic(err)
	}
	return v
}

func TestFallbackEventsAndRate(t *testing.T) {
	ctx := context.Background()
	tools := assistant.NewTools(testAPI.store, "uz", time.Now)
	tools.FX = fakeRates{}
	ans, err := assistant.Fallback(ctx, assistant.Request{Message: "100 dollar kursi qancha?", Lang: "uz", ReplyLang: "uz"}, tools)
	if err != nil || !strings.Contains(ans, "Markaziy bank") || !strings.Contains(ans, "12 851") {
		t.Fatalf("zaxira kurs: %q %v", ans, err)
	}
	ans, err = assistant.Fallback(ctx, assistant.Request{Message: "Shu hafta Toshkentda qanday tadbirlar bor?", Lang: "uz", ReplyLang: "uz", CityID: "tashkent"}, tools)
	if err != nil || !(strings.Contains(ans, "tadbir")) {
		t.Fatalf("zaxira tadbirlar: %q %v", ans, err)
	}
}
