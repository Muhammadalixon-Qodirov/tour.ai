package api

import (
	"context"
	"regexp"
	"testing"
	"time"

	"yoldosh/internal/auth"
	"yoldosh/internal/mail"
	"yoldosh/internal/platform"
	"yoldosh/internal/store"
)

var resetTokenRe = regexp.MustCompile(`token=([A-Za-z0-9_\-%]+)`)

func TestAdminPasswordReset(t *testing.T) {
	const email, pw1, pw2, pw3 = "reset@test.local", "first-password-1", "second-password-2", "third-password-3"
	ctx := context.Background()
	db, err := platform.OpenDB(ctx, testDBURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hash, _ := auth.HashPassword(pw1)
	if err := store.New(db).UpsertAdmin(ctx, NewAdminID(), email, "Reset", hash, "moderator"); err != nil {
		t.Fatal(err)
	}

	box := &mail.Capture{}
	origMail, origNow := testAPI.mailer, testAPI.now
	defer func() { testAPI.mailer, testAPI.now = origMail, origNow }()
	testAPI.mailer = box
	testAPI.limiter = NewLimiter()
	base := origNow()
	at := func(d time.Duration) { testAPI.now = func() time.Time { return base.Add(d) } }
	var e struct{ Error apiError }
	var sess struct{ Token string }

	pub := &client{t: t, lang: "uz"}
	login := func(pw string) (string, int) {
		var s struct{ Token string }
		code := pub.do("POST", "/api/v1/admin/auth/login", map[string]string{"email": email, "password": pw}, &s)
		return s.Token, code
	}
	me := func(tok string) int {
		c := &client{t: t, lang: "uz", token: tok}
		return c.do("GET", "/api/v1/admin/me", nil, nil)
	}

	old, code := login(pw1)
	if code != 200 {
		t.Fatalf("login: %d", code)
	}

	// 1. Noma'lum email ham 202 oladi va xat ketmaydi (email borligi bilinmaydi).
	if code := pub.do("POST", "/api/v1/admin/auth/forgot", map[string]string{"email": "nobody@test.local"}, nil); code != 202 {
		t.Fatalf("forgot unknown: %d", code)
	}
	if len(box.Sent) != 0 {
		t.Fatal("noma'lum emailga xat ketdi")
	}
	if code := pub.do("POST", "/api/v1/admin/auth/forgot", map[string]string{"email": "xato"}, &e); code != 400 {
		t.Fatalf("forgot invalid email: %d", code)
	}

	// 2. Haqiqiy admin: havola keladi.
	if code := pub.do("POST", "/api/v1/admin/auth/forgot", map[string]string{"email": "RESET@test.local"}, nil); code != 202 {
		t.Fatalf("forgot: %d", code)
	}
	if len(box.Sent) != 1 || box.Sent[0].To != email {
		t.Fatalf("xat: %+v", box.Sent)
	}
	m := resetTokenRe.FindStringSubmatch(box.Sent[0].Text)
	if m == nil {
		t.Fatalf("havola topilmadi: %s", box.Sent[0].Text)
	}
	token := m[1]

	// 3. Qisqa parol — validatsiya; noto'g'ri token — reset_invalid.
	if code := pub.do("POST", "/api/v1/admin/auth/reset", map[string]string{"token": token, "password": "short"}, &e); code != 400 || e.Error.Fields["password"] == "" {
		t.Fatalf("short password: %d %+v", code, e)
	}
	if code := pub.do("POST", "/api/v1/admin/auth/reset", map[string]string{"token": "not-a-token", "password": pw2}, &e); code != 400 || e.Error.Code != "reset_invalid" {
		t.Fatalf("bad token: %d %+v", code, e)
	}

	// 4. Muddati o'tgan havola ishlamaydi.
	at(31 * time.Minute)
	if code := pub.do("POST", "/api/v1/admin/auth/reset", map[string]string{"token": token, "password": pw2}, &e); code != 400 || e.Error.Code != "reset_invalid" {
		t.Fatalf("expired: %d %+v", code, e)
	}

	// 5. Muddat ichida: parol o'zgaradi, havola qayta ishlamaydi, eski sessiya yopiladi.
	at(time.Minute)
	if code := pub.do("POST", "/api/v1/admin/auth/reset", map[string]string{"token": token, "password": pw2}, nil); code != 204 {
		t.Fatalf("reset: %d", code)
	}
	if code := pub.do("POST", "/api/v1/admin/auth/reset", map[string]string{"token": token, "password": pw3}, &e); code != 400 || e.Error.Code != "reset_invalid" {
		t.Fatalf("reuse: %d %+v", code, e)
	}
	if code := me(old); code != 401 {
		t.Fatalf("eski token hali ishlaydi: %d", code)
	}
	if _, code := login(pw1); code != 401 {
		t.Fatalf("eski parol hali ishlaydi: %d", code)
	}
	tok2, code := login(pw2)
	if code != 200 || me(tok2) != 200 {
		t.Fatalf("yangi parol bilan kirish: %d", code)
	}

	// 6. Kirgan holda almashtirish: joriy parol tekshiriladi, yangi token beriladi, eskisi yopiladi.
	c2 := &client{t: t, lang: "uz", token: tok2}
	if code := c2.do("POST", "/api/v1/admin/auth/password", map[string]string{"currentPassword": "wrong-password", "newPassword": pw3}, &e); code != 400 || e.Error.Code != "wrong_password" {
		t.Fatalf("wrong current: %d %+v", code, e)
	}
	at(2 * time.Minute)
	if code := c2.do("POST", "/api/v1/admin/auth/password", map[string]string{"currentPassword": pw2, "newPassword": pw3}, &sess); code != 200 || sess.Token == "" {
		t.Fatalf("change: %d", code)
	}
	if me(tok2) != 401 || me(sess.Token) != 200 {
		t.Fatal("almashtirishdan keyin sessiyalar noto'g'ri")
	}
}
