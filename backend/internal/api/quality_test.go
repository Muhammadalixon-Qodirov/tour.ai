package api

import (
	"testing"

	"yoldosh/internal/domain"
	"yoldosh/internal/store"
)

func TestJunkPlace(t *testing.T) {
	pub := func(name, cat string) store.Place { return store.Place{Name: name, Category: cat, Trust: "public"} }
	junk := []store.Place{
		pub("✈️", "monument"), pub("1941-1945", "monument"), pub("КЭУ", "monument"),
		pub("ГАЗ-24", "monument"), pub("ИЛ-76", "monument"), pub("Москвич-407", "monument"),
		pub("Здесь подкармливают нутрий", "monument"), pub("БЫВШИЙ НОЧНОЙ КЛУБ ИМПЕРИАЛ", "entertainment"),
		pub("UFC gym Uzbekistan", "entertainment"), pub("Status Fitness", "entertainment"),
		pub("O'zbkeiston yengil atletika federatsiyasi", "entertainment"), pub("Спортзал", "entertainment"),
	}
	for _, p := range junk {
		if !junkPlace(p) {
			t.Errorf("%q yaroqsiz deb topilishi kerak edi", p.Name)
		}
	}
	keep := []store.Place{
		pub("Mustaqillik monumenti", "monument"), pub("Joy Bowling Club", "entertainment"), pub("iMax", "entertainment"),
		pub("Zarqand 2", "restaurant"), pub("Vatan", "entertainment"), pub("Gagarin Karaoke", "entertainment"),
		{Name: "ГАЗ-24", Category: "monument", Trust: "verified"}, // tekshirilgan — tegilmaydi
	}
	for _, p := range keep {
		if junkPlace(p) {
			t.Errorf("%q qolishi kerak edi", p.Name)
		}
	}
	at := domain.LatLng{Lat: 41.3, Lng: 69.24}
	list := []store.Place{
		{Name: "Pixel", Trust: "public", Loc: at, Category: "entertainment"},
		{Name: "Pixel", Trust: "public", Loc: at, Category: "entertainment"},
		{Name: "Pixel", Trust: "public", Loc: at, Category: "entertainment"},
	}
	if got := cleanPlaces(list); len(got) != 1 {
		t.Fatalf("Pixel x3 → 1 bo'lishi kerak, %d", len(got))
	}
}
