package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Paketlar: foydalanuvchi yiqqan joylar to'plami (likopcha) — ulashiladi, safarga aylanadi, ko'chiriladi.

var ErrNotOwner = errors.New("not_owner")

type Package struct {
	ID         uuid.UUID
	UserID     string
	Name       string
	CityID     *string
	IsPublic   bool
	CopiedFrom *uuid.UUID
	Copies     int
	CreatedAt  time.Time
	PlaceIDs   []string // tartiblangan (position)
	Hidden     bool     // moderatsiya yashirgan (faqat Package() to'ldiradi)
}

func (s *Store) CreatePackage(ctx context.Context, userID, name string, cityID *string) (uuid.UUID, error) {
	id := uuid.Must(uuid.NewV7())
	_, err := s.DB.Exec(ctx, `INSERT INTO packages (id, user_id, name, city_id) VALUES ($1, $2, $3, $4)`, id, userID, name, cityID)
	return id, err
}

// MyPackages — foydalanuvchi paketlari (joylarsiz, lekin joy soni bilan ro'yxat uchun).
func (s *Store) MyPackages(ctx context.Context, userID string) ([]Package, error) {
	rows, err := s.DB.Query(ctx, `SELECT p.id, p.user_id, p.name, p.city_id, p.is_public, p.copied_from, p.copies, p.created_at,
		  COALESCE(array_agg(pp.place_id ORDER BY pp.position, pp.added_at) FILTER (WHERE pp.place_id IS NOT NULL), '{}')
		FROM packages p LEFT JOIN package_places pp ON pp.package_id = p.id
		WHERE p.user_id = $1 GROUP BY p.id ORDER BY p.updated_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPackages(rows)
}

// PublicPackages — ommaviy paketlar (tavsiya uchun), ommaboplik bo'yicha. O'ziniki chiqarilmaydi.
func (s *Store) PublicPackages(ctx context.Context, cityID, exceptUser string, limit int) ([]Package, error) {
	if limit <= 0 {
		limit = 30
	}
	args := []any{exceptUser, limit}
	cityCond := ""
	if cityID != "" {
		args = append(args, cityID)
		cityCond = " AND p.city_id = $3"
	}
	rows, err := s.DB.Query(ctx, `SELECT p.id, p.user_id, p.name, p.city_id, p.is_public, p.copied_from, p.copies, p.created_at,
		  COALESCE(array_agg(pp.place_id ORDER BY pp.position, pp.added_at) FILTER (WHERE pp.place_id IS NOT NULL), '{}')
		FROM packages p LEFT JOIN package_places pp ON pp.package_id = p.id
		WHERE p.is_public AND p.hidden_at IS NULL AND p.user_id <> $1
		  AND NOT EXISTS (SELECT 1 FROM user_blocks b WHERE b.user_id = $1 AND b.blocked_id = p.user_id)`+cityCond+`
		GROUP BY p.id HAVING count(pp.place_id) > 0
		ORDER BY p.copies DESC, p.created_at DESC LIMIT $2`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPackages(rows)
}

func scanPackages(rows pgx.Rows) ([]Package, error) {
	out := []Package{}
	for rows.Next() {
		var p Package
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.CityID, &p.IsPublic, &p.CopiedFrom, &p.Copies, &p.CreatedAt, &p.PlaceIDs); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Package — bitta paket (joy id lari bilan). Egasi yoki ommaviy bo'lishi tekshiruvi handlerda.
func (s *Store) Package(ctx context.Context, id uuid.UUID) (Package, error) {
	var p Package
	err := s.DB.QueryRow(ctx, `SELECT p.id, p.user_id, p.name, p.city_id, p.is_public, p.copied_from, p.copies, p.created_at,
		  COALESCE(array_agg(pp.place_id ORDER BY pp.position, pp.added_at) FILTER (WHERE pp.place_id IS NOT NULL), '{}'),
		  p.hidden_at IS NOT NULL
		FROM packages p LEFT JOIN package_places pp ON pp.package_id = p.id
		WHERE p.id = $1 GROUP BY p.id`, id).
		Scan(&p.ID, &p.UserID, &p.Name, &p.CityID, &p.IsPublic, &p.CopiedFrom, &p.Copies, &p.CreatedAt, &p.PlaceIDs, &p.Hidden)
	if errors.Is(err, pgx.ErrNoRows) {
		return Package{}, ErrNotFound
	}
	return p, err
}

func (s *Store) UpdatePackage(ctx context.Context, id uuid.UUID, userID string, name *string, isPublic *bool) error {
	ct, err := s.DB.Exec(ctx, `UPDATE packages SET name = COALESCE($3, name), is_public = COALESCE($4, is_public), updated_at = now()
		WHERE id = $1 AND user_id = $2`, id, userID, name, isPublic)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotOwner
	}
	return nil
}

func (s *Store) DeletePackage(ctx context.Context, id uuid.UUID, userID string) error {
	ct, err := s.DB.Exec(ctx, `DELETE FROM packages WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotOwner
	}
	return nil
}

