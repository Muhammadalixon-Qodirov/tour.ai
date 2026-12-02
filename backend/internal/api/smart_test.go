package api

import (
	"slices"
	"testing"

	"yoldosh/internal/smart"
)

func TestSmartIntentAPI(t *testing.T) {
	testAPI.limiter = NewLimiter()
	c := newClient(t, "smart-intent-device-01")
	var res struct {
		Intent smart.Intent `json:"intent"`
		Mode   string       `json:"mode"`
	}
	if code := c.do("POST", "/api/v1/smart/intent", map[string]any{"text": "2 kun, tarix va bozor, arzon bo'lsin"}, &res); code != 200 {
		t.Fatalf("intent: %d", code)
	}
	if res.Intent.Days != 2 || res.Intent.Budget != "cheap" || !slices.Contains(res.Intent.Interests, "bazaar") || res.Mode == "" {
		t.Fatalf("natija: %+v", res)
	}
	prev := res.Intent
	if code := c.do("POST", "/api/v1/smart/intent", map[string]any{"text": "bozorni olib tashla", "prev": prev}, &res); code != 200 || slices.Contains(res.Intent.Interests, "bazaar") || res.Intent.Days != 2 {
		t.Fatalf("o'zgartirish: %d %+v", code, res.Intent)
	}
	if code := c.do("POST", "/api/v1/smart/intent", map[string]any{"text": "x"}, nil); code != 400 {
		t.Fatalf("qisqa matn: %d", code)
	}
}
