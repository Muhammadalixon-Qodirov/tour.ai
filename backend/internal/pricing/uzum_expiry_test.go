package pricing

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"
)

func mkToken(exp int64) string {
	payload, _ := json.Marshal(map[string]any{"exp": exp, "sub": "guest"})
	seg := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
	return seg([]byte(`{"alg":"RS256"}`)) + "." + seg(payload) + ".sig"
}

func TestUzumTokenExpiry(t *testing.T) {
	future := time.Now().Add(6 * time.Hour).Unix()
	got := UzumTokenExpiry("Bearer " + mkToken(future))
	if got.Unix() != future {
		t.Fatalf("exp: got %d want %d", got.Unix(), future)
	}
	if !UzumTokenExpiry("buzuq").IsZero() {
		t.Fatal("buzuq token exp nol bo'lishi kerak")
	}
}

func TestUzumReadyExpiry(t *testing.T) {
	SetUzum(mkToken(time.Now().Add(time.Hour).Unix()), "", "")
	if !UzumReady() {
		t.Fatal("amal qiladigan token — ready bo'lishi kerak")
	}
	SetUzum(mkToken(time.Now().Add(-time.Hour).Unix()), "", "")
	if UzumReady() {
		t.Fatal("muddati o'tgan token — ready bo'lmasligi kerak")
	}
	SetUzum("", "", "")
}
