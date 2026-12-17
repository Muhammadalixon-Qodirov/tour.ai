package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestIOSApp(t *testing.T) {
	for ua, want := range map[string]bool{
		"Safar/5 CFNetwork/3896.200.61 Darwin/27.2.0": true,
		"Safar/4 CFNetwork/3860.600.12 Darwin/25.5.0": true,
		"okhttp/4.12.0": false,
		"Mozilla/5.0 (iPhone; CPU iPhone OS 26_5 like Mac OS X) AppleWebKit/605.1.15 Safari/604.1": false,
		"": false,
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("User-Agent", ua)
		if iosApp(r) != want {
			t.Fatalf("%q: %v", ua, !want)
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Client-Platform", "ios")
	if !iosApp(r) {
		t.Fatal("X-Client-Platform: ios")
	}
}

// iOS ilovasiga hamkor takliflari (eSIM, sug'urta, chipta va h.k.) umuman qaytmaydi, bazaga ham murojaat qilinmaydi.
func TestOffersHiddenOnIOS(t *testing.T) {
	s := &Server{}
	r := httptest.NewRequest("GET", "/api/v1/offers?slot=prep.esim&city=samarkand&days=3", nil)
	r.Header.Set("User-Agent", "Safar/5 CFNetwork/3896.200.61 Darwin/27.2.0")
	w := httptest.NewRecorder()
	s.listOffers(w, r)
	var list []any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
