package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"yoldosh/internal/auth"
	mailer "yoldosh/internal/mail"
	"yoldosh/internal/store"
)

// Sayohatchilar uchun email + parol (Google va eski email-kod kirishi bilan bir qatorda).
//
//	POST /auth/register          { email, password, name?, deviceId? }        → 202 kod yuborildi | 409 email_taken
//	POST /auth/register/verify   { email, code, deviceId? }                   → 200 sessiya (isNewUser)
//	POST /auth/login             { email, password, deviceId? }               → 200 sessiya | 401 invalid_credentials
//	POST /auth/password/forgot   { email }                                    → 202 (har doim; email borligi bilinmaydi)
//	POST /auth/password/reset    { email, code, password, deviceId? }         → 200 sessiya; boshqa sessiyalar yopiladi
//	POST /auth/password          { currentPassword?, newPassword, deviceId? } → 200 yangi sessiya (kirgan foydalanuvchi)
//
// Hisob faqat email kod bilan tasdiqlangandan keyin ochiladi: parol xeshi va ism shu paytgacha
// auth_codes.data da turadi. Kod yoki Google bilan ochilgan hisob "parolni unutdim" orqali parol
// qo'ya oladi (kod email egaligini tasdiqlaydi). Kirishda Bearer da anonim token bo'lsa, anonim
// ma'lumotlar hisobga ko'chadi (email-kod kirishidagidek).

const (
	minUserPassword = 8
	maxUserPassword = 128
)

func validUserPassword(pw string) (string, bool) {
	n := len([]rune(pw))
	if n < minUserPassword || n > maxUserPassword || strings.TrimSpace(pw) == "" {
		return fmt.Sprintf("%d..%d chars", minUserPassword, maxUserPassword), false
	}
	return "", true
}

type signupData struct {
	PasswordHash string `json:"passwordHash"`
	Name         string `json:"name,omitempty"`
}

// sendCode — kodni yaratadi va yuboradi. Chegara oshsa 429, email sozlanmagan bo'lsa 503 (yozilgan bo'lsa false).
func (s *Server) sendCode(w http.ResponseWriter, r *http.Request, email, purpose string, data []byte) bool {
	ctx := r.Context()
	n, err := s.store.CountRecentCodes(ctx, email, s.now().Add(-codeTTL))
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if n >= codesPerWindow {
		w.Header().Set("Retry-After", "600")
		writeError(w, r, http.StatusTooManyRequests, "rate_limited", true)
		return false
	}
	code := randomCode()
	if err := s.store.CreateAuthCodeFor(ctx, email, purpose, s.codeHash(email, code), s.now().Add(codeTTL), data); err != nil {
		s.internalError(w, r, err)
		return false
	}
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := s.mailer.Send(sendCtx, purposeEmail(s.cfg.AppName, langOf(r), email, code, purpose)); err != nil {
		if errors.Is(err, mailer.ErrNotConfigured) {
			writeError(w, r, http.StatusServiceUnavailable, "email_unavailable", false)
			return false
		}
		slog.Error("kod xati yuborilmadi", "err", err, "purpose", purpose)
		writeError(w, r, http.StatusServiceUnavailable, "email_unavailable", true)
		return false
	}
	return true
}

