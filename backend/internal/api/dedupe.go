package api

import (
	"strings"
	"unicode"

	"yoldosh/internal/domain"
)

// Yaqin-atrof ro'yxatlarida bir joy OSM da ikki marta yozilgan bo'lishi mumkin: "Zarqand Restaurant"
// va "Zarqand", "B&B Bahodir" va "B&B Bahodir hotel", "Сам Мухаррам Она" va "Sam Muxarram Ona".
// nameKey nomni solishtiriladigan ko'rinishga keltiradi; dedup yaqin masofadagi bir xil nomni
// bitta deb hisoblaydi (ro'yxat avval ball bo'yicha saralanadi, shuning uchun yaxshirog'i qoladi).

var cyrToLat = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo", 'ж': "j", 'з': "z", 'и': "i",
	'й': "y", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t",
	'у': "u", 'ф': "f", 'х': "x", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "sh", 'ъ': "", 'ы': "i", 'ь': "",
	'э': "e", 'ю': "yu", 'я': "ya", 'ў': "o", 'қ': "q", 'ғ': "g", 'ҳ': "h",
}

// Nomdagi joy turini bildiruvchi umumiy so'zlar — ular solishtirishga xalaqit beradi.
var genericWords = map[string]bool{
	"restaurant": true, "restoran": true, "cafe": true, "café": true, "kafe": true, "kafesi": true,
	"hotel": true, "otel": true, "mehmonxona": true, "gostinitsa": true, "hostel": true, "xostel": true,
	"guesthouse": true, "guest": true, "house": true, "mehmon": true, "uyi": true, "bb": true,
	"the": true, "and": true, "va": true, "i": true,
}

func nameKey(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if lat, ok := cyrToLat[r]; ok {
			b.WriteString(lat)
			continue
		}
		switch {
		case r == '&':
			// "B&B" → "bb"
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	var parts []string
	for _, w := range strings.Fields(b.String()) {
		if !genericWords[w] {
			parts = append(parts, w)
		}
	}
	return strings.Join(parts, "")
}

// dedup — tanlanganlar ro'yxati; seen yangi nomzod avvalgisining takrori bo'lsa true qaytaradi.
type dedup struct {
	keys []string
	locs []domain.LatLng
}

func (d *dedup) seen(name string, loc domain.LatLng) bool {
	k := nameKey(name)
	if len([]rune(k)) < 3 {
		return false // nomi juda qisqa/umumiy — solishtirib bo'lmaydi
	}
	for i, pk := range d.keys {
		dist := domain.DistanceM(d.locs[i], loc)
		if pk == k && dist <= 250 {
			return true
		}
		if dist <= 120 && len([]rune(pk)) >= 5 && len([]rune(k)) >= 5 && (strings.HasPrefix(pk, k) || strings.HasPrefix(k, pk)) {
			return true
		}
	}
	d.keys = append(d.keys, k)
	d.locs = append(d.locs, loc)
	return false
}

// stayName — turar joy nomi (bir nechta tildagi variantdan birinchisi).
func stayName(n map[string]string) string {
	for _, l := range []string{"en", "uz", "ru"} {
		if v := n[l]; v != "" {
			return v
		}
	}
	for _, v := range n {
		if v != "" {
			return v
		}
	}
	return ""
}