// AddPackagePlace — joyni paketga qo'shadi (oxiriga). Egasi bo'lishi shart.
func (s *Store) AddPackagePlace(ctx context.Context, id uuid.UUID, userID, placeID string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT true FROM packages WHERE id = $1 AND user_id = $2`, id, userID).Scan(&ok); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotOwner
			}
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO package_places (package_id, place_id, position)
			VALUES ($1, $2, COALESCE((SELECT max(position) + 1 FROM package_places WHERE package_id = $1), 0))
			ON CONFLICT (package_id, place_id) DO NOTHING`, id, placeID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE packages SET updated_at = now() WHERE id = $1`, id)
		return err
	})
}

func (s *Store) RemovePackagePlace(ctx context.Context, id uuid.UUID, userID, placeID string) error {
	ct, err := s.DB.Exec(ctx, `DELETE FROM package_places WHERE place_id = $2
		AND package_id = (SELECT id FROM packages WHERE id = $1 AND user_id = $3)`, id, placeID, userID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		// paket egasi emas yoki joy yo'q — egalikni alohida tekshiramiz
		var ok bool
		if e := s.DB.QueryRow(ctx, `SELECT true FROM packages WHERE id = $1 AND user_id = $2`, id, userID).Scan(&ok); errors.Is(e, pgx.ErrNoRows) {
			return ErrNotOwner
		}
	}
	return nil
}

// ReorderPackagePlaces — paket joylarining yangi tartibi (placeIDs ketma-ketligi bo'yicha position).
// Ro'yxatda yo'q joylar oxirida o'z tartibida qoladi; paketda yo'q id'lar e'tiborsiz.
func (s *Store) ReorderPackagePlaces(ctx context.Context, id uuid.UUID, userID string, placeIDs []string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT true FROM packages WHERE id = $1 AND user_id = $2`, id, userID).Scan(&ok); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotOwner
			}
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE package_places pp SET position = o.ord - 1
			FROM unnest($2::text[]) WITH ORDINALITY AS o(place_id, ord)
			WHERE pp.package_id = $1 AND pp.place_id = o.place_id`, id, placeIDs); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE package_places SET position = $3 + position
			WHERE package_id = $1 AND NOT (place_id = ANY($2::text[]))`, id, placeIDs, len(placeIDs)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE packages SET updated_at = now() WHERE id = $1`, id)
		return err
	})
}

// CopyPackage — ommaviy yoki o'z paketini yangi paketga ko'chiradi (menga). Asl paket copies oshiriladi.
func (s *Store) CopyPackage(ctx context.Context, srcID uuid.UUID, userID string) (uuid.UUID, error) {
	newID := uuid.Must(uuid.NewV7())
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var name string
		var cityID *string
		var isPublic bool
		var owner string
		var hidden bool
		err := tx.QueryRow(ctx, `SELECT name, city_id, is_public, user_id, hidden_at IS NOT NULL FROM packages WHERE id = $1`, srcID).
			Scan(&name, &cityID, &isPublic, &owner, &hidden)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if (!isPublic || hidden) && owner != userID {
			return ErrNotOwner // boshqaning yopiq paketini ko'chirib bo'lmaydi
		}
		if _, err := tx.Exec(ctx, `INSERT INTO packages (id, user_id, name, city_id, copied_from) VALUES ($1, $2, $3, $4, $5)`,
			newID, userID, name, cityID, srcID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO package_places (package_id, place_id, position, added_at)
			SELECT $1, place_id, position, now() FROM package_places WHERE package_id = $2`, newID, srcID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE packages SET copies = copies + 1 WHERE id = $1`, srcID)
		return err
	})
	return newID, err
}
