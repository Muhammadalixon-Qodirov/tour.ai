package api

import "testing"

// Test muhitida Google kaliti yo'q — jonli boyitish o'chiq bo'lishi kerak (enabled:false), tashqi chaqiruvsiz.
func TestPlaceLiveDisabled(t *testing.T) {
	testAPI.limiter = NewLimiter()
	c := newClient(t, "live-device-0001")
	var res struct {
		Enabled bool `json:"enabled"`
		Found   bool `json:"found"`
	}
	if code := c.do("GET", "/api/v1/places/registan/live", nil, &res); code != 200 {
		t.Fatalf("live: %d", code)
	}
	if res.Enabled {
		t.Fatal("kalitsiz enabled:false bo'lishi kerak edi")
	}
	// Yo'q joy → 404.
	var e struct{ Error apiError }
	if code := c.do("GET", "/api/v1/places/yoq-joy/live", nil, &e); code != 404 {
		t.Fatalf("yo'q joy: %d", code)
	}
}