func purposeEmail(app, lang, to, code, purpose string) mailer.Message {
	if app == "" {
		app = "Safar"
	}
	// [subject, lead, note]
	t := map[string]map[string][3]string{
		store.CodeSignup: {
			"uz": {app + ": tasdiqlash kodi %s", "Ro'yxatdan o'tishni tasdiqlash kodi", "Kod 10 daqiqa amal qiladi. Agar siz ro'yxatdan o'tmayotgan bo'lsangiz, bu xatni e'tiborsiz qoldiring."},
			"ru": {app + ": код подтверждения %s", "Код подтверждения регистрации", "Код действует 10 минут. Если вы не регистрировались, просто проигнорируйте письмо."},
			"en": {app + ": confirmation code %s", "Your sign-up confirmation code", "The code is valid for 10 minutes. If you didn't sign up, you can ignore this email."},
		},
		store.CodeReset: {
			"uz": {app + ": parolni tiklash kodi %s", "Parolni tiklash kodi", "Kod 10 daqiqa amal qiladi. Agar parolni siz tiklamayotgan bo'lsangiz, xatni e'tiborsiz qoldiring: parolingiz o'zgarmaydi."},
			"ru": {app + ": код сброса пароля %s", "Код для сброса пароля", "Код действует 10 минут. Если вы не сбрасывали пароль, проигнорируйте письмо: пароль не изменится."},
			"en": {app + ": password reset code %s", "Your password reset code", "The code is valid for 10 minutes. If you didn't ask to reset your password, ignore this email: it stays the same."},
		},
	}
	set, ok := t[purpose]
	if !ok {
		return codeEmail(app, lang, to, code)
	}
	m, ok := set[lang]
	if !ok {
		m = set["en"]
	}
	text := fmt.Sprintf("%s: %s\n\n%s", m[1], code, m[2])
	body := fmt.Sprintf(`<div style="font-family:system-ui,sans-serif;max-width:420px;margin:auto;padding:24px;color:#102a2e">
<p style="color:#0f8f7e;font-weight:700;font-size:18px">%s</p><p>%s:</p>
<p style="font-size:32px;font-weight:700;letter-spacing:6px;margin:16px 0">%s</p>
<p style="color:#55706c;font-size:14px">%s</p></div>`, html.EscapeString(app), m[1], code, m[2])
	return mailer.Message{To: to, Subject: fmt.Sprintf(m[0], code), Text: text, HTML: body}
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Name     string `json:"name"`
		DeviceID string `json:"deviceId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	fe := fieldErrors{}
	email, ok := normalizeEmail(req.Email)
	if !ok {
		fe.add("email", "invalid email")
	}
	if hint, ok := validUserPassword(req.Password); !ok {
		fe.add("password", hint)
	}
	name := strings.TrimSpace(req.Name)
	if name != "" && (len([]rune(name)) < 2 || len([]rune(name)) > 40) {
		fe.add("name", "2..40 chars")
	}
	if len(fe) > 0 {
		writeValidation(w, r, fe)
		return
	}
	// Paroli bor hisob — kirish yoki "parolni unutdim". Paroli yo'q (Google/kod) hisob esa shu yo'l
	// bilan parol qo'ya oladi: kod email egaligini tasdiqlaydi.
	if _, hash, err := s.store.UserPassword(r.Context(), email); err == nil && hash != "" {
		writeError(w, r, http.StatusConflict, "email_taken", false)
		return
	} else if err != nil && !isNotFound(err) {
		s.internalError(w, r, err)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	data, _ := json.Marshal(signupData{PasswordHash: hash, Name: name})
	if !s.sendCode(w, r, email, store.CodeSignup, data) {
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"sent": true, "expiresInSec": int(codeTTL.Seconds())})
}

// consumeCode — kodni tekshiradi; xato bo'lsa javobni yozadi va false qaytaradi.
func (s *Server) consumeCode(w http.ResponseWriter, r *http.Request, email, code, purpose string) ([]byte, bool) {
	data, err := s.store.ConsumeAuthCodeFor(r.Context(), email, purpose, s.codeHash(email, code), s.now())
	switch {
	case errors.Is(err, store.ErrCodeInvalid):
		writeError(w, r, http.StatusBadRequest, "code_invalid", false)
		return nil, false
	case errors.Is(err, store.ErrCodeLocked):
		writeError(w, r, http.StatusTooManyRequests, "code_locked", false)
		return nil, false
	case err != nil:
		s.internalError(w, r, err)
		return nil, false
	}
	return data, true
}

func (s *Server) registerVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Code     string `json:"code"`
		DeviceID string `json:"deviceId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	email, ok := normalizeEmail(req.Email)
	code := strings.TrimSpace(req.Code)
	if !ok || len(code) != 6 {
		writeValidation(w, r, fieldErrors{"email/code": "email and 6-digit code required"})
		return
	}
	raw, ok := s.consumeCode(w, r, email, code, store.CodeSignup)
	if !ok {
		return
	}
	var d signupData
	if err := json.Unmarshal(raw, &d); err != nil || d.PasswordHash == "" {
		writeError(w, r, http.StatusBadRequest, "code_invalid", false)
		return
	}
	// Login anonim foydalanuvchini joyida hisobga aylantirsa "yangi" demaydi; ro'yxatdan o'tishda esa
	// shu email bilan hisob avval bo'lmagan bo'lsa, hisob yangi ("Siz haqingizda" qadami shunga qaraydi).
	_, _, prevErr := s.store.UserPassword(r.Context(), email)
	if prevErr != nil && !isNotFound(prevErr) {
		s.internalError(w, r, prevErr)
		return
	}
	u, created, err := s.store.Login(r.Context(), store.Identity{Email: &email, Name: d.Name}, s.anonFromBearer(r), req.DeviceID, langOf(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	isNew := created || isNotFound(prevErr)
	if err := s.store.SetUserPassword(r.Context(), u.ID, d.PasswordHash, s.now()); err != nil {
		s.internalError(w, r, err)
		return
	}
	u.HasPassword = true
	s.issueSession(w, r, u, req.DeviceID, isNew)
}

func (s *Server) passwordLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		DeviceID string `json:"deviceId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok || req.Password == "" {
		writeValidation(w, r, fieldErrors{"email/password": "required"})
		return
	}
	_, hash, err := s.store.UserPassword(r.Context(), email)
	if err != nil && !isNotFound(err) {
		s.internalError(w, r, err)
		return
	}
	// Hisob yoki parol yo'q bo'lsa ham tekshiruv bajariladi (VerifyPassword "" uchun soxta xesh oladi):
	// javob vaqtidan email borligini bilib bo'lmasin.
	if !auth.VerifyPassword(hash, req.Password) || hash == "" {
		writeError(w, r, http.StatusUnauthorized, "invalid_credentials", false)
		return
	}
	u, _, err := s.store.Login(r.Context(), store.Identity{Email: &email}, s.anonFromBearer(r), req.DeviceID, langOf(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.issueSession(w, r, u, req.DeviceID, false)
}

func (s *Server) passwordForgot(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok {
		writeValidation(w, r, fieldErrors{"email": "invalid email"})
		return
	}
	resp := map[string]any{"sent": true, "expiresInSec": int(codeTTL.Seconds())}
	if _, err := s.store.UserByEmail(r.Context(), email); err != nil {
		if !isNotFound(err) {
			slog.Error("parolni tiklash: qidiruv", "err", err)
		}
		writeJSON(w, http.StatusAccepted, resp) // hisob yo'q: javob baribir bir xil
		return
	}
	if !s.sendCode(w, r, email, store.CodeReset, nil) {
		return
	}
	writeJSON(w, http.StatusAccepted, resp)
}

func (s *Server) passwordReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Code     string `json:"code"`
		Password string `json:"password"`
		DeviceID string `json:"deviceId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	email, ok := normalizeEmail(req.Email)
	code := strings.TrimSpace(req.Code)
	if !ok || len(code) != 6 {
		writeValidation(w, r, fieldErrors{"email/code": "email and 6-digit code required"})
		return
	}
	if hint, ok := validUserPassword(req.Password); !ok {
		writeValidation(w, r, fieldErrors{"password": hint})
		return
	}
	if _, ok := s.consumeCode(w, r, email, code, store.CodeReset); !ok {
		return
	}
	u, err := s.store.UserByEmail(r.Context(), email)
	if isNotFound(err) {
		writeError(w, r, http.StatusBadRequest, "code_invalid", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.store.SetUserPassword(r.Context(), u.ID, hash, s.now()); err != nil {
		s.internalError(w, r, err)
		return
	}
	// Parol tiklandi: boshqa qurilmalardagi sessiyalar yopiladi, shu qurilmaga yangisi beriladi.
	if err := s.store.RevokeAllRefresh(r.Context(), u.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	u, _, err = s.store.Login(r.Context(), store.Identity{Email: &email}, s.anonFromBearer(r), req.DeviceID, langOf(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.issueSession(w, r, u, req.DeviceID, false)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
		DeviceID        string `json:"deviceId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	u, err := s.store.User(r.Context(), userOf(r))
	if err != nil {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", false)
		return
	}
	if u.Email == nil {
		// Anonim qurilma yoki emailsiz Google hisobi: parol bilan kirishning o'zi bo'lmaydi.
		writeError(w, r, http.StatusBadRequest, "email_required", false)
		return
	}
	if hint, ok := validUserPassword(req.NewPassword); !ok {
		writeValidation(w, r, fieldErrors{"newPassword": hint})
		return
	}
	current, err := s.store.PasswordHashOf(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// Parol bor bo'lsa joriysi so'raladi; Google yoki kod bilan ochilgan hisob birinchi parolini shunchaki qo'yadi.
	if current != "" && !auth.VerifyPassword(current, req.CurrentPassword) {
		writeError(w, r, http.StatusBadRequest, "wrong_password", false)
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.store.SetUserPassword(r.Context(), u.ID, hash, s.now()); err != nil {
		s.internalError(w, r, err)
		return
	}
	if current != "" {
		// Parol almashtirildi: boshqa qurilmalardagi sessiyalar yopiladi.
		if err := s.store.RevokeAllRefresh(r.Context(), u.ID); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	u.HasPassword = true
	s.issueSession(w, r, u, req.DeviceID, false)
}
