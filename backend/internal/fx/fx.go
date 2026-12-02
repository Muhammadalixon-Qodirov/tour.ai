// Package fx — valyuta kursi: O'zbekiston Respublikasi Markaziy bankining rasmiy kursi (cbu.uz, bepul, kalitsiz).
// Bir soat keshlanadi. AI yordamchi "100 dollar necha so'm?" savoliga taxmin emas, shu kursni beradi.
package fx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const cbuURL = "https://cbu.uz/uz/arkhiv-kursov-valyut/json/"

// Rate — 1 birlik (Nominal hisobga olingan) valyuta necha so'm.
type Rate struct {
	Code string  // USD, EUR, RUB ...
	Name string  // o'zbekcha nomi
	UZS  float64 // 1 birlik uchun so'm
	Date string  // kurs sanasi (Markaziy bank e'lon qilgani), "02.12.2026"
}

type CBU struct {
	URL string
	hc  *http.Client

	mu      sync.Mutex
	rates   map[string]Rate
	fetched time.Time
}

func NewCBU() *CBU { return &CBU{URL: cbuURL, hc: &http.Client{Timeout: 10 * time.Second}} }

// Rates — barcha kurslar (1 soatlik kesh). Xato bo'lsa va eski kesh bo'lsa — eskisi qaytadi.
func (c *CBU) Rates(ctx context.Context) (map[string]Rate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rates != nil && time.Since(c.fetched) < time.Hour {
		return c.rates, nil
	}
	r, err := c.fetch(ctx)
	if err != nil {
		if c.rates != nil {
			return c.rates, nil
		}
		return nil, err
	}
	c.rates, c.fetched = r, time.Now()
	return r, nil
}

func (c *CBU) fetch(ctx context.Context) (map[string]Rate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cbu: %d", res.StatusCode)
	}
	var raw []struct {
		Ccy     string `json:"Ccy"`
		Name    string `json:"CcyNm_UZ"`
		Rate    string `json:"Rate"`
		Nominal string `json:"Nominal"`
		Date    string `json:"Date"`
	}
	if err := json.NewDecoder(res.Body).Decode(&raw); err != nil {
		return nil, err
	}
	out := map[string]Rate{}
	for _, x := range raw {
		v, err := strconv.ParseFloat(strings.TrimSpace(x.Rate), 64)
		if err != nil || v <= 0 {
			continue
		}
		nom, _ := strconv.ParseFloat(strings.TrimSpace(x.Nominal), 64)
		if nom <= 0 {
			nom = 1
		}
		code := strings.ToUpper(strings.TrimSpace(x.Ccy))
		out[code] = Rate{Code: code, Name: x.Name, UZS: v / nom, Date: x.Date}
	}
	if len(out) == 0 {
		return nil, errors.New("cbu: bo'sh javob")
	}
	return out, nil
}
