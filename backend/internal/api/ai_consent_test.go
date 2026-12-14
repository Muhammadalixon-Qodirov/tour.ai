package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yoldosh/internal/assistant"
)

func TestAIAllowed(t *testing.T) {
	for v, want := range map[string]bool{"": true, "1": true, "0": false} {
		r := httptest.NewRequest("POST", "/", nil)
		if v != "" {
			r.Header.Set("X-AI-Consent", v)
		}
		if aiAllowed(r) != want {
			t.Fatalf("X-AI-Consent=%q: %v", v, !want)
		}
	}
}

// Rozilik bo'lmasa model umuman chaqirilmaydi: aqlli yig'ish kalit so'zlar bilan javob beradi, Lens 403.
func TestNoConsentNoAI(t *testing.T) {
	s := &Server{intentAI: assistant.NewGroq("test-key-unused", "")}
	r := httptest.NewRequest("POST", "/api/v1/smart/intent", strings.NewReader(`{"text":"2 kun, tarix va bozor"}`))
	r.Header.Set("X-AI-Consent", "0")
	w := httptest.NewRecorder()
	s.smartIntent(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"mode":"rules"`) {
		t.Fatalf("smart: %d %s", w.Code, w.Body)
	}
	r = httptest.NewRequest("POST", "/api/v1/lens/identify", nil)
	r.Header.Set("X-AI-Consent", "0")
	w = httptest.NewRecorder()
	s.lensIdentify(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "ai_consent_required") {
		t.Fatalf("lens: %d %s", w.Code, w.Body)
	}
}
