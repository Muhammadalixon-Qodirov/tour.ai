package api

import "testing"

func TestPackages(t *testing.T) {
	testAPI.limiter = NewLimiter()
	c := newClient(t, "pkg-device-0001")

	// Yaratish.
	var pkg struct {
		ID         string           `json:"id"`
		Name       string           `json:"name"`
		IsPublic   bool             `json:"isPublic"`
		IsMine     bool             `json:"isMine"`
		PlaceCount int              `json:"placeCount"`
		Places     []map[string]any `json:"places"`
	}
	if code := c.do("POST", "/api/v1/packages", map[string]any{"name": "Samarqand top", "cityId": "samarkand"}, &pkg); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if !pkg.IsMine || pkg.Name != "Samarqand top" {
		t.Fatalf("yaratildi noto'g'ri: %+v", pkg)
	}

	// Joy qo'shish.
	if code := c.do("POST", "/api/v1/packages/"+pkg.ID+"/places", map[string]any{"placeId": "registan"}, &pkg); code != 200 {
		t.Fatalf("add place: %d", code)
	}
	if pkg.PlaceCount != 1 || len(pkg.Places) != 1 {
		t.Fatalf("joy qo'shilmadi: %+v", pkg)
	}

	// Ro'yxat.
	var mine []map[string]any
	if code := c.do("GET", "/api/v1/packages", nil, &mine); code != 200 || len(mine) == 0 {
		t.Fatalf("list: %d len=%d", code, len(mine))
	}

	// Ommaviy qilish.
	if code := c.do("PATCH", "/api/v1/packages/"+pkg.ID, map[string]any{"isPublic": true}, &pkg); code != 200 || !pkg.IsPublic {
		t.Fatalf("publish: %d public=%v", code, pkg.IsPublic)
	}

	// Boshqa foydalanuvchi ommaviy paketlarni ko'radi va ko'chiradi.
	c2 := newClient(t, "pkg-device-0002")
	var pub []map[string]any
	if code := c2.do("GET", "/api/v1/packages/public?city=samarkand", nil, &pub); code != 200 {
		t.Fatalf("public: %d", code)
	}
	found := false
	for _, p := range pub {
		if p["id"] == pkg.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("ommaviy ro'yxatda paket yo'q: %+v", pub)
	}

	// Ko'chirib olish.
	var copied struct {
		ID         string `json:"id"`
		IsMine     bool   `json:"isMine"`
		PlaceCount int    `json:"placeCount"`
	}
	if code := c2.do("POST", "/api/v1/packages/"+pkg.ID+"/copy", nil, &copied); code != 201 {
		t.Fatalf("copy: %d", code)
	}
	if !copied.IsMine || copied.ID == pkg.ID || copied.PlaceCount != 1 {
		t.Fatalf("ko'chirish noto'g'ri: %+v", copied)
	}

	// Paketdan safar qurish.
	var trip struct {
		ID   string           `json:"id"`
		Days []map[string]any `json:"days"`
	}
	if code := c.do("POST", "/api/v1/packages/"+pkg.ID+"/trip", map[string]any{"cityId": "samarkand", "startDate": "2026-12-20", "days": 1}, &trip); code != 201 {
		t.Fatalf("package trip: %d", code)
	}
	if trip.ID == "" || len(trip.Days) == 0 {
		t.Fatalf("safar qurilmadi: %+v", trip)
	}

	// O'chirish.
	if code := c.do("DELETE", "/api/v1/packages/"+pkg.ID, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}
