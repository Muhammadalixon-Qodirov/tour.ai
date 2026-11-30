package api

import "testing"

func TestExplore(t *testing.T) {
	testAPI.limiter = NewLimiter()
	c := newClient(t, "explore-device-0001")
	type item = map[string]any
	var res struct {
		Origin      map[string]any            `json:"origin"`
		RadiusM     int                       `json:"radiusM"`
		Stays       []item                    `json:"stays"`
		Food        []item                    `json:"food"`
		Sights      []item                    `json:"sights"`
		Services    map[string]map[string]any `json:"services"`
		Attribution string                    `json:"attribution"`
	}
	// Registon atrofi (Samarqand): atrofda ovqat/ko'rsa bo'ladigan joylar bo'lishi kerak.
	if code := c.do("GET", "/api/v1/explore?lat=39.6547&lng=66.9758&radiusM=2000", nil, &res); code != 200 {
		t.Fatalf("explore: %d", code)
	}
	if res.Attribution == "" || res.RadiusM != 2000 {
		t.Fatalf("origin/radius yo'q: %+v", res)
	}
	if len(res.Sights) == 0 && len(res.Food) == 0 {
		t.Fatalf("2 km ichida hech narsa topilmadi: %+v", res)
	}
	for _, sec := range [][]item{res.Stays, res.Food, res.Sights} {
		for _, it := range sec {
			if it["distanceM"] == nil || it["walkMin"] == nil || it["reason"] == "" {
				t.Fatalf("masofa/piyoda vaqt/sabab yo'q: %v", it)
			}
		}
	}

	// "Yana": radius kengaysa natija kamaymaydi.
	var wide struct {
		Sights []item `json:"sights"`
		Food   []item `json:"food"`
	}
	if code := c.do("GET", "/api/v1/explore?lat=39.6547&lng=66.9758&radiusM=8000", nil, &wide); code != 200 {
		t.Fatalf("explore wide: %d", code)
	}
	if len(wide.Sights)+len(wide.Food) < len(res.Sights)+len(res.Food) {
		t.Fatalf("radius kengaygach natija kamaydi: %d < %d", len(wide.Sights)+len(wide.Food), len(res.Sights)+len(res.Food))
	}

	// kinds filtri: faqat food so'ralsa, sights bo'sh.
	var only struct {
		Food   []item `json:"food"`
		Sights []item `json:"sights"`
	}
	if code := c.do("GET", "/api/v1/explore?lat=39.6547&lng=66.9758&kinds=food", nil, &only); code != 200 {
		t.Fatalf("explore kinds: %d", code)
	}
	if len(only.Sights) != 0 {
		t.Fatal("kinds=food da sights bo'sh bo'lishi kerak")
	}

	// Noto'g'ri lokatsiya → 400.
	var e struct{ Error apiError }
	if code := c.do("GET", "/api/v1/explore?lat=&lng=", nil, &e); code != 400 {
		t.Fatalf("bo'sh lokatsiya: %d", code)
	}
}
