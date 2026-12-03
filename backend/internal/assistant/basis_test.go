package assistant

import (
	"strings"
	"testing"
	"time"
)

func TestBasis(t *testing.T) {
	tl := NewTools(nil, "uz", func() time.Time { return time.Date(2026, 12, 3, 14, 10, 0, 0, tashkent) })
	tl.calls = []string{"get_weather", "search_places", "estimate_budget"}
	tl.wx = &wxNote{MaxC: 11.6, PrecipMM: 4, Prob: 80}
	max1 := 1
	tl.noteSearch(SearchPlacesInput{Categories: []string{"museum", "theatre"}, OpenNow: true, MaxPriceLevel: &max1})
	tl.order = []string{"a", "b", "c", "d"}
	got := tl.Basis("uz", "Toshkent")
	var all []string
	for _, b := range got {
		all = append(all, b.Kind+"="+b.Text)
	}
	s := strings.Join(all, " | ")
	for _, want := range []string{"city=Toshkent", "time=14:10 · kunduzi", "weather=Yomg'ir 80% · +12°C", "filter=Hozir ochiq", "filter=Arzon",
		"filter=muzeylar, teatrlar", "calc=Xarajat hisoblandi", "count=4 ta joy ko'rib chiqildi"} {
		if !strings.Contains(s, want) {
			t.Fatalf("%q yo'q: %s", want, s)
		}
	}
	if b := NewTools(nil, "ru", nil).Basis("ru", ""); len(b) != 1 || b[0].Kind != "time" {
		t.Fatalf("bo'sh asos: %+v", b)
	}
}
