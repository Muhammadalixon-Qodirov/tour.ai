package api

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"yoldosh/internal/store"
)

// Joy OCHILGANDA tashqi xaritadan (Google Places) jonli boyitish: rasm, reyting, "hozir ochiq".
// Faqat bitta joy uchun, keshlab — shunda API xarajati minimal, bazamiz esa asosiy manba bo'lib qoladi.
// Kalit sozlanmagan bo'lsa (s.live == nil) — {enabled:false}, hech qanday chaqiruv yo'q.

const (
	livePhotoTTL  = 30 * 24 * time.Hour // rasm/reyting 30 kun keshlanadi (ToS: 30 kundan oshmasin)
	liveOpenFresh = 2 * time.Hour       // "hozir ochiq" — faqat yangi olingan bo'lsa (vaqtga bog'liq)
)

type livePhotoDTO struct {
	URL         string `json:"url"`
	Attribution string `json:"attribution,omitempty"`
}

type liveResp struct {
	Enabled bool          `json:"enabled"`
	Found   bool          `json:"found"`
	Photo   *livePhotoDTO `json:"photo,omitempty"`
	Rating  *float64      `json:"rating,omitempty"`
	OpenNow *bool         `json:"openNow,omitempty"`
	Source  string        `json:"source,omitempty"`
}

// GET /api/v1/places/{id}/live
func (s *Server) placeLive(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	p, err := s.store.Place(ctx, id, []string{"en"})
	if isNotFound(err) || err == nil && p.Status != "published" {
		writeError(w, r, http.StatusNotFound, "place_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}

	// Kesh: yangi bo'lsa shuni qaytaramiz (tashqi chaqiruvsiz).
	if ext, ok, err := s.store.ExternalPlace(ctx, id); err == nil && ok && time.Since(ext.FetchedAt) < livePhotoTTL {
		s.writeLive(w, r, fromCache(ext))
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}

	// Kalit yo'q — funksiya o'chiq.
	if s.live == nil {
		writeJSON(w, http.StatusOK, liveResp{Enabled: false})
		return
	}

	res, err := s.live.Lookup(ctx, p.Name, p.Loc)
	if err != nil {
		// Tashqi manba xatosi — bu asosiy funksiya emas, 500 bermaymiz; keshga topilmadi deb yozib qo'ymaymiz
		// (keyingi urinishda qayta tekshirsin), shunchaki bo'sh javob.
		slog.Warn("livefill lookup", "place", id, "err", err)
		writeJSON(w, http.StatusOK, liveResp{Enabled: true, Found: false, Source: s.live.Source()})
		return
	}

	ext := store.External{PlaceID: id, Source: res.Source, Found: res.Found, Rating: res.Rating, OpenNow: res.OpenNow}
	// Rasmni O'ZIMIZNING media'ga saqlaymiz — Google kaliti hech qachon mijozga chiqmaydi.
	if len(res.PhotoBytes) > 0 {
		name := "ext-" + safeIDPart(id) + ".jpg"
		if url, err := s.media.Save(name, res.PhotoBytes); err == nil {
			ext.PhotoURL, ext.Attribution = url, res.Attribution
		} else {
			slog.Warn("livefill media save", "place", id, "err", err)
		}
	}
	if err := s.store.SaveExternal(ctx, ext); err != nil {
		s.internalError(w, r, err)
		return
	}
	out := fromCache(ext)
	out.OpenNow = res.OpenNow // yangi olindi — "hozir ochiq" ishonchli
	s.writeLive(w, r, out)
}

func (s *Server) writeLive(w http.ResponseWriter, r *http.Request, resp liveResp) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, resp)
}

// fromCache — keshlangan yozuvdan javob (openNow faqat yangi bo'lsa ishonchli).
func fromCache(e store.External) liveResp {
	resp := liveResp{Enabled: true, Found: e.Found, Rating: e.Rating, Source: e.Source}
	if e.PhotoURL != "" {
		resp.Photo = &livePhotoDTO{URL: e.PhotoURL, Attribution: e.Attribution}
	}
	if e.OpenNow != nil && time.Since(e.FetchedAt) < liveOpenFresh {
		resp.OpenNow = e.OpenNow // vaqtga bog'liq — eski bo'lsa ko'rsatmaymiz
	}
	return resp
}

// safeIDPart — media fayl nomi uchun xavfsiz qism (SafeName talabiga mos).
func safeIDPart(id string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, id)
}
