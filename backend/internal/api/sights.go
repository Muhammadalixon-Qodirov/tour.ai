package api

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"yoldosh/internal/i18n"
	"yoldosh/internal/store"
)

// Viloyat kartasidagi son ("Toshkent · 714 ta joy") ichkaridagi ro'yxat bilan bir xil bo'lishi uchun:
// ilovadagi isSight (mobile src/lib/sights.ts) qoidalarining aynan nusxasi va ro'yxat qanday yuklansa
// (/places, 50 tadan sahifa, har sahifada cleanPlaces) — son ham shunday hisoblanadi. 15 daqiqa keshlanadi.
// Qoidalar o'zgarsa — IKKALA joyda ham o'zgartiring.

var (
	sightNot    = []string{"restaurant", "cafe", "hotel"}
	sightBar    = regexp.MustCompile(`(?i)(bar|pub|lounge)$|\b(bar|pub|lounge)\b|бар(\s|$)|паб|кальян|hookah`)
	sightFood   = regexp.MustCompile(`(?i)\b(cafe|caf[eé]|kafe|fast\s?food)\b|кафе|ночн\w* клуб|night\s?club|tungi klub`)
	sightShop   = regexp.MustCompile(`(?i)\bmarket\b|магазин|супермаркет|минимаркет|supermarket|minimarket|do['ʻ’]?kon`)
	sightBazaar = regexp.MustCompile(`(?i)bozor|bazaar|bazar|базар|рынок`)
	sightOffice = regexp.MustCompile(`(?i)ass[oa]ts|ассоциац|association|bank-moliya|банковск\w* академ`)
	sightStay   = regexp.MustCompile(`(?i)sanatori|санатори|oromgoh|лагер|resort|курорт|mehmon uyi|guest\s?house|hostel|хостел|mehmonxona|hotel|отель|гостиниц|dam olish maskani|база отдыха|дом отдыха|\bcamp\b|кемпинг`)
	sightJunk   = regexp.MustCompile(`(?i)^(дача|park|парк|сквер|аллея|bulvar)$|захват улицы`)
)

// isSight — ilovadagi bilan bir xil: faqat ko'rish/sayr joylari.
func isSight(p store.Place) bool {
	if slices.Contains(sightNot, p.Category) {
		return false
	}
	n := p.Name
	if sightStay.MatchString(n) || sightJunk.MatchString(strings.TrimSpace(n)) {
		return false
	}
	switch p.Category {
	case "entertainment":
		return !(sightBar.MatchString(n) || sightFood.MatchString(n) || sightShop.MatchString(n))
	case "bazaar":
		return !(sightShop.MatchString(n) && !sightBazaar.MatchString(n))
	case "monument":
		return !sightOffice.MatchString(n)
	}
	return true
}

type sightCounter struct {
	mu   sync.Mutex
	at   map[string]time.Time
	vals map[string]int
}

// appPageSize — ilova shahar joylarini /places dan shu hajmda sahifalab yuklaydi (mobile src/api/remote.ts PAGE).
const appPageSize = 50

// sightsCount — shahar uchun ilova ro'yxatidagi son (kesh 15 daqiqa). Xato bo'lsa ok=false.
func (s *Server) sightsCount(ctx context.Context, city, lang string) (int, bool) {
	key := city + ":" + lang
	s.sights.mu.Lock()
	if t, ok := s.sights.at[key]; ok && time.Since(t) < 15*time.Minute {
		v := s.sights.vals[key]
		s.sights.mu.Unlock()
		return v, true
	}
	s.sights.mu.Unlock()
	all, err := s.store.ListPlaces(ctx, store.PlaceFilter{City: city, Limit: 20000}, i18n.Chain(lang))
	if err != nil {
		return 0, false
	}
	n := 0
	for i := 0; i < len(all); i += appPageSize {
		chunk := all[i:min(i+appPageSize, len(all))]
		for _, p := range cleanPlaces(chunk) { // ilova ham har sahifani alohida oladi
			if isSight(p) {
				n++
			}
		}
	}
	s.sights.mu.Lock()
	if s.sights.at == nil {
		s.sights.at, s.sights.vals = map[string]time.Time{}, map[string]int{}
	}
	s.sights.at[key], s.sights.vals[key] = time.Now(), n
	s.sights.mu.Unlock()
	return n, true
}
