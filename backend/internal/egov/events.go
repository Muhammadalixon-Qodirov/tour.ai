package egov

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"yoldosh/internal/domain"
)

// TheatreRepertoireDataset — "Respublika teatrlarning oylik repertuarlari" (Madaniyat sohasi).
// Ustunlar: kun (oy kuni), Teatrnomi, Vaqti (18.00), Spektakl, Muallif, Rejissior. ~170 qator, hammasi Toshkent teatrlari.
const TheatreRepertoireDataset = "6107e52f2a2e256d868e8728"

// Toshkent markazi (teatr geokodlanmasa zaxira).
var tashkentCenter = domain.LatLng{Lat: 41.3111, Lng: 69.2797}

// EventRow — events jadvaliga yoziladigan bitta tadbir (oldindan tayyorlangan, tashqi tarmoqsiz ingest uchun).
type EventRow struct {
	ID        string            `json:"id"`
	CityID    string            `json:"cityId"`
	Kind      string            `json:"kind"`
	Title     map[string]string `json:"title"`
	Venue     map[string]string `json:"venue"`
	StartsAt  time.Time         `json:"startsAt"`
	EndsAt    time.Time         `json:"endsAt"`
	Lat       float64           `json:"lat"`
	Lng       float64           `json:"lng"`
	SourceURL string            `json:"sourceUrl"`
}

type EventReport struct {
	Rows     int `json:"rows"`
	Events   int `json:"events"`
	Theatres int `json:"theatres"`
	Skipped  int `json:"skipped"`
}

// CollectTheatreEvents — teatr repertuarini oladi, teatrlarni geokodlaydi va tadbir qatorlarini tuzadi (DB kerak emas).
// Sana: joriy oy + "kun"; agar kun o'tgan bo'lsa keyingi oyga suriladi (oylik repertuar — kelgusi tomoshalar).
func CollectTheatreEvents(ctx context.Context, cl *Client, gc *Geocoder, log *slog.Logger) ([]EventRow, EventReport, error) {
	var rep EventReport
	rows, err := cl.AllRows(ctx, TheatreRepertoireDataset, 200)
	if err != nil && len(rows) == 0 {
		return nil, rep, fmt.Errorf("repertuar: %w", err)
	}
	rep.Rows = len(rows)

	loc, _ := time.LoadLocation("Asia/Tashkent")
	if loc == nil {
		loc = time.FixedZone("UZT", 5*3600)
	}
	now := time.Now().In(loc)

	geo := map[string]domain.LatLng{} // teatr nomi -> koordinata (kesh)
	var out []EventRow
	for _, r := range rows {
		theatre := strings.TrimSpace(firstNonEmpty(r.Get("Teatrnomi"), r.Get("teatrnomi")))
		show := strings.TrimSpace(r.Get("Spektakl"))
		dayStr := strings.TrimSpace(firstNonEmpty(r.Get("kun"), r.Get("Kun")))
		timeStr := strings.TrimSpace(r.Get("Vaqti"))
		// axlat/sarlavha qatorlari
		if theatre == "" || show == "" || strings.EqualFold(theatre, "Teatr nomi") || dayStr == "" {
			rep.Skipped++
			continue
		}
		day, err := strconv.Atoi(strings.Fields(dayStr)[0])
		if err != nil || day < 1 || day > 31 {
			rep.Skipped++
			continue
		}
		start := eventTime(now, day, timeStr, loc)

		ll, ok := geo[theatre]
		if !ok {
			ll = tashkentCenter
			if gc != nil {
				if m, err := gc.Geocode(ctx, theatreQuery(theatre)); err == nil && m != nil {
					ll = m.Loc
				}
			}
			geo[theatre] = ll
			rep.Theatres++
		}

		desc := ""
		if a := strings.TrimSpace(r.Get("Muallif")); a != "" {
			desc = "Muallif: " + a
		}
		title := map[string]string{"uz": titleCase2(show)}
		venue := map[string]string{"uz": titleCase2(theatre)}
		if desc != "" {
			title["uz_note"] = desc
		}
		out = append(out, EventRow{
			ID:        "egov-th-" + shortHash(theatre+"|"+dayStr+"|"+timeStr+"|"+show),
			CityID:    "tashkent",
			Kind:      "theatre",
			Title:     title,
			Venue:     venue,
			StartsAt:  start,
			EndsAt:    start.Add(2 * time.Hour),
			Lat:       ll.Lat,
			Lng:       ll.Lng,
			SourceURL: "https://data.egov.uz/eng/dataset/" + TheatreRepertoireDataset,
		})
		rep.Events++
	}
	if log != nil {
		log.Info("teatr tadbirlari tayyor", "qator", rep.Rows, "tadbir", rep.Events, "teatr", rep.Theatres, "o'tkazildi", rep.Skipped)
	}
	return out, rep, nil
}

// eventTime — joriy oyda `day` kuni, `hhmm` vaqti. Kun o'tgan bo'lsa keyingi oyga suriladi.
func eventTime(now time.Time, day int, hhmm string, loc *time.Location) time.Time {
	h, m := 19, 0 // default 19:00
	hhmm = strings.ReplaceAll(strings.ReplaceAll(hhmm, ".", ":"), " ", "")
	if parts := strings.SplitN(hhmm, ":", 2); len(parts) >= 1 {
		if v, err := strconv.Atoi(parts[0]); err == nil && v >= 0 && v < 24 {
			h = v
		}
		if len(parts) == 2 {
			if v, err := strconv.Atoi(parts[1]); err == nil && v >= 0 && v < 60 {
				m = v
			}
		}
	}
	year, month := now.Year(), now.Month()
	// day oy uzunligidan oshsa yoki kun allaqachon o'tgan bo'lsa — keyingi oy
	if day > daysIn(year, month) || (day < now.Day()) {
		month++
		if month > 12 {
			month = 1
			year++
		}
	}
	if day > daysIn(year, month) {
		day = daysIn(year, month)
	}
	return time.Date(year, month, day, h, m, 0, 0, loc)
}

