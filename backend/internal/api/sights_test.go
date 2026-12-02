package api

import (
	"testing"

	"yoldosh/internal/store"
)

func TestIsSight(t *testing.T) {
	no := []store.Place{
		{Name: "Hotel Diyor", Category: "hotel"}, {Name: "Plov markazi", Category: "restaurant"},
		{Name: "Chortoq sanatoriyasi", Category: "park"}, {Name: "Lochin oromgohi", Category: "ecovillage"},
		{Name: "Aydarko'l Resort", Category: "park"}, {Name: `"O'zbekiston" mehmonxonasi`, Category: "monument"},
		{Name: "CMI bar", Category: "entertainment"}, {Name: "DVD market", Category: "entertainment"},
		{Name: "Билолий магазин", Category: "bazaar"}, {Name: "дача", Category: "monument"},
	}
	for _, p := range no {
		if isSight(p) {
			t.Errorf("%q chiqmasligi kerak edi", p.Name)
		}
	}
	yes := []store.Place{
		{Name: "Registon", Category: "monument"}, {Name: "Chorsu bozori", Category: "bazaar"},
		{Name: "Xon dorixonasi", Category: "monument"}, {Name: "Bog' va dam olish", Category: "park"},
		{Name: "Joy Bowling Club", Category: "entertainment"},
	}
	for _, p := range yes {
		if !isSight(p) {
			t.Errorf("%q qolishi kerak edi", p.Name)
		}
	}
}

// Kartadagi son = ilova ro'yxati (/places, 50 tadan, isSight).
func TestSightsCountMatchesAppList(t *testing.T) {
	testAPI.limiter = NewLimiter()
	// oldingi testlar joy qo'shgan bo'lishi mumkin — son keshini tozalaymiz (prodda kesh 15 daqiqada yangilanadi)
	testAPI.sights.mu.Lock()
	testAPI.sights.at, testAPI.sights.vals = nil, nil
	testAPI.sights.mu.Unlock()
	c := newClient(t, "sights-count-device-01")
	var cities []struct {
		ID          string `json:"id"`
		SightsCount int    `json:"sightsCount"`
	}
	if code := c.do("GET", "/api/v1/cities", nil, &cities); code != 200 || len(cities) == 0 {
		t.Fatalf("cities: %d", code)
	}
	for _, city := range cities {
		n, cursor := 0, ""
		for {
			var pg struct {
				Items []struct {
					Name     string `json:"name"`
					Category string `json:"category"`
				} `json:"items"`
				NextCursor *string `json:"nextCursor"`
			}
			path := "/api/v1/places?city=" + city.ID + "&limit=50"
			if cursor != "" {
				path += "&cursor=" + cursor
			}
			if code := c.do("GET", path, nil, &pg); code != 200 {
				t.Fatalf("places %s: %d", city.ID, code)
			}
			for _, it := range pg.Items {
				if isSight(store.Place{Name: it.Name, Category: it.Category}) {
					n++
				}
			}
			if pg.NextCursor == nil {
				break
			}
			cursor = *pg.NextCursor
		}
		if n != city.SightsCount {
			t.Errorf("%s: karta %d, ro'yxat %d", city.ID, city.SightsCount, n)
		}
	}
}
