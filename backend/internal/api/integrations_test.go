package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"yoldosh/internal/pricing"
)

func uzumJWT(exp int64) string {
	payload, _ := json.Marshal(map[string]any{"exp": exp, "sub": "guest"})
	seg := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
	return seg([]byte(`{"alg":"RS256"}`)) + "." + seg(payload) + ".sig"
}

func TestUzumRefreshBookmarklet(t *testing.T) {
	testAPI.limiter = NewLimiter()
	testAPI.cfg.UzumRefreshKey = "secret-refresh-key-123456"
	defer func() {
		testAPI.cfg.UzumRefreshKey = ""
		pricing.SetUzum("", "", "")
	}()
	post := func(body string) *http.Response {
		req, _ := http.NewRequest("POST", testSrv.URL+"/api/v1/integrations/uzum/refresh", strings.NewReader(body))
		req.Header.Set("Content-Type", "text/plain") // oddiy so'rov — preflight bo'lmaydi
		req.Header.Set("Origin", "https://uzum.uz")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// to'g'ri kalit + amal qiladigan token → 200, CORS header, ready
	tok := uzumJWT(time.Now().Add(6 * time.Hour).Unix())
	resp := post(`{"key":"secret-refresh-key-123456","bearer":"Bearer ` + tok + `"}`)
	if resp.StatusCode != 200 {
		t.Fatalf("to'g'ri kalit: %d", resp.StatusCode)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "https://uzum.uz" {
		t.Fatal("CORS header yo'q (bookmarklet javobni o'qiy olmaydi)")
	}
	if !pricing.UzumReady() {
		t.Fatal("token o'rnatilmadi")
	}

	// noto'g'ri kalit → 401
	if resp := post(`{"key":"wrong","bearer":"Bearer ` + tok + `"}`); resp.StatusCode != 401 {
		t.Fatalf("noto'g'ri kalit: %d", resp.StatusCode)
	}
	// muddati o'tgan token → 422
	if resp := post(`{"key":"secret-refresh-key-123456","bearer":"Bearer ` + uzumJWT(time.Now().Add(-time.Hour).Unix()) + `"}`); resp.StatusCode != 400 {
		t.Fatalf("eskirgan token: %d", resp.StatusCode)
	}
}
