package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// AppleIdentity — tekshirilgan Apple identity token mazmuni.
type AppleIdentity struct {
	Sub           string
	Email         string
	EmailVerified bool
}

type AppleVerifier interface {
	// Verify — identity tokenni tekshiradi. rawNonce bo'sh bo'lmasa, tokendagi nonce = sha256(rawNonce) bo'lishi shart.
	Verify(ctx context.Context, idToken, rawNonce string) (AppleIdentity, error)
}

var ErrAppleNotConfigured = errors.New("apple client id lar sozlanmagan")

const appleIssuer = "https://appleid.apple.com"

// AppleJWKS — Apple identity tokenini Apple ning ochiq kalitlari bilan tekshiradi.
type AppleJWKS struct {
	ClientIDs []string // ruxsat etilgan aud: iOS bundle id (va web uchun Services ID bo'lsa)
	KeysURL   string
	HTTP      *http.Client
	Now       func() time.Time

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

func NewAppleJWKS(clientIDs []string) *AppleJWKS {
	return &AppleJWKS{ClientIDs: clientIDs, KeysURL: appleIssuer + "/auth/keys",
		HTTP: &http.Client{Timeout: 5 * time.Second}, Now: time.Now}
}

type appleClaims struct {
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"` // Apple ba'zan "true" satr sifatida beradi
	Nonce         string `json:"nonce"`
	jwt.RegisteredClaims
}

func (a *AppleJWKS) Verify(ctx context.Context, idToken, rawNonce string) (AppleIdentity, error) {
	if len(a.ClientIDs) == 0 {
		return AppleIdentity{}, ErrAppleNotConfigured
	}
	c := &appleClaims{}
	_, err := jwt.ParseWithClaims(idToken, c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return a.key(ctx, kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithTimeFunc(a.Now),
		jwt.WithLeeway(30*time.Second), jwt.WithIssuer(appleIssuer))
	if err != nil {
		return AppleIdentity{}, fmt.Errorf("apple token: %w", err)
	}
	if !slices.ContainsFunc(c.Audience, func(x string) bool { return slices.Contains(a.ClientIDs, x) }) {
		return AppleIdentity{}, errors.New("apple token: aud bizning ilova emas")
	}
	if c.Subject == "" {
		return AppleIdentity{}, errors.New("apple token: sub yo'q")
	}
	if rawNonce != "" {
		sum := sha256.Sum256([]byte(rawNonce))
		if !strings.EqualFold(c.Nonce, hex.EncodeToString(sum[:])) {
			return AppleIdentity{}, errors.New("apple token: nonce mos emas")
		}
	}
	verified := false
	switch v := c.EmailVerified.(type) {
	case bool:
		verified = v
	case string:
		verified = v == "true"
	}
	return AppleIdentity{Sub: c.Subject, Email: strings.ToLower(strings.TrimSpace(c.Email)), EmailVerified: verified}, nil
}

func (a *AppleJWKS) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if k, ok := a.keys[kid]; ok && a.Now().Sub(a.fetched) < 24*time.Hour {
		return k, nil
	}
	if err := a.refresh(ctx); err != nil {
		return nil, err
	}
	if k, ok := a.keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("apple kaliti topilmadi: %q", kid)
}

func (a *AppleJWKS) refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.KeysURL, nil)
	if err != nil {
		return err
	}
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("apple keys: status %d", resp.StatusCode)
	}
	var body struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range body.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if len(keys) == 0 {
		return errors.New("apple keys: kalit yo'q")
	}
	a.keys, a.fetched = keys, a.Now()
	return nil
}

// ---------- Token almashish va bekor qilish (Apple 5.1.1(v)) ----------

// AppleTokens — authorization code ni refresh tokenga almashtiradi va hisob o'chirilganda uni bekor qiladi.
// Sign in with Apple kaliti (.p8) sozlanmagan bo'lsa Configured() false: kirish ishlayveradi, faqat bekor qilish bo'lmaydi.
type AppleTokens interface {
	Configured() bool
	Exchange(ctx context.Context, code string) (refreshToken string, err error)
	Revoke(ctx context.Context, refreshToken string) error
}

type AppleClient struct {
	TeamID   string
	KeyID    string
	ClientID string // bundle id
	Key      *ecdsa.PrivateKey
	BaseURL  string
	HTTP     *http.Client
	Now      func() time.Time
}

// NewAppleClient — p8 kaliti (PEM matni) bo'lmasa yoki o'qilmasa sozlanmagan klient qaytaradi.
func NewAppleClient(teamID, keyID, clientID, p8 string) (*AppleClient, error) {
	c := &AppleClient{TeamID: teamID, KeyID: keyID, ClientID: clientID, BaseURL: appleIssuer,
		HTTP: &http.Client{Timeout: 10 * time.Second}, Now: time.Now}
	if strings.TrimSpace(p8) == "" {
		return c, nil
	}
	block, _ := pem.Decode([]byte(strings.ReplaceAll(p8, `\n`, "\n")))
	if block == nil {
		return c, errors.New("apple p8: PEM emas")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return c, fmt.Errorf("apple p8: %w", err)
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return c, errors.New("apple p8: EC kalit emas")
	}
	c.Key = ec
	return c, nil
}

func (c *AppleClient) Configured() bool {
	return c != nil && c.Key != nil && c.TeamID != "" && c.KeyID != "" && c.ClientID != ""
}

// clientSecret — Apple talab qiladigan ES256 JWT (5 daqiqalik yetadi).
func (c *AppleClient) clientSecret() (string, error) {
	now := c.Now()
	t := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.RegisteredClaims{
		Issuer: c.TeamID, Subject: c.ClientID, Audience: jwt.ClaimStrings{appleIssuer},
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(5 * time.Minute)),
	})
	t.Header["kid"] = c.KeyID
	return t.SignedString(c.Key)
}

func (c *AppleClient) post(ctx context.Context, path string, form url.Values) (*http.Response, error) {
	secret, err := c.clientSecret()
	if err != nil {
		return nil, err
	}
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.HTTP.Do(req)
}

func (c *AppleClient) Exchange(ctx context.Context, code string) (string, error) {
	if !c.Configured() {
		return "", errors.New("apple kaliti sozlanmagan")
	}
	resp, err := c.post(ctx, "/auth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var body struct {
		RefreshToken string `json:"refresh_token"`
		Error        string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != http.StatusOK || body.RefreshToken == "" {
		return "", fmt.Errorf("apple token almashish: status %d %s", resp.StatusCode, body.Error)
	}
	return body.RefreshToken, nil
}

func (c *AppleClient) Revoke(ctx context.Context, refreshToken string) error {
	if !c.Configured() {
		return errors.New("apple kaliti sozlanmagan")
	}
	resp, err := c.post(ctx, "/auth/revoke", url.Values{"token": {refreshToken}, "token_type_hint": {"refresh_token"}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("apple revoke: status %d", resp.StatusCode)
	}
	return nil
}
