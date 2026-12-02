package api

import (
	"testing"

	"yoldosh/internal/domain"
)

func TestDedupNearbyNames(t *testing.T) {
	at := domain.LatLng{Lat: 39.655, Lng: 66.9759}
	near := domain.LatLng{Lat: 39.6551, Lng: 66.9760} // ~15 m
	far := domain.LatLng{Lat: 39.67, Lng: 66.99}      // ~2 km
	cases := []struct {
		a, b string
		bLoc domain.LatLng
		dup  bool
	}{
		{"Zarqand Restaurant", "Zarqand", near, true},
		{"B&B Bahodir", "B&B Bahodir hotel", near, true},
		{"Сам Мухаррам Она", "Sam Muxarram Ona", near, true},
		{"Zarqand", "Zarqand", far, false},       // uzoqda — boshqa filial
		{"Emirxan", "Sambusakhana", near, false}, // boshqa joy
	}
	for _, c := range cases {
		var d dedup
		d.seen(c.a, at)
		if got := d.seen(c.b, c.bLoc); got != c.dup {
			t.Errorf("%q vs %q: dup=%v, kutilgan %v (kalitlar %q / %q)", c.a, c.b, got, c.dup, nameKey(c.a), nameKey(c.b))
		}
	}
}
