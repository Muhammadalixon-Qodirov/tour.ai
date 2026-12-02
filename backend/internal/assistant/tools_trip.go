package assistant

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"

	"yoldosh/internal/domain"
	"yoldosh/internal/i18n"
	"yoldosh/internal/store"
)

// Sayohat yordamchi asboblari (AI yordamchi uchun; "Aqlli yig'ish" emas):
//   route_legs      — bir nechta joy ketma-ket: har oraliqda masofa, piyoda/taksi vaqti va taksi narxi, jami
//   estimate_budget — safar xarajati: kirish narxlari + ovqat + shahar transporti + turar joy (kishi boshiga va jami)

// leg — ikki nuqta orasi (GetRoute bilan bir xil model: ko'cha ≈ to'g'ri chiziq × 1.35, shahar taksi tarifi).
type leg struct {
	From        string  `json:"from"`
	To          string  `json:"to"`
	DistanceKm  float64 `json:"distance_km"`
	WalkMin     *int    `json:"walk_minutes,omitempty"` // 25 daqiqagacha bo'lsa (uzog'i — taksi)
	TaxiMin     int     `json:"taxi_minutes"`
	TaxiFareMin int64   `json:"taxi_fare_min_uzs"`
	TaxiMax     int64   `json:"taxi_fare_max_uzs"`
}

func (t *Tools) tariff(ctx context.Context, city string) (base, perKm int64) {
	base, perKm = 4600, 2400
	if c, err := t.Store.City(ctx, NormCity(city), []string{"en"}); err == nil {
		if c.TaxiBase > 0 {
			base = c.TaxiBase
		}
		if c.TaxiPerKm > 0 {
			perKm = c.TaxiPerKm
		}
	}
	return
}

func mkLeg(a, b point, base, perKm int64) leg {
	km := domain.DistanceM(a.loc, b.loc) * 1.35 / 1000
	fare := float64(base) + float64(perKm)*km
	round := func(v float64) int64 { return int64(math.Ceil(v/1000)) * 1000 }
	l := leg{From: a.name, To: b.name, DistanceKm: math.Round(km*10) / 10, TaxiMin: int(math.Ceil(km/22*60)) + 3,
		TaxiFareMin: round(fare), TaxiMax: round(fare * 1.3)}
	if w := int(math.Ceil(km * 1000 / 80)); w <= 25 {
		l.WalkMin = &w
	}
	return l
}

// ---------- route_legs ----------

type RouteLegsInput struct {
	Places []string `json:"places"` // joy nomlari yoki id lar, borish tartibida ("here" — foydalanuvchi joylashuvi)
	City   string   `json:"city,omitempty"`
}

func (t *Tools) RouteLegs(ctx context.Context, in RouteLegsInput) (any, error) {
	if len(in.Places) < 2 || len(in.Places) > 10 {
		return map[string]string{"error": "give 2..10 places in visiting order"}, nil
	}
	var pts []point
	var missing []string
	for _, s := range in.Places {
		if p, ok := t.resolvePoint(ctx, s, in.City); ok {
			pts = append(pts, p)
		} else {
			missing = append(missing, s)
		}
	}
	if len(pts) < 2 {
		return map[string]any{"error": "places_not_found", "missing": missing}, nil
	}
	city := in.City
	if city == "" {
		city = pts[0].city
	}
	base, perKm := t.tariff(ctx, city)
	legs := make([]leg, 0, len(pts)-1)
	var km float64
	var walkAll, taxiMin int
	var fareMin, fareMax int64
	for i := 1; i < len(pts); i++ {
		l := mkLeg(pts[i-1], pts[i], base, perKm)
		legs = append(legs, l)
		km += l.DistanceKm
		if l.WalkMin != nil { // qisqa oraliq — piyoda
			walkAll += *l.WalkMin
		} else {
			taxiMin += l.TaxiMin
			fareMin += l.TaxiFareMin
			fareMax += l.TaxiMax
		}
	}
	out := map[string]any{"legs": legs, "total_km": math.Round(km*10) / 10,
		"plan":     map[string]any{"walking_minutes": walkAll, "taxi_minutes": taxiMin, "taxi_fare_min_uzs": fareMin, "taxi_fare_max_uzs": fareMax},
		"estimate": true, "note": "short legs (up to 25 min) counted as walking, longer ones by taxi; rough city estimate"}
	if len(missing) > 0 {
		out["missing"] = missing
	}
	return out, nil
}

