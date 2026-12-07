package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestAppleJWKSVerify(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": "k1", "kty": "RSA", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	defer srv.Close()

	v := NewAppleJWKS([]string{"uz.yoldosh.app"})
	v.KeysURL = srv.URL
	nonce := "raw-nonce-123"
	sum := sha256.Sum256([]byte(nonce))
	sign := func(mod func(jwt.MapClaims)) string {
		c := jwt.MapClaims{"iss": appleIssuer, "aud": "uz.yoldosh.app", "sub": "001.abc", "email": "X@privaterelay.appleid.com",
			"email_verified": "true", "nonce": hex.EncodeToString(sum[:]), "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix()}
		if mod != nil {
			mod(c)
		}
		tk := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
		tk.Header["kid"] = "k1"
		s, err := tk.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	ctx := context.Background()

	id, err := v.Verify(ctx, sign(nil), nonce)
	if err != nil || id.Sub != "001.abc" || !id.EmailVerified || id.Email != "x@privaterelay.appleid.com" {
		t.Fatalf("to'g'ri token: %+v %v", id, err)
	}
	cases := map[string]string{
		"boshqa aud":      sign(func(c jwt.MapClaims) { c["aud"] = "com.other.app" }),
		"boshqa iss":      sign(func(c jwt.MapClaims) { c["iss"] = "https://evil.example" }),
		"muddati o'tgan":  sign(func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() }),
		"sub yo'q":        sign(func(c jwt.MapClaims) { delete(c, "sub") }),
		"noto'g'ri nonce": sign(func(c jwt.MapClaims) { c["nonce"] = "00" }),
	}
	for name, tok := range cases {
		if _, err := v.Verify(ctx, tok, nonce); err == nil {
			t.Errorf("%s: qabul qilinmasligi kerak edi", name)
		}
	}
	// Boshqa kalit bilan imzolangan.
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	tk := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": appleIssuer, "aud": "uz.yoldosh.app", "sub": "x", "exp": time.Now().Add(time.Hour).Unix()})
	tk.Header["kid"] = "k1"
	bad, _ := tk.SignedString(other)
	if _, err := v.Verify(ctx, bad, ""); err == nil {
		t.Error("begona imzo qabul qilindi")
	}
	if _, err := NewAppleJWKS(nil).Verify(ctx, sign(nil), nonce); err != ErrAppleNotConfigured {
		t.Errorf("sozlanmagan: %v", err)
	}
}

func TestAppleClientNotConfigured(t *testing.T) {
	c, err := NewAppleClient("9K5PUA4S5P", "", "uz.yoldosh.app", "")
	if err != nil || c.Configured() {
		t.Fatalf("p8 siz sozlanmagan bo'lishi kerak: %v", err)
	}
	if _, err := NewAppleClient("T", "K", "uz.yoldosh.app", "not a pem"); err == nil {
		t.Fatal("yomon p8 xato bermadi")
	}
}
