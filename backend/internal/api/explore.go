package api

import (
	"math"
	"net/http"
	"strconv"
	"strings"

	"yoldosh/internal/domain"
	"yoldosh/internal/i18n"
	"yoldosh/internal/store"
)

// Nuqta bo'yicha "atrofda nima bor" — foydalanuvchi xaritada bir nuqta belgilaydi (yoki bormoqchi bo'lgan joyni
// tanlaydi), shu nuqta atrofidagi turar joy, ovqatlanish, ko'rsa bo'ladigan joylar va kerakli xizmatlar keladi.
// "Yana" bosilsa frontend radiusM ni oshiradi (2000 → 5000 → 10000) va qayta so'raydi. Hammasi O'ZIMIZNING
// bazadan (OSM + egov + tadqiqot) — tashqi API ga pul ketmaydi. Joy ID shart emas, ixtiyoriy lat/lng yetadi.

const uzTZ = "Asia/Tashkent" // O'zbekiston bitta vaqt mintaqasida (UTC+5)

// exploreSights — "yana nima ko'rsa bo'ladi" uchun kategoriyalar.
var exploreSights = []string{"monument", "museum", "mosque", "gallery", "workshop", "park",
	"viewpoint", "bazaar", "theatre", "ecovillage", "entertainment"}

// exploreFun — "vaqt o'tkazaman / zerikdim" uchun: sayr, dam olish, ko'ngilochar joylar.
var exploreFun = []string{"park", "entertainment", "theatre", "viewpoint", "bazaar", "gallery", "ecovillage", "workshop"}

type exploreResp struct {
	Origin      map[string]any           `json:"origin"` // {location:{lat,lng}, radiusM}
	RadiusM     int                      `json:"radiusM"`
	Stays       []nearbyStay             `json:"stays"`
	Food        []nearbyPlace            `json:"food"`
	Sights      []nearbyPlace            `json:"sights"`
	Fun         []nearbyPlace            `json:"fun"` // faqat kinds=fun so'ralganda
	Services    map[string]nearbyService `json:"services"`
	Attribution string                   `json:"attribution"`
}