func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func theatreQuery(name string) string {
	n := titleCase2(name)
	return n + ", Toshkent, O‘zbekiston"
}

func shortHash(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])[:16]
}

// titleCase2 — butun boshli katta harfli nomlarni ("MUQIMIY NOMIDAGI...") o'qilsa bo'ladigan holga keltiradi.
func titleCase2(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	// Agar ko'p harf katta bo'lsa — titleCase; aks holda tegmaymiz.
	up, letters := 0, 0
	for _, r := range s {
		if r >= 'A' && r <= 'Z' || r == 'ʻ' || (r >= 'А' && r <= 'Я') {
			up++
		}
		if r >= 'A' && r <= 'z' || r >= 'А' && r <= 'я' {
			letters++
		}
	}
	if letters > 0 && up*2 > letters {
		return titleCase(s)
	}
	return s
}

// IngestEvents — tayyor tadbir qatorlarini events jadvaliga yozadi (idempotent). Avval eski egov teatr tadbirlarini o'chiradi.
func IngestEvents(ctx context.Context, db *pgxpool.Pool, rows []EventRow, dryRun bool) (int, error) {
	if dryRun {
		return len(rows), nil
	}
	// Teatr nomini mavjud `theatre` joylariga moslashtirish uchun indeks (aniqroq koordinata).
	theatres := loadTheatrePlaces(ctx, db)

	var n int
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// faqat shu importdan kelgan eski teatr tadbirlarini tozalaymiz (id prefiksi bo'yicha)
		if _, err := tx.Exec(ctx, `DELETE FROM events WHERE id LIKE 'egov-th-%'`); err != nil {
			return err
		}
		for _, e := range rows {
			if ll, ok := matchTheatre(theatres, e.Venue["uz"]); ok {
				e.Lat, e.Lng = ll.Lat, ll.Lng
			}
			title, _ := json.Marshal(e.Title)
			venue, _ := json.Marshal(e.Venue)
			// data.egov.uz da narx yo'q: is_free=false va price NULL — "narxi noma'lum" (oldin xato "bepul" edi)
			if _, err := tx.Exec(ctx, `INSERT INTO events (id, city_id, kind, title, venue, starts_at, ends_at, lat, lng,
				is_free, source_url, source, status)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,false,$10,'data.egov.uz','published')
				ON CONFLICT (id) DO UPDATE SET city_id=EXCLUDED.city_id, kind=EXCLUDED.kind, title=EXCLUDED.title,
				  venue=EXCLUDED.venue, starts_at=EXCLUDED.starts_at, ends_at=EXCLUDED.ends_at, lat=EXCLUDED.lat,
				  lng=EXCLUDED.lng, is_free=EXCLUDED.is_free, source_url=EXCLUDED.source_url, updated_at=now()`,
				e.ID, e.CityID, e.Kind, title, venue, e.StartsAt, e.EndsAt, e.Lat, e.Lng, e.SourceURL); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

type theatrePlace struct {
	loc   domain.LatLng
	words []string // nomdagi o'ziga xos (≥5 harf) so'zlar
}

func loadTheatrePlaces(ctx context.Context, db *pgxpool.Pool) []theatrePlace {
	rows, err := db.Query(ctx, `SELECT p.lat, p.lng, i.name FROM places p JOIN place_i18n i ON i.place_id = p.id
		WHERE p.category = 'theatre' AND p.status = 'published'`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []theatrePlace
	for rows.Next() {
		var t theatrePlace
		var name string
		if err := rows.Scan(&t.loc.Lat, &t.loc.Lng, &name); err != nil {
			continue
		}
		t.words = sigWords(name)
		if len(t.words) > 0 {
			out = append(out, t)
		}
	}
	return out
}

// matchTheatre — tadbir joyi nomi (venue) qaysidir theatre joyiga mos kelsa, uning koordinatasini qaytaradi.
// Mos kelish: joy nomidagi o'ziga xos so'zlardan biri venue ichida bo'lsa ("Navoiy", "Muqimiy", "satira" ...).
func matchTheatre(theatres []theatrePlace, venue string) (domain.LatLng, bool) {
	v := " " + strings.ToLower(venue) + " "
	best := -1
	var bestLoc domain.LatLng
	bestN := 0
	for _, t := range theatres {
		n := 0
		for _, w := range t.words {
			if strings.Contains(v, " "+w) || strings.Contains(v, w+" ") || strings.Contains(v, w) {
				n++
			}
		}
		if n > bestN {
			bestN, best, bestLoc = n, 1, t.loc
		}
	}
	return bestLoc, best > 0 && bestN > 0
}

// sigWords — nomdagi o'ziga xos (umumiy bo'lmagan) so'zlar: "teatr", "davlat", "nomidagi" kabilar tashlab yuboriladi.
func sigWords(name string) []string {
	stop := map[string]bool{"teatr": true, "teatri": true, "davlat": true, "nomidagi": true, "akademik": true,
		"oʻzbekiston": true, "ozbekiston": true, "milliy": true, "respublika": true, "drama": true, "musiqali": true}
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'а' && r <= 'я' || r == 'ʻ' || r == 'ʼ' || r == '\'')
	}) {
		w = strings.Trim(w, "ʻʼ'")
		if len([]rune(w)) >= 5 && !stop[w] {
			out = append(out, w)
		}
	}
	return out
}
