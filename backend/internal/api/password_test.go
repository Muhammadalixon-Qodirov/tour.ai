package api

import (
	"testing"

	"yoldosh/internal/mail"
)

// Email + parol: ro'yxatdan o'tish (kod bilan tasdiq), kirish, parolni unutish va almashtirish.
func TestPasswordAccounts(t *testing.T) {
	box := &mail.Capture{}
	origMail := testAPI.mailer
	defer func() { testAPI.mailer = origMail }()
	testAPI.mailer = box
	testAPI.limiter = NewLimiter()
	var e struct{ Error apiError }
	const email, pw1, pw2, pw3 = "parol@test.local", "birinchi-parol", "ikkinchi-parol", "uchinchi-parol"
	pub := &client{t: t, lang: "uz"}

	// 1. Validatsiya: qisqa parol, noto'g'ri email.
	if code := pub.do("POST", "/api/v1/auth/register", map[string]string{"email": email, "password": "123"}, &e); code != 400 || e.Error.Fields["password"] == "" {
		t.Fatalf("short password: %d %+v", code, e)
	}
	if code := pub.do("POST", "/api/v1/auth/register", map[string]string{"email": "xato", "password": pw1}, &e); code != 400 {
		t.Fatalf("bad email: %d", code)
	}

	// 2. Ro'yxatdan o'tish: kod keladi; tasdiqlanmaguncha hisob yo'q, kirib bo'lmaydi.
	if code := pub.do("POST", "/api/v1/auth/register", map[string]string{"email": email, "password": pw1, "name": "Dilnoza"}, nil); code != 202 {
		t.Fatalf("register: %d", code)
	}
	if code := pub.do("POST", "/api/v1/auth/login", map[string]string{"email": email, "password": pw1}, &e); code != 401 || e.Error.Code != "invalid_credentials" {
		t.Fatalf("login before verify: %d %+v", code, e)
	}
	if code := pub.do("POST", "/api/v1/auth/register/verify", map[string]string{"email": email, "code": "000000"}, &e); code != 400 || e.Error.Code != "code_invalid" {
		t.Fatalf("wrong code: %d %+v", code, e)
	}
	anon := newClient(t, "pw-device-0001")
	var s session
	if code := anon.do("POST", "/api/v1/auth/register/verify", map[string]string{"email": email, "code": lastCode(t, box, email), "deviceId": "pw-device-0001"}, &s); code != 200 || !s.IsNewUser || s.RefreshToken == "" {
		t.Fatalf("verify: %d %+v", code, s)
	}
	if s.User.DisplayName == nil || *s.User.DisplayName != "Dilnoza" || !has(s.User.AuthProviders, "password") {
		t.Fatalf("user: %+v", s.User)
	}

	// 3. Shu email bilan qayta ro'yxatdan o'tib bo'lmaydi; kirish ishlaydi; noto'g'ri parol rad etiladi.
	if code := pub.do("POST", "/api/v1/auth/register", map[string]string{"email": email, "password": pw2}, &e); code != 409 || e.Error.Code != "email_taken" {
		t.Fatalf("taken: %d %+v", code, e)
	}
	if code := pub.do("POST", "/api/v1/auth/login", map[string]string{"email": "PAROL@test.local", "password": pw1}, &s); code != 200 || s.IsNewUser {
		t.Fatalf("login: %d", code)
	}
	firstRefresh := s.RefreshToken
	if code := pub.do("POST", "/api/v1/auth/login", map[string]string{"email": email, "password": "noto-gri-parol"}, &e); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}

	// 4. Parolni unutdim: noma'lum email ham 202, xat ketmaydi; haqiqiy email ga kod keladi.
	sent := len(box.Sent)
	if code := pub.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": "yoq@test.local"}, nil); code != 202 || len(box.Sent) != sent {
		t.Fatalf("forgot unknown: %d", code)
	}
	testAPI.limiter = NewLimiter()
	if code := pub.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": email}, nil); code != 202 {
		t.Fatalf("forgot: %d", code)
	}
	resetCode := lastCode(t, box, email)
	if code := pub.do("POST", "/api/v1/auth/password/reset", map[string]string{"email": email, "code": resetCode, "password": "qisqa"}, &e); code != 400 {
		t.Fatalf("reset short: %d", code)
	}
	if code := pub.do("POST", "/api/v1/auth/password/reset", map[string]string{"email": email, "code": resetCode, "password": pw2}, &s); code != 200 || s.Token == "" {
		t.Fatalf("reset: %d", code)
	}
	if code := pub.do("POST", "/api/v1/auth/password/reset", map[string]string{"email": email, "code": resetCode, "password": pw3}, &e); code != 400 || e.Error.Code != "code_invalid" {
		t.Fatalf("reset reuse: %d %+v", code, e)
	}
	// boshqa qurilmadagi eski sessiya yopilgan
	if code := pub.do("POST", "/api/v1/auth/refresh", map[string]string{"refreshToken": firstRefresh}, &e); code != 401 {
		t.Fatalf("old refresh still works: %d", code)
	}
	if code := pub.do("POST", "/api/v1/auth/login", map[string]string{"email": email, "password": pw1}, &e); code != 401 {
		t.Fatalf("old password still works: %d", code)
	}

	// 5. Kirgan holda almashtirish: joriy parol tekshiriladi.
	me := &client{t: t, lang: "uz", token: s.Token}
	if code := me.do("POST", "/api/v1/auth/password", map[string]string{"currentPassword": "xato-parol", "newPassword": pw3}, &e); code != 400 || e.Error.Code != "wrong_password" {
		t.Fatalf("change wrong current: %d %+v", code, e)
	}
	if code := me.do("POST", "/api/v1/auth/password", map[string]string{"currentPassword": pw2, "newPassword": pw3}, &s); code != 200 || s.Token == "" {
		t.Fatalf("change: %d", code)
	}
	if code := pub.do("POST", "/api/v1/auth/login", map[string]string{"email": email, "password": pw3}, nil); code != 200 {
		t.Fatalf("login new password: %d", code)
	}

	// 6. Email kod bilan ochilgan (parolsiz) hisob "parolni unutdim" orqali parol qo'ya oladi.
	const codeOnly = "kodli@test.local"
	testAPI.limiter = NewLimiter()
	pub.do("POST", "/api/v1/auth/email/start", map[string]string{"email": codeOnly}, nil)
	if code := pub.do("POST", "/api/v1/auth/email/verify", map[string]string{"email": codeOnly, "code": lastCode(t, box, codeOnly)}, &s); code != 200 || has(s.User.AuthProviders, "password") {
		t.Fatalf("code login: %d %+v", code, s.User)
	}
	if code := pub.do("POST", "/api/v1/auth/login", map[string]string{"email": codeOnly, "password": pw1}, &e); code != 401 {
		t.Fatalf("passwordless login: %d", code)
	}
	pub.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": codeOnly}, nil)
	if code := pub.do("POST", "/api/v1/auth/password/reset", map[string]string{"email": codeOnly, "code": lastCode(t, box, codeOnly), "password": pw1}, &s); code != 200 || !has(s.User.AuthProviders, "password") {
		t.Fatalf("set first password: %d %+v", code, s.User)
	}
}

func has(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