// GET /api/v1/explore?lat=&lng=&radiusM=2000&kinds=stays,food,sights,services&limit=6
func (s *Server) explore(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lang := langOf(r)
	q := r.URL.Query()
	loc, ok := parseLatLng(q.Get("lat") + "," + q.Get("lng"))
	if !ok || !loc.Valid() {
		writeError(w, r, http.StatusBadRequest, "bad_location", false)
		return
	}
	// radiusM — "yana" bosilganda frontend oshiradi; 200 m .. 30 km oralig'ida.
	radius := 2000.0
	if v := q.Get("radiusM"); v != "" {
		if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 {
			radius = math.Max(200, math.Min(30000, n))
		}
	}
	limit := 6
	if v := q.Get("limit"); v != "" {
		// "Yana" bosilganda ilova limitni 10 tadan oshiradi (10 → 20 → ... → 50).
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 50 {
			limit = n
		}
	}
	// qaysi bo'limlar kerak (standart — hammasi)
	want := map[string]bool{"stays": true, "food": true, "sights": true, "services": true}
	if v := q.Get("kinds"); v != "" {
		want = map[string]bool{}
		for _, k := range strings.Split(v, ",") {
			if k = strings.TrimSpace(k); k != "" {
				want[k] = true
			}
		}
	}
	budget := s.userBudget(r)
	tzLoc := tz(uzTZ)
	now := s.now().In(tzLoc)
	wd, minute := int(now.Weekday()), now.Hour()*60+now.Minute()

	resp := exploreResp{
		Origin:      map[string]any{"location": loc, "radiusM": int(radius)},
		RadiusM:     int(radius),
		Stays:       []nearbyStay{},
		Food:        []nearbyPlace{},
		Sights:      []nearbyPlace{},
		Fun:         []nearbyPlace{},
		Services:    map[string]nearbyService{},
		Attribution: "© OpenStreetMap contributors",
	}

	// ---- Turar joylar: radius ichida, turli narx toifasi aralash ----
	if want["stays"] {
		stays, err := s.store.Stays(ctx, store.StayFilter{Near: &loc, RadiusM: radius, Limit: 80})
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		resp.Stays = rankStays(s, stays, budget, limit, lang)
	}

	// ---- Ovqatlanish: hozir ochiqlari va tanlanganlar ustun ----
	if want["food"] {
		food, err := s.store.ListPlaces(ctx, store.PlaceFilter{Categories: []string{"restaurant", "cafe"},
			Near: &loc, RadiusM: radius, Limit: 100}, i18n.Chain(lang))
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		resp.Food = rankPlaces(s, cleanPlaces(food), "", limit, lang, func(p store.Place) (float64, string) {
			score, why := decay(*p.DistanceM, radius/4), "closest"
			switch {
			case len(p.Hours) == 0:
				score *= 0.8 // ish vaqti noma'lum
			case domain.IsOpenAt(p.Hours, wd, minute):
				score *= 1.2
				why = "open"
			default:
				score *= 0.4 // hozir yopiq
			}
			if p.Trust != "public" || p.Novelty != domain.NoveltyIconic {
				score *= 1.3 // jamoa yoki tadqiqot tanlagan
			}
			if budget > 0 && p.PriceLevel > budget {
				score *= 0.7
			}
			return score, why
		})
	}

	// ---- Yana nima ko'rsa bo'ladi: yangi / kam tanilganlar birinchi ----
	if want["sights"] {
		sights, err := s.store.ListPlaces(ctx, store.PlaceFilter{Categories: exploreSights,
			Near: &loc, RadiusM: radius, Limit: 100}, i18n.Chain(lang))
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		resp.Sights = rankPlaces(s, cleanPlaces(sights), "", limit, lang, func(p store.Place) (float64, string) {
			score, why := decay(*p.DistanceM, radius/3), "near"
			if p.Novelty.IsNovel() && !p.IsPartner {
				score *= 1.5
				why = "novel"
			}
			if p.Trust == "public" && p.Novelty == domain.NoveltyHidden && len(p.Images) == 0 {
				score *= 0.6 // OSM dagi oddiy yodgorlik — tanlanganlardan keyin
			}
			return score, why
		})
	}

	// ---- Vaqt o'tkazish: park, ko'ngilochar, teatr, manzaragoh, bozor... hozir ochiqlari ustun ----
	if want["fun"] {
		fun, err := s.store.ListPlaces(ctx, store.PlaceFilter{Categories: exploreFun,
			Near: &loc, RadiusM: radius, Limit: 100}, i18n.Chain(lang))
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		resp.Fun = rankPlaces(s, cleanPlaces(fun), "", limit, lang, func(p store.Place) (float64, string) {
			score, why := decay(*p.DistanceM, radius/3), "near"
			switch {
			case len(p.Hours) == 0:
			case domain.IsOpenAt(p.Hours, wd, minute):
				score *= 1.3
				why = "open"
			default:
				score *= 0.4
			}
			if p.Novelty.IsNovel() && !p.IsPartner {
				score *= 1.3
				if why == "near" {
					why = "novel"
				}
			}
			if len(p.Images) == 0 {
				score *= 0.8
			}
			return score, why
		})
	}

	// ---- Kerakli xizmatlar: radius ichida har tur bo'yicha eng yaqini ----
	if want["services"] {
		svc, err := s.store.Services(ctx, store.ServiceFilter{Near: &loc, RadiusM: radius,
			Kinds: []string{"atm", "pharmacy", "exchange", "hospital", "police"}, Limit: 200})
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		// Services masofa bo'yicha tartiblangan — har turdan birinchisi eng yaqini.
		for _, sv := range svc {
			if sv.DistanceM == nil {
				continue
			}
			if _, seen := resp.Services[sv.Kind]; seen {
				continue
			}
			resp.Services[sv.Kind] = nearbyService{s.serviceDTO(sv, lang, tzLoc),
				nearbyItem{WalkMin: walkMin(*sv.DistanceM), Reason: nearbyWhy("closest", lang)}}
		}
	}

	w.Header().Set("Cache-Control", "public, max-age=60")
	writeJSON(w, http.StatusOK, resp)
}
