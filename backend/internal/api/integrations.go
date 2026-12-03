package api

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"yoldosh/internal/pricing"
)

// Uzum anonim Bearer token ~12 soatda eskiradi. Admin uni qayta deploy qilmasdan yangilay oladi; token diskka
// (uploads volume ichida, maxfiy fayl — ommaga ochilmaydi) saqlanadi va qayta ishga tushganda yuklanadi.
// Token: brauzerda uzum.uz > DevTools > Network > graphql.uzum.uz so'rovi > Authorization sarlavhasi.

// uzumTokenPath — token saqlanadigan fayl (uploads volume ichida; SafeName jpg/mp4/mov dan boshqasini bermaydi,
// shuning uchun bu fayl /uploads/ orqali ommaga ochilmaydi).
func (s *Server) uzumTokenPath() string {
	return filepath.Join(s.cfg.UploadDir, ".uzum_token")
}

// loadUzumToken — startupda: diskdagi va env dagi tokenlardan muddati kechroq tugaydiganini tanlaydi
// (admin yangilagani env dan ustun). Diskda yo'q bo'lsa env ishlatiladi.
func (s *Server) loadUzumToken(envToken string) {
	envToken = strings.TrimSpace(envToken)
	chosen, src := envToken, "env"
	if b, err := os.ReadFile(s.uzumTokenPath()); err == nil {
		fileToken := strings.TrimSpace(string(b))
		if fileToken != "" && pricing.UzumTokenExpiry(fileToken).After(pricing.UzumTokenExpiry(envToken)) {
			chosen, src = fileToken, "disk"
		}
	}
	if chosen == "" {
		return
	}
	pricing.SetUzum(chosen, os.Getenv("UZUM_CLIENT_NAME"), os.Getenv("UZUM_CLIENT_VERSION"))
	exp := pricing.UzumExpiry()
	switch {
	case !pricing.UzumReady():
		slog.Warn("Uzum tokeni yuklandi, lekin muddati o'tgan — admin orqali yangilang", "manba", src, "muddati", exp.Format(time.RFC3339))
	case exp.IsZero():
		slog.Info("Uzum tokeni yuklandi (muddati noma'lum)", "manba", src)
	default:
		slog.Info("Uzum tokeni yuklandi", "manba", src, "muddati", exp.Format(time.RFC3339))
	}
}

// saveUzumToken — tokenni diskka yozadi (atomik: avval .tmp, keyin rename). Faqat log, xato bo'lsa ham token
// xotirada ishlaydi (lekin qayta ishga tushganda yo'qoladi).
func (s *Server) saveUzumToken(token string) {
	path := s.uzumTokenPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		slog.Error("Uzum tokenini saqlash: papka", "err", err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.TrimSpace(token)), 0o600); err != nil {
		slog.Error("Uzum tokenini saqlash: yozish", "err", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		slog.Error("Uzum tokenini saqlash: rename", "err", err)
	}
}

type uzumTokenReq struct {
	Bearer string `json:"bearer"`
}

func (s *Server) adminSetUzumToken(w http.ResponseWriter, r *http.Request) {
	var req uzumTokenReq
	if !decodeJSON(w, r, &req) {
		return
	}
	tok := strings.TrimSpace(req.Bearer)
	if n := len(strings.TrimPrefix(tok, "Bearer ")); n < 40 || n > 4000 {
		writeValidation(w, r, fieldErrors{"bearer": "Uzum Bearer token (brauzer DevTools dan)"})
		return
	}
	pricing.SetUzum(tok, "", "")
	if !pricing.UzumReady() { // muddati o'tgan token — qabul qilmaymiz (foyda yo'q)
		writeValidation(w, r, fieldErrors{"bearer": "token muddati o'tgan — brauzerdan yangisini oling"})
		return
	}
	s.saveUzumToken(tok)
	writeJSON(w, http.StatusOK, s.uzumStatus())
}

func (s *Server) adminUzumStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.uzumStatus())
}

// uzumRefresh — brauzerdagi bookmarklet uzum.uz sahifasidan tokenni olib shu yerga yuboradi (admin kirishsiz,
// maxfiy kalit bilan). Oddiy so'rov (text/plain) — CORS preflight bo'lmaydi; javobni o'qishi uchun uzum.uz
// origin'iga ruxsat beramiz. Kalit UZUM_REFRESH_KEY env da; bo'sh bo'lsa endpoint o'chiq.
func (s *Server) uzumRefresh(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); origin == "https://uzum.uz" || strings.HasSuffix(origin, ".uzum.uz") {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Add("Vary", "Origin")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if s.cfg.UzumRefreshKey == "" {
		writeError(w, r, http.StatusNotFound, "not_found", false)
		return
	}
	var req struct {
		Key    string `json:"key"`
		Bearer string `json:"bearer"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.Key), []byte(s.cfg.UzumRefreshKey)) != 1 {
		writeError(w, r, http.StatusUnauthorized, "bad_key", false)
		return
	}
	tok := strings.TrimSpace(req.Bearer)
	if n := len(strings.TrimPrefix(tok, "Bearer ")); n < 40 || n > 4000 {
		writeValidation(w, r, fieldErrors{"bearer": "Uzum token topilmadi"})
		return
	}
	pricing.SetUzum(tok, "", "")
	if !pricing.UzumReady() {
		writeValidation(w, r, fieldErrors{"bearer": "token muddati o'tgan"})
		return
	}
	s.saveUzumToken(tok)
	slog.Info("Uzum tokeni bookmarklet orqali yangilandi", "muddati", pricing.UzumExpiry().Format(time.RFC3339))
	writeJSON(w, http.StatusOK, s.uzumStatus())
}

func (s *Server) uzumStatus() map[string]any {
	st := map[string]any{"ready": pricing.UzumReady()}
	if exp := pricing.UzumExpiry(); !exp.IsZero() {
		st["expiresAt"] = exp.UTC().Format(time.RFC3339)
		st["expired"] = time.Now().After(exp)
	}
	return st
}
