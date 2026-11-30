package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"yoldosh/internal/domain"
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
	// PhotoLinks — rasm yo'q bo'lsa foydalanuvchini tashqi xaritaga yo'naltirish (Yandex/2GIS/Google).
	// Hamisha beriladi: rasm bo'lmasa (yoki funksiya o'chiq bo'lsa) frontend shu tugmalarni ko'rsatadi.
	PhotoLinks []nearbyLinkDTO `json:"photoLinks,omitempty"`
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

	resp := s.liveData(ctx, p, id)
	// Rasm bo'lmasa — tashqi xaritada rasmlarni ko'rish havolalari (hamma joy uchun, bepul).
	if resp.Photo == nil {
		resp.PhotoLinks = photoSearchLinks(p.Name, p.Loc)
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, resp)
}

// liveData — keshdan yoki tashqi manbadan jonli ma'lumot (rasm/reyting/hozir ochiq).
func (s *Server) liveData(ctx context.Context, p store.Place, id string) liveResp {
	// Kesh: yangi bo'lsa shuni qaytaramiz (tashqi chaqiruvsiz).
	if ext, ok, err := s.store.ExternalPlace(ctx, id); err == nil && ok && time.Since(ext.FetchedAt) < livePhotoTTL {
		return fromCache(ext)
	} else if err != nil {
		slog.Warn("livefill cache read", "place", id, "err", err)
	}

	// Kalit yo'q — funksiya o'chiq (deep-link baribir beriladi).
	if s.live == nil {
		return liveResp{Enabled: false}
	}

	res, err := s.live.Lookup(ctx, p.Name, p.Loc)
	if err != nil {
		// Tashqi manba xatosi — asosiy funksiya emas; keshga yozmaymiz (keyin qayta urinsin).
		slog.Warn("livefill lookup", "place", id, "err", err)
		return liveResp{Enabled: true, Found: false, Source: s.live.Source()}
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
		slog.Warn("livefill cache save", "place", id, "err", err)
	}
	out := fromCache(ext)
	out.OpenNow = res.OpenNow // yangi olindi — "hozir ochiq" ishonchli
	return out
}

// photoSearchLinks — joy nomi bo'yicha tashqi xaritalarda "rasmlarni ko'rish" havolalari (Yandex 66 ta rasm shu yerda).
func photoSearchLinks(name string, loc domain.LatLng) []nearbyLinkDTO {
	lat, lng := fmt.Sprintf("%.6f", loc.Lat), fmt.Sprintf("%.6f", loc.Lng)
	q := url.QueryEscape(name)
	yWeb := fmt.Sprintf("https://yandex.uz/maps/?mode=search&text=%s&ll=%s,%s&z=17", q, lng, lat)
	yApp := fmt.Sprintf("yandexmaps://maps.yandex.ru/?mode=search&text=%s&ll=%s,%s&z=17", q, lng, lat)
	gWeb := fmt.Sprintf("https://2gis.uz/search/%s?m=%s,%s/17", url.PathEscape(name), lng, lat)
	gApp := fmt.Sprintf("dgis://2gis.ru/search/%s", url.PathEscape(name))
	ggWeb := fmt.Sprintf("https://www.google.com/maps/search/%s/@%s,%s,17z", url.PathEscape(name), lat, lng)
	return []nearbyLinkDTO{
		{Provider: "yandex_maps", App: strp(yApp), Web: strp(yWeb)},
		{Provider: "2gis", App: strp(gApp), Web: strp(gWeb)},
		{Provider: "google_maps", Web: strp(ggWeb)},
	}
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