// ---------- estimate_budget ----------

type EstimateBudgetInput struct {
	City   string   `json:"city"`
	Days   int      `json:"days,omitempty"`   // 1..7
	People int      `json:"people,omitempty"` // 1..10
	Level  string   `json:"level,omitempty"`  // cheap | mid | comfort
	Nights *int     `json:"nights,omitempty"` // bo'sh — days-1
	Places []string `json:"places,omitempty"` // tashrif buyuriladigan joylar (kirish narxi va taksi uchun), tartib bilan
}

type feeJSON struct {
	Local     *domain.Money `json:"local"`
	Foreigner *domain.Money `json:"foreigner"`
}

func (t *Tools) EstimateBudget(ctx context.Context, in EstimateBudgetInput) (any, error) {
	city := NormCity(in.City)
	if city == "" && t.Trip != nil {
		city = t.Trip.CityID
	}
	if city == "" {
		return map[string]string{"error": "city required"}, nil
	}
	days := min(max(in.Days, 1), 7)
	people := min(max(in.People, 1), 10)
	level := in.Level
	if level != "cheap" && level != "comfort" {
		level = "mid"
	}
	nights := days - 1
	if in.Nights != nil && *in.Nights >= 0 && *in.Nights <= 14 {
		nights = *in.Nights
	}
	notes := []string{}

	// 1) kirish narxlari (kishi boshiga): ma'lum bo'lganlar yig'iladi, noma'lumlari sanaladi
	var entryLocal, entryForeign int64
	known, unknown := 0, 0
	var pts []point
	for _, s := range in.Places {
		p, ok := t.placeByNameOrID(ctx, s, city)
		if !ok {
			unknown++
			continue
		}
		pts = append(pts, point{name: p.Name, loc: p.Loc, city: p.CityID})
		var f feeJSON
		if len(p.EntryFee) > 0 && json.Unmarshal(p.EntryFee, &f) == nil && (f.Local != nil || f.Foreigner != nil) {
			known++
			if f.Local != nil {
				entryLocal += f.Local.Amount
			}
			switch {
			case f.Foreigner != nil:
				entryForeign += f.Foreigner.Amount
			case f.Local != nil:
				entryForeign += f.Local.Amount
			}
		} else {
			unknown++
		}
	}

	// 2) ovqat (kishi boshiga, kuniga): bazadagi ovqat narxlaridan (2 mahal + choy/suv), bo'lmasa odatiy qiymat
	mult := map[string]float64{"cheap": 0.8, "mid": 1, "comfort": 2}[level]
	var foodDay int64
	if items, err := t.Store.Prices(ctx, store.PriceFilter{City: city, Category: "food"}); err == nil && len(items) >= 3 {
		vals := make([]int64, 0, len(items))
		for _, it := range items {
			vals = append(vals, (it.BaseMin+it.BaseMax)/2)
		}
		sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
		meal := vals[len(vals)*3/4] // 75-persentil — to'liq taom (choy/non emas)
		foodDay = round1000(float64(2*meal+15000) * mult)
		notes = append(notes, "food: 2 meals a day plus drinks, from typical city prices")
	} else {
		foodDay = map[string]int64{"cheap": 60000, "mid": 120000, "comfort": 250000}[level]
		notes = append(notes, "food: typical daily amount (no price data for this city)")
	}

	// 3) shahar transporti (guruh uchun taksi; 4 kishigacha bitta mashina)
	base, perKm := t.tariff(ctx, city)
	cars := int64(math.Ceil(float64(people) / 4))
	var taxiGroup int64
	rides := 0
	if len(pts) >= 2 {
		for i := 1; i < len(pts); i++ {
			if l := mkLeg(pts[i-1], pts[i], base, perKm); l.WalkMin == nil {
				taxiGroup += (l.TaxiFareMin + l.TaxiMax) / 2
				rides++
			}
		}
		taxiGroup += int64(2*days) * round1000(float64(base)+float64(perKm)*4) // mehmonxonadan chiqish/qaytish
		rides += 2 * days
	} else {
		rides = 3 * days
		taxiGroup = int64(rides) * round1000(float64(base)+float64(perKm)*5)
		notes = append(notes, "transport: about 3 city taxi rides a day")
	}
	taxiGroup *= cars

	// 4) turar joy (xona — 2 kishiga), daraja bo'yicha median narx
	var roomNight int64
	if nights > 0 {
		stays, err := t.Store.Stays(ctx, store.StayFilter{City: city, Limit: 400})
		if err == nil {
			var prices []int64
			for _, v := range stays {
				if v.PriceMin == nil || *v.PriceMin <= 0 {
					continue
				}
				budget := v.Kind == "hostel" || v.Kind == "guesthouse" || v.Kind == "motel"
				stars := 0
				if v.Stars != nil {
					stars = *v.Stars
				}
				ok := (level == "cheap" && budget) || (level == "mid" && !budget && stars <= 3) || (level == "comfort" && (stars >= 4 || v.Kind == "boutique"))
				if ok {
					prices = append(prices, *v.PriceMin)
				}
			}
			if len(prices) > 0 {
				sort.Slice(prices, func(i, j int) bool { return prices[i] < prices[j] })
				roomNight = prices[len(prices)/2]
			}
		}
		if roomNight == 0 {
			roomNight = map[string]int64{"cheap": 200000, "mid": 450000, "comfort": 1000000}[level]
			notes = append(notes, "stay: typical price (few priced stays in the base)")
		}
	}
	rooms := int64(math.Ceil(float64(people) / 2))
	stayGroup := roomNight * rooms * int64(nights)

	pp := func(group int64) int64 { return round1000(float64(group) / float64(people)) }
	perPerson := map[string]int64{
		"entry_local_uzs": entryLocal, "entry_foreigner_uzs": entryForeign,
		"food_uzs": foodDay * int64(days), "transport_uzs": pp(taxiGroup), "stay_uzs": pp(stayGroup),
	}
	totalLocal := entryLocal + perPerson["food_uzs"] + perPerson["transport_uzs"] + perPerson["stay_uzs"]
	totalForeign := entryForeign + perPerson["food_uzs"] + perPerson["transport_uzs"] + perPerson["stay_uzs"]
	return map[string]any{
		"city": city, "days": days, "nights": nights, "people": people, "level": level,
		"per_person":                 perPerson,
		"total_per_person_local_uzs": totalLocal, "total_per_person_foreigner_uzs": totalForeign,
		"group_total_local_uzs": totalLocal * int64(people),
		"details": map[string]any{"entry_fees_known": known, "entry_fees_unknown": unknown, "food_per_day_uzs": foodDay,
			"taxi_rides": rides, "cars": cars, "room_per_night_uzs": roomNight, "rooms": rooms},
		"estimate": true, "notes": notes,
	}, nil
}

