package assistant

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// Asos ("nimaga tayanib tanladim") — javob ustidagi kichik kartochka uchun: vaqt, ob-havo, qidiruv shartlari,
// ko'rib chiqilgan joylar soni. Model emas, asboblar chaqiruvidan yig'iladi — shuning uchun haqiqiy.

// BasisItem — bitta asos: Kind = time | city | weather | filter | count | calc.
type BasisItem struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type wxNote struct {
	MaxC, PrecipMM, Prob float64
}

// noteSearch — search_places shartlarini eslab qoladi.
func (t *Tools) noteSearch(in SearchPlacesInput) {
	for _, c := range in.Categories {
		t.noteFilter("cat:" + c)
	}
	if in.OpenNow {
		t.noteFilter("open")
	}
	if in.Family {
		t.noteFilter("family")
	}
	if in.Wheelchair {
		t.noteFilter("wheelchair")
	}
	if in.MaxPriceLevel != nil && *in.MaxPriceLevel <= 1 {
		t.noteFilter("cheap")
	}
	if in.Near != nil || in.NearPlace != "" {
		t.noteFilter("near")
	}
	if in.Novelty == "hidden" || in.Novelty == "novel" || in.Novelty == "new" {
		t.noteFilter("hidden")
	}
}

func (t *Tools) noteFilter(k string) {
	if !slices.Contains(t.filters, k) {
		t.filters = append(t.filters, k)
	}
}

var basisWords = map[string]map[string]string{
	"morning":    {"uz": "ertalab", "ru": "утро", "en": "morning"},
	"day":        {"uz": "kunduzi", "ru": "день", "en": "afternoon"},
	"evening":    {"uz": "kechqurun", "ru": "вечер", "en": "evening"},
	"night":      {"uz": "kechasi", "ru": "ночь", "en": "night"},
	"rain":       {"uz": "Yomg'ir", "ru": "Дождь", "en": "Rain"},
	"hot":        {"uz": "Jazirama", "ru": "Жара", "en": "Hot"},
	"cold":       {"uz": "Sovuq", "ru": "Холодно", "en": "Cold"},
	"nice":       {"uz": "Ochiq havo", "ru": "Ясно", "en": "Clear"},
	"open":       {"uz": "Hozir ochiq", "ru": "Открыто сейчас", "en": "Open now"},
	"family":     {"uz": "Bolalar bilan", "ru": "С детьми", "en": "With kids"},
	"wheelchair": {"uz": "Nogironlar aravasi", "ru": "Доступно на коляске", "en": "Wheelchair access"},
	"cheap":      {"uz": "Arzon", "ru": "Недорого", "en": "Budget"},
	"near":       {"uz": "Yaqin atrofda", "ru": "Рядом", "en": "Nearby"},
	"hidden":     {"uz": "Kam tanilgan", "ru": "Малоизвестные", "en": "Hidden gems"},
	"count":      {"uz": "%d ta joy ko'rib chiqildi", "ru": "Просмотрено мест: %d", "en": "%d places checked"},
	"budget":     {"uz": "Xarajat hisoblandi", "ru": "Посчитаны расходы", "en": "Costs estimated"},
	"route":      {"uz": "Yo'l masofasi hisoblandi", "ru": "Посчитан маршрут", "en": "Route measured"},
	"fx":         {"uz": "MB kursi", "ru": "Курс ЦБ", "en": "Central bank rate"},
	"market":     {"uz": "Bozor narxlari", "ru": "Рыночные цены", "en": "Market prices"},
	"events":     {"uz": "Tadbirlar afishasi", "ru": "Афиша событий", "en": "Event listings"},
}

var basisCats = map[string]map[string]string{
	"museum":        {"uz": "muzeylar", "ru": "музеи", "en": "museums"},
	"monument":      {"uz": "obidalar", "ru": "памятники", "en": "monuments"},
	"mosque":        {"uz": "masjidlar", "ru": "мечети", "en": "mosques"},
	"gallery":       {"uz": "galereyalar", "ru": "галереи", "en": "galleries"},
	"workshop":      {"uz": "ustaxonalar", "ru": "мастерские", "en": "workshops"},
	"park":          {"uz": "bog'lar", "ru": "парки", "en": "parks"},
	"viewpoint":     {"uz": "manzaralar", "ru": "смотровые", "en": "viewpoints"},
	"bazaar":        {"uz": "bozorlar", "ru": "базары", "en": "bazaars"},
	"theatre":       {"uz": "teatrlar", "ru": "театры", "en": "theatres"},
	"entertainment": {"uz": "ko'ngilochar", "ru": "развлечения", "en": "fun"},
	"restaurant":    {"uz": "restoranlar", "ru": "рестораны", "en": "restaurants"},
	"cafe":          {"uz": "kafelar", "ru": "кафе", "en": "cafes"},
	"ecovillage":    {"uz": "qishloq turizmi", "ru": "эко-сёла", "en": "eco villages"},
}

func bw(k, lang string) string {
	if v := basisWords[k][lang]; v != "" {
		return v
	}
	return basisWords[k]["en"]
}

// Basis — javob asoslari (tartib: vaqt, ob-havo, shartlar, hisoblar, son). cityName — bo'sh bo'lishi mumkin.
func (t *Tools) Basis(lang, cityName string) []BasisItem {
	var out []BasisItem
	now := t.Now().In(tashkent)
	part := "night"
	switch h := now.Hour(); {
	case h >= 5 && h < 12:
		part = "morning"
	case h >= 12 && h < 17:
		part = "day"
	case h >= 17 && h < 23:
		part = "evening"
	}
	tm := now.Format("15:04") + " · " + bw(part, lang)
	if cityName != "" {
		out = append(out, BasisItem{"city", cityName})
	}
	out = append(out, BasisItem{"time", tm})
	if w := t.wx; w != nil {
		k := "nice"
		switch {
		case w.PrecipMM >= 2 || w.Prob >= 60:
			k = "rain"
		case w.MaxC >= 33:
			k = "hot"
		case w.MaxC <= 3:
			k = "cold"
		}
		txt := fmt.Sprintf("%s · %+d°C", bw(k, lang), int(math.Round(w.MaxC)))
		if k == "rain" && w.Prob > 0 {
			txt = fmt.Sprintf("%s %d%% · %+d°C", bw(k, lang), int(math.Round(w.Prob)), int(math.Round(w.MaxC)))
		}
		out = append(out, BasisItem{"weather", txt})
	}
	var cats []string
	for _, f := range t.filters {
		if len(f) > 4 && f[:4] == "cat:" {
			if n := basisCats[f[4:]][lang]; n != "" && len(cats) < 3 {
				cats = append(cats, n)
			}
			continue
		}
		out = append(out, BasisItem{"filter", bw(f, lang)})
	}
	if len(cats) > 0 {
		out = append(out, BasisItem{"filter", strings.Join(cats, ", ")})
	}
	for _, c := range []string{"estimate_budget:budget", "route_legs:route", "get_route:route", "get_exchange_rate:fx", "market_price:market", "search_prices:market", "search_events:events"} {
		tool, key, _ := strings.Cut(c, ":")
		if slices.Contains(t.calls, tool) && !slices.ContainsFunc(out, func(b BasisItem) bool { return b.Text == bw(key, lang) }) {
			out = append(out, BasisItem{"calc", bw(key, lang)})
		}
	}
	if n := len(t.order) - len(t.preload); n >= 3 {
		out = append(out, BasisItem{"count", fmt.Sprintf(bw("count", lang), n)})
	}
	return out
}
