package smart

import (
	"slices"
	"testing"
)

func TestRules(t *testing.T) {
	in := Rules("Ertaga oilam bilan bir kun aylanmoqchiman, bolalar bor, tarixiy joylar va park, tushlikka osh", nil)
	if in.Days != 1 || !in.Kids || in.Company != "family" {
		t.Fatalf("asosiy: %+v", in)
	}
	if !slices.Contains(in.Interests, "history") || !slices.Contains(in.Interests, "nature") {
		t.Fatalf("qiziqish: %v", in.Interests)
	}
	if !in.Food.Want || in.Food.Meal != "lunch" || !slices.Contains(in.Food.Dishes, "osh") {
		t.Fatalf("ovqat: %+v", in.Food)
	}
	// o'zgartirish: oldingisidan boshlab
	in2 := Rules("muzeyni olib tashla, kechqurun ham biror joy", &Intent{Days: 1, Interests: []string{"history", "museums"}})
	if slices.Contains(in2.Interests, "museums") || !slices.Contains(in2.Exclude, "museums") || !in2.Evening || !slices.Contains(in2.Interests, "history") {
		t.Fatalf("o'zgartirish: %+v", in2)
	}
	if r := Rules("yarim kun bepul joylar, bozor", nil); r.Days != 0.5 || r.Budget != "free" || !slices.Contains(r.Interests, "bazaar") {
		t.Fatalf("yarim kun: %+v", r)
	}
	if r := Rules("Хочу 2 дня, музеи и театр, с друзьями", nil); r.Days != 2 || r.Company != "friends" || !slices.Contains(r.Interests, "museums") || !slices.Contains(r.Interests, "art") {
		t.Fatalf("rus: %+v", r)
	}
}

func TestParseAINormalizes(t *testing.T) {
	in, ok := ParseAI(`{"days": 7, "company": "aliens", "kids": true, "interests": ["history","pizza","museums"],
		"food": {"want": false, "meal": "brunch", "dishes": ["osh"]}, "budget": "luxury", "evening": false, "exclude": ["museums"], "must": []}`)
	if !ok || in.Days != 3 || in.Company != "family" || in.Budget != "any" || !in.Food.Want || in.Food.Meal != "any" {
		t.Fatalf("normalize: %+v", in)
	}
	if len(in.Interests) != 1 || in.Interests[0] != "history" {
		t.Fatalf("interests: %v", in.Interests)
	}
	if _, ok := ParseAI("bu json emas"); ok {
		t.Fatal("buzuq javob qabul qilindi")
	}
}
