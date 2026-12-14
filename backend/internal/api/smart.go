package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"yoldosh/internal/smart"
)

// POST /api/v1/smart/intent {text, prev?} — "Aqlli yig'ish": foydalanuvchi gapini (ovozdan matn yoki yozgani)
// tartibli so'rovga aylantiradi. AI (Groq, JSON) — asosiy; ishlamasa yoki javob buzuq bo'lsa kalit so'zlar.
// Joylarni tanlash ilovada (shahar joylari allaqachon yuklangan) — bu yerda faqat tushunish.
type smartIntentReq struct {
	Text string        `json:"text"`
	Prev *smart.Intent `json:"prev"`
}

func (s *Server) smartIntent(w http.ResponseWriter, r *http.Request) {
	var req smartIntentReq
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if n := utf8.RuneCountInString(req.Text); n < 2 || n > 600 {
		writeValidation(w, r, fieldErrors{"text": "2..600 chars"})
		return
	}
	var prev *smart.Intent
	if req.Prev != nil {
		p := req.Prev.Normalize()
		prev = &p
	}
	mode := "rules"
	in := smart.Rules(req.Text, prev)
	if s.intentAI != nil && aiAllowed(r) {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		raw, err := s.intentAI.JSON(ctx, smart.SystemPrompt, smart.UserMessage(req.Text, prev), 400)
		cancel()
		if err == nil {
			if ai, ok := smart.ParseAI(raw); ok {
				in, mode = ai, "ai"
			}
		} else {
			slog.Warn("smart intent: AI ishlamadi, kalit so'zlar", "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"intent": in, "mode": mode})
}
