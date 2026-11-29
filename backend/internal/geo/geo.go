// Package geo — shahar/qishloq nomini koordinataga aylantiradi (OpenStreetMap Nominatim, bepul, ochiq).
// Katalogda alohida shahar sifatida yo'q kichik joylar (Chust, Rishton, G'ova...) uchun: nomni geokodlab,
// atrofdagi joylarni masofa bo'yicha qidirish mumkin. Shaxsiy ma'lumot yuborilmaydi.
package geo

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"yoldosh/internal/domain"
)

type Nominatim struct {
	HC        *http.Client
	UserAgent string
	Delay     time.Duration
	mu        sync.Mutex
	last      time.Time
	cache     map[string]*domain.LatLng // nil — topilmadi (manfiy kesh)
}

func New() *Nominatim {
	return &Nominatim{
		HC:        &http.Client{Timeout: 6 * time.Second},
		UserAgent: "SafarBot/1.0 (+https://safar-api.e-investment.uz)",
		Delay:     1100 * time.Millisecond,
		cache:     map[string]*domain.LatLng{},
	}
}

// O'zbekiston bbox — natija mamlakat ichida ekanini tekshirish.
const (
	uzMinLat, uzMaxLat = 37.0, 45.7
	uzMinLng, uzMaxLng = 55.9, 73.3
)

// Town — joy nomini koordinataga aylantiradi (O'zbekiston ichida). Topilmasa (zero, false).
func (n *Nominatim) Town(ctx context.Context, name string) (domain.LatLng, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.LatLng{}, false
	}
	key := strings.ToLower(name)
	n.mu.Lock()
	if v, ok := n.cache[key]; ok {
		n.mu.Unlock()
		if v == nil {
			return domain.LatLng{}, false
		}
		return *v, true
	}
	// so'rovlar orasida ≥ Delay (Nominatim qoidasi)
	if d := time.Since(n.last); d < n.Delay {
		t := time.NewTimer(n.Delay - d)
		n.mu.Unlock()
		select {
		case <-ctx.Done():
			t.Stop()
			return domain.LatLng{}, false
		case <-t.C:
		}
		n.mu.Lock()
	}
	n.last = time.Now()
	n.mu.Unlock()

	loc, ok := n.fetch(ctx, name)
	n.mu.Lock()
	if ok {
		l := loc
		n.cache[key] = &l
	} else {
		n.cache[key] = nil
	}
	n.mu.Unlock()
	return loc, ok
}

func (n *Nominatim) fetch(ctx context.Context, name string) (domain.LatLng, bool) {
	q := url.Values{}
	q.Set("q", name+", O‘zbekiston")
	q.Set("format", "jsonv2")
	q.Set("limit", "1")
	q.Set("countrycodes", "uz")
	q.Set("accept-language", "uz,ru,en")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://nominatim.openstreetmap.org/search?"+q.Encode(), nil)
	if err != nil {
		return domain.LatLng{}, false
	}
	req.Header.Set("User-Agent", n.UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := n.HC.Do(req)
	if err != nil {
		return domain.LatLng{}, false
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return domain.LatLng{}, false
	}
	var hits []struct {
		Lat string `json:"lat"`
		Lon string `json:"lon"`
	}
	if err := json.Unmarshal(data, &hits); err != nil || len(hits) == 0 {
		return domain.LatLng{}, false
	}
	lat, e1 := strconv.ParseFloat(hits[0].Lat, 64)
	lng, e2 := strconv.ParseFloat(hits[0].Lon, 64)
	if e1 != nil || e2 != nil {
		return domain.LatLng{}, false
	}
	loc := domain.LatLng{Lat: lat, Lng: lng}
	if lat < uzMinLat || lat > uzMaxLat || lng < uzMinLng || lng > uzMaxLng {
		return domain.LatLng{}, false
	}
	return loc, true
}
