package api

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"yoldosh/internal/auth"
	mailer "yoldosh/internal/mail"
	"yoldosh/internal/platform"
)

// Admin parolini tiklash va almashtirish.
//
//	POST /admin/auth/forgot    { email }                         → 202 (har doim, email borligi bilinmasin)
//	POST /admin/auth/reset     { token, password }               → 204 | 400 reset_invalid
//	POST /admin/auth/password  { currentPassword, newPassword }  → 200 yangi token (eski sessiyalar bekor)
//
// Tiklash havolasi 30 daqiqa amal qiladi va bir marta ishlatiladi; bazada faqat token xeshi turadi.
// Parol o'zgarganda admin_users.password_changed_at yangilanadi va requireAdmin undan oldin
// berilgan tokenlarni rad etadi: o'g'irlangan sessiya ham shu bilan yopiladi.

const (
	adminResetTTL     = 30 * time.Minute
	adminResetPerHour = 3
	minAdminPassword  = 10
	maxAdminPassword  = 128
)

func validAdminPassword(pw string) (string, bool) {
	n := len([]rune(pw))
	if n < minAdminPassword || n > maxAdminPassword {
		return fmt.Sprintf("%d..%d chars", minAdminPassword, maxAdminPassword), false
	}
	if strings.TrimSpace(pw) == "" {
		return "not blank", false
	}
	return "", true
}

func (s *Server) adminForgot(w http.ResponseWriter, r *http.Request) {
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
	// Javob har doim bir xil: email bazada bor-yo'qligini bu endpointdan bilib bo'lmaydi.
	defer writeJSON(w, http.StatusAccepted, map[string]bool{"sent": true})

	ctx := r.Context()
	a, err := s.store.AdminByEmail(ctx, email)
	if err != nil || a.Disabled {
		if err != nil && !isNotFound(err) {
			slog.Error("admin forgot: lookup", "err", err)
		}
		return
	}
	now := s.now()
	if n, err := s.store.CountRecentAdminResets(ctx, a.ID, now.Add(-time.Hour)); err != nil || n >= adminResetPerHour {
		return
	}
	token := randomToken()
	if err := s.store.CreateAdminReset(ctx, a.ID, tokenHash(token), now.Add(adminResetTTL), now); err != nil {
		slog.Error("admin forgot: save", "err", err)
		return
	}
	link := s.adminResetLink(token)
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := s.mailer.Send(sendCtx, adminResetEmail(s.cfg.AppName, langOf(r), a.Email, a.Name, link)); err != nil {
		slog.Error("admin forgot: xat yuborilmadi", "err", err, "admin", a.ID)
	}
}

func (s *Server) adminResetLink(token string) string {
	base := s.cfg.WebBaseURL
	if base == "" {
		base = platform.DefaultWebBaseURL
	}
	return base + "/admin/reset?token=" + url.QueryEscape(token)
}

func adminResetEmail(app, lang, to, name, link string) mailer.Message {
	if app == "" {
		app = "Safar"
	}
	t := map[string][4]string{
		"uz": {app + " panel: parolni tiklash", "Salom%s.\n\nBoshqaruv paneli uchun yangi parol qo'yish havolasi:\n%s\n\nHavola 30 daqiqa amal qiladi va bir marta ishlaydi. Agar buni siz so'ramagan bo'lsangiz, xatni e'tiborsiz qoldiring: parolingiz o'zgarmaydi.", "Yangi parol qo'yish", "Havola 30 daqiqa amal qiladi va bir marta ishlaydi. Agar buni siz so'ramagan bo'lsangiz, xatni e'tiborsiz qoldiring."},
		"ru": {app + " панель: сброс пароля", "Здравствуйте%s.\n\nСсылка, чтобы задать новый пароль для панели управления:\n%s\n\nСсылка действует 30 минут и работает один раз. Если вы не запрашивали сброс, просто проигнорируйте письмо: пароль не изменится.", "Задать новый пароль", "Ссылка действует 30 минут и работает один раз. Если вы не запрашивали сброс, проигнорируйте письмо."},
		"en": {app + " panel: reset your password", "Hello%s.\n\nUse this link to set a new password for the admin panel:\n%s\n\nThe link works once and expires in 30 minutes. If you didn't ask for this, ignore this email: your password stays the same.", "Set a new password", "The link works once and expires in 30 minutes. If you didn't ask for this, ignore this email."},
	}
	m, ok := t[lang]
	if !ok {
		m = t["uz"]
	}
	greet := ""
	if strings.TrimSpace(name) != "" {
		greet = ", " + strings.TrimSpace(name)
	}
	text := fmt.Sprintf(m[1], greet, link)
	body := fmt.Sprintf(`<div style="font-family:system-ui,sans-serif;max-width:440px;margin:auto;padding:24px;color:#1d1d1f">
<p style="color:#0b7f8c;font-weight:700;font-size:18px">%s</p>
<p><a href="%s" style="display:inline-block;background:#0b7f8c;color:#fff;text-decoration:none;font-weight:600;padding:12px 22px;border-radius:999px">%s</a></p>
<p style="color:#6e6e73;font-size:14px">%s</p>
<p style="color:#6e6e73;font-size:12px;word-break:break-all">%s</p></div>`,
		html.EscapeString(app), html.EscapeString(link), m[2], m[3], html.EscapeString(link))
	return mailer.Message{To: to, Subject: m[0], Text: text, HTML: body}
}

func (s *Server) adminReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if hint, ok := validAdminPassword(req.Password); !ok {
		writeValidation(w, r, fieldErrors{"password": hint})
		return
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		writeError(w, r, http.StatusBadRequest, "reset_invalid", false)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	now := s.now()
	id, err := s.store.UseAdminReset(r.Context(), tokenHash(token), now)
	if isNotFound(err) {
		writeError(w, r, http.StatusBadRequest, "reset_invalid", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.store.SetAdminPassword(r.Context(), id, hash, now); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) adminChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	a := adminOf(r)
	if hint, ok := validAdminPassword(req.NewPassword); !ok {
		writeValidation(w, r, fieldErrors{"newPassword": hint})
		return
	}
	if !auth.VerifyPassword(a.PasswordHash, req.CurrentPassword) {
		writeError(w, r, http.StatusBadRequest, "wrong_password", false)
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	now := s.now()
	if err := s.store.SetAdminPassword(r.Context(), a.ID, hash, now); err != nil {
		s.internalError(w, r, err)
		return
	}
	// Eski tokenlar endi bekor: shu sahifa uchun yangisi beriladi.
	tok, exp, err := s.signer.Issue(a.ID, a.Role, now)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "expiresAt": exp.UTC().Format(time.RFC3339),
		"admin": adminDTO{a.ID, a.Email, a.Name, a.Role}})
}
