// Package smart — "Aqlli yig'ish": foydalanuvchi o'z so'zi (ovoz yoki matn) bilan nima xohlashini aytadi,
// bu paket uni tartibli so'rovga (Intent) aylantiradi. Asosan AI (JSON), AI ishlamasa — kalit so'zlar (Rules).
// Oldingi so'rov (Prev) berilsa — "muzeyni olib tashla", "kechqurunga ham joy qo'sh" kabi o'zgartirishlar
// shu so'rovga qo'llanadi.
package smart

import (
	"encoding/json"
	"slices"
	"strings"
)

// Qiziqishlar (ilovadagi bilan bir xil kalitlar).
var Interests = []string{"history", "museums", "spiritual", "nature", "bazaar", "art", "fun", "views"}

type Food struct {
	Want   bool     `json:"want"`
	Meal   string   `json:"meal,omitempty"`   // lunch | dinner | any
	Dishes []string `json:"dishes,omitempty"` // "osh", "somsa", "lag'mon" ...
}

type Intent struct {
	Days      float64  `json:"days"`              // 0.5 | 1 | 2 | 3
	Company   string   `json:"company,omitempty"` // solo | couple | family | friends
	Kids      bool     `json:"kids"`
	Interests []string `json:"interests"`
	Food      Food     `json:"food"`
	Budget    string   `json:"budget,omitempty"` // free | cheap | any
	Evening   bool     `json:"evening"`          // kechqurun ham biror joy
	Exclude   []string `json:"exclude"`          // olib tashlanadigan qiziqishlar (Interests kalitlari)
	Must      []string `json:"must"`             // albatta kiritilsin degan joy nomlari
}

// Normalize — noto'g'ri qiymatlarni tozalaydi (AI ham xato qilishi mumkin).
func (in Intent) Normalize() Intent {
	switch {
	case in.Days <= 0:
		in.Days = 1
	case in.Days < 1:
		in.Days = 0.5
	case in.Days > 3:
		in.Days = 3
	default:
		in.Days = float64(int(in.Days + 0.5))
	}
	if !slices.Contains([]string{"solo", "couple", "family", "friends"}, in.Company) {
		in.Company = ""
	}
	if in.Kids {
		in.Company = "family"
	}
	if !slices.Contains([]string{"free", "cheap", "any"}, in.Budget) {
		in.Budget = "any"
	}
	in.Interests = onlyKnown(in.Interests)
	in.Exclude = onlyKnown(in.Exclude)
	in.Interests = slices.DeleteFunc(in.Interests, func(s string) bool { return slices.Contains(in.Exclude, s) })
	if !slices.Contains([]string{"lunch", "dinner", "any"}, in.Food.Meal) {
		in.Food.Meal = "any"
	}
	if len(in.Food.Dishes) > 0 {
		in.Food.Want = true
	}
	if len(in.Must) > 5 {
		in.Must = in.Must[:5]
	}
	if in.Interests == nil {
		in.Interests = []string{}
	}
	if in.Exclude == nil {
		in.Exclude = []string{}
	}
	if in.Must == nil {
		in.Must = []string{}
	}
	return in
}