func round1000(v float64) int64 { return int64(math.Round(v/1000)) * 1000 }

// placeByNameOrID — to'liq joy (kirish narxi uchun).
func (t *Tools) placeByNameOrID(ctx context.Context, s, city string) (store.Place, bool) {
	s = strings.TrimSpace(s)
	if p, err := t.Store.Place(ctx, s, i18n.Chain(t.Lang)); err == nil && p.Status == "published" {
		t.remember(p)
		return p, true
	}
	list, err := t.Store.ListPlaces(ctx, store.PlaceFilter{City: city, Q: s, Limit: 1}, i18n.Chain(t.Lang))
	if err != nil || len(list) == 0 {
		return store.Place{}, false
	}
	p, err := t.Store.Place(ctx, list[0].ID, i18n.Chain(t.Lang))
	if err != nil {
		return store.Place{}, false
	}
	t.remember(p)
	return p, true
}

// weatherAdvice — ob-havoga qarab reja maslahati (modelga ko'rsatma; "salqin reja").
func weatherAdvice(maxC, precipMM, prob float64) map[string]any {
	switch {
	case precipMM >= 2 || prob >= 60:
		return map[string]any{"kind": "rain", "plan": "prefer indoor places (museums, galleries, theatres, covered bazaars, madrasas with craft shops); keep outdoor walks short; take an umbrella"}
	case maxC >= 33:
		return map[string]any{"kind": "hot", "plan": "outdoor sights early (before 11:00) and after 17:00; indoor places (museums, galleries, malls) at midday; parks with shade and water in the evening; drink water, hat"}
	case maxC <= 3:
		return map[string]any{"kind": "cold", "plan": "dress warm; mix outdoor sights with indoor stops; shorter walks"}
	}
	return map[string]any{"kind": "pleasant", "plan": "good for walking between nearby sights"}
}
