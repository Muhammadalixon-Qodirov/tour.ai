package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// External — joyni tashqi xaritadan (Google/Yandex) boyitish keshi (0018_place_external).
type External struct {
	PlaceID     string
	Source      string
	Found       bool
	PhotoURL    string
	Attribution string
	Rating      *float64
	OpenNow     *bool
	FetchedAt   time.Time
}

// ExternalPlace — keshlangan boyitish (yo'q bo'lsa ok=false).
func (s *Store) ExternalPlace(ctx context.Context, placeID string) (External, bool, error) {
	var e External
	err := s.DB.QueryRow(ctx, `SELECT place_id, source, found, coalesce(photo_url,''), coalesce(attribution,''), rating, open_now, fetched_at
		FROM place_external WHERE place_id = $1`, placeID).
		Scan(&e.PlaceID, &e.Source, &e.Found, &e.PhotoURL, &e.Attribution, &e.Rating, &e.OpenNow, &e.FetchedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return External{}, false, nil
	}
	if err != nil {
		return External{}, false, err
	}
	return e, true, nil
}

// SaveExternal — upsert (fetched_at yangilanadi).
func (s *Store) SaveExternal(ctx context.Context, e External) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO place_external (place_id, source, found, photo_url, attribution, rating, open_now, fetched_at)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''), $6, $7, now())
		ON CONFLICT (place_id) DO UPDATE SET source = EXCLUDED.source, found = EXCLUDED.found,
		  photo_url = EXCLUDED.photo_url, attribution = EXCLUDED.attribution, rating = EXCLUDED.rating,
		  open_now = EXCLUDED.open_now, fetched_at = now()`,
		e.PlaceID, e.Source, e.Found, e.PhotoURL, e.Attribution, e.Rating, e.OpenNow)
	return err
}