func onlyKnown(xs []string) []string {
	out := []string{}
	for _, x := range xs {
		x = strings.ToLower(strings.TrimSpace(x))
		if slices.Contains(Interests, x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// SystemPrompt — AI uchun: faqat JSON qaytarsin.
const SystemPrompt = `You turn a traveller's request (Uzbek, Russian or English; often speech-to-text with typos) into JSON for a
trip planner in one Uzbek city. Return ONLY a JSON object with exactly these keys:
{"days": number (0.5 = half a day, 1, 2 or 3), "company": "solo"|"couple"|"family"|"friends"|"",
 "kids": boolean, "interests": [subset of "history","museums","spiritual","nature","bazaar","art","fun","views"],
 "food": {"want": boolean, "meal": "lunch"|"dinner"|"any", "dishes": [dish words as the user said them, e.g. "osh"]},
 "budget": "free"|"cheap"|"any", "evening": boolean, "exclude": [interests to remove], "must": [place names the user insists on]}
Meanings: history = monuments, madrasas, old town, architecture; museums; spiritual = mosques, shrines, ziyorat;
nature = parks, gardens, mountains; bazaar = bazaars, crafts, souvenirs, shopping; art = galleries, theatre;
fun = entertainment, attractions, kids' fun; views = viewpoints, panoramas, photo spots.
"bolalar", "farzand", "дети", "kids" => kids=true, company="family". "ertaga"/"bugun" do not change days.
"yarim kun" = 0.5. Unknown => days 1, company "", budget "any".
If PREVIOUS is given, the message is a change to it: start from PREVIOUS and apply only what the message changes
("muzeyni olib tashla" => add "museums" to exclude and remove it from interests; "kechqurun ham" => evening=true;
"2 kun qil" => days 2). Never invent interests the user did not imply.`

// UserMessage — AI ga yuboriladigan matn (oldingi so'rov bilan).
func UserMessage(text string, prev *Intent) string {
	if prev == nil {
		return "MESSAGE: " + text
	}
	b, _ := json.Marshal(prev)
	return "PREVIOUS: " + string(b) + "\nMESSAGE: " + text
}

// ParseAI — AI javobidan Intent (xato bo'lsa ok=false).
func ParseAI(raw string) (Intent, bool) {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexByte(raw, '{'); i > 0 {
		raw = raw[i:]
	}
	var in Intent
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return Intent{}, false
	}
	return in.Normalize(), true
}

// ---------- AI ishlamasa: kalit so'zlar ----------

var words = map[string][]string{
	"history":   {"tarix", "tarixiy", "madras", "maqbara", "qadimiy", "eski shahar", "obida", "me'mor", "memor", "истори", "медресе", "мавзоле", "старый город", "history", "historic", "old town", "architecture"},
	"museums":   {"muzey", "музе", "museum"},
	"spiritual": {"masjid", "ziyorat", "ziyoratgoh", "qadamjo", "мечет", "святын", "зиярат", "mosque", "shrine", "pilgrim"},
	"nature":    {"park", "bog'", "bog ", "tabiat", "tog'", "toza havo", "парк", "сад", "природ", "гор", "nature", "garden", "mountain"},
	"bazaar":    {"bozor", "hunarmand", "suvenir", "xarid", "do'kon", "базар", "рынок", "ремесл", "сувенир", "шопинг", "bazaar", "market", "craft", "souvenir", "shopping"},
	"art":       {"san'at", "galereya", "teatr", "konsert", "искусств", "галере", "театр", "art", "gallery", "theatre", "theater"},
	"fun":       {"ko'ngilochar", "attraksion", "o'yin", "dam olish", "kino", "развлеч", "аттракцион", "кино", "fun", "attraction", "entertainment", "cinema"},
	"views":     {"manzara", "panorama", "suratga", "foto", "teleminora", "вид", "панорам", "фото", "view", "panorama", "photo", "viewpoint"},
}

var dishWords = []string{"osh", "palov", "plov", "somsa", "lag'mon", "lagmon", "manti", "shashlik", "norin", "чучвар", "плов", "самса", "лагман", "манты", "шашлык"}

// Rules — AI'siz tushunish (yoki AI xato qilsa zaxira). prev berilsa — undan boshlab o'zgartiradi.
func Rules(text string, prev *Intent) Intent {
	t := " " + strings.ToLower(strings.NewReplacer("ʻ", "'", "’", "'", "‘", "'", ",", " ", ".", " ", "!", " ", "?", " ").Replace(text)) + " "
	var in Intent
	if prev != nil {
		in = *prev
	} else {
		in = Intent{Days: 1}
	}
	has := func(ws ...string) bool {
		for _, w := range ws {
			if strings.Contains(t, w) {
				return true
			}
		}
		return false
	}
	remove := has("olib tashla", "kerak emas", "bo'lmasin", "keraksiz", "убери", "не надо", "без ", "remove", "no ", "without")
	for k, ws := range words {
		if !has(ws...) {
			continue
		}
		if remove {
			in.Exclude = append(in.Exclude, k)
		} else if !slices.Contains(in.Interests, k) {
			in.Interests = append(in.Interests, k)
			in.Exclude = slices.DeleteFunc(in.Exclude, func(s string) bool { return s == k })
		}
	}
	switch {
	case has("yarim kun", "полдня", "half a day", "half day"):
		in.Days = 0.5
	case has("3 kun", "uch kun", "3 дня", "три дня", "3 days", "three days"):
		in.Days = 3
	case has("2 kun", "ikki kun", "2 дня", "два дня", "2 days", "two days"):
		in.Days = 2
	case has("1 kun", "bir kun", "1 день", "один день", "one day", "1 day"):
		in.Days = 1
	}
	if has("bola", "farzand", "дет", "ребен", "kid", "child") {
		in.Kids, in.Company = true, "family"
	} else if has("oila", "семь", "family") {
		in.Company = "family"
	} else if has("do'st", "дружь", "друз", "friend") {
		in.Company = "friends"
	} else if has("ayolim", "erim", "juftlik", "sevgili", "жен", "муж", "вдвоём", "couple", "wife", "husband") {
		in.Company = "couple"
	} else if has("yolg'iz", "один", "одна", "alone", "solo") {
		in.Company = "solo"
	}
	if has("bepul", "pulsiz", "бесплат", "free") {
		in.Budget = "free"
	} else if has("arzon", "tejam", "дешев", "недорог", "cheap", "budget") {
		in.Budget = "cheap"
	}
	if has("kechqurun", "kechki", "tunda", "вечер", "ночь", "evening", "night") {
		in.Evening = true
	}
	for _, d := range dishWords {
		if strings.Contains(t, d) && !slices.Contains(in.Food.Dishes, d) {
			in.Food.Dishes = append(in.Food.Dishes, d)
		}
	}
	if has("ovqat", "tushlik", "kechki ovqat", "obed", "обед", "ужин", "поесть", "lunch", "dinner", "eat") || len(in.Food.Dishes) > 0 {
		in.Food.Want = true
		switch {
		case has("tushlik", "обед", "lunch"):
			in.Food.Meal = "lunch"
		case has("kechki ovqat", "ужин", "dinner"):
			in.Food.Meal = "dinner"
		}
	}
	return in.Normalize()
}
