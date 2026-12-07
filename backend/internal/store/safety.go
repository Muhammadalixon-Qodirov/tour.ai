package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Do'kon talablari (Apple 1.2): foydalanuvchini bloklash va ochiq paketga shikoyat.

var ErrSelfBlock = errors.New("self_block")

type Block struct {
	AuthorID  string // bloklangan foydalanuvchining public_id si
	Name      *string
	CreatedAt time.Time
}

// userByPublicID — public_id bo'yicha ichki user id. Topilmasa ErrNotFound.
func userByPublicID(ctx context.Context, q querier, publicID string) (string, error) {
	if _, err := uuid.Parse(publicID); err != nil {
		return "", ErrNotFound
	}
	var id string
	err := q.QueryRow(ctx, `SELECT id FROM users WHERE public_id = $1`, publicID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

// BlockUser — userID authorID (public_id) ni bloklaydi. Takroriy bloklash xato emas.
func (s *Store) BlockUser(ctx context.Context, userID, authorID string) error {
	target, err := userByPublicID(ctx, s.DB, authorID)
	if err != nil {
		return err
	}
	if target == userID {
		return ErrSelfBlock
	}
	_, err = s.DB.Exec(ctx, `INSERT INTO user_blocks (user_id, blocked_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, userID, target)
	return err
}

func (s *Store) UnblockUser(ctx context.Context, userID, authorID string) error {
	target, err := userByPublicID(ctx, s.DB, authorID)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `DELETE FROM user_blocks WHERE user_id = $1 AND blocked_id = $2`, userID, target)
	return err
}

func (s *Store) Blocks(ctx context.Context, userID string) ([]Block, error) {
	rows, err := s.DB.Query(ctx, `SELECT u.public_id::text, u.display_name, b.created_at FROM user_blocks b
		JOIN users u ON u.id = b.blocked_id WHERE b.user_id = $1 ORDER BY b.created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Block{}
	for rows.Next() {
		var b Block
		if err := rows.Scan(&b.AuthorID, &b.Name, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ---------- Admin: bloklashlar (Apple: bloklash dasturchiga ham xabar beradi) ----------

type BlockedUser struct {
	AuthorID    string
	Name        *string
	Blocks      int
	LastBlocked time.Time
}

// AdminBlockedUsers — eng ko'p bloklangan foydalanuvchilar (moderatsiya uchun signal).
func (s *Store) AdminBlockedUsers(ctx context.Context, limit, offset int) ([]BlockedUser, error) {
	rows, err := s.DB.Query(ctx, `SELECT u.public_id::text, u.display_name, count(*), max(b.created_at) FROM user_blocks b
		JOIN users u ON u.id = b.blocked_id GROUP BY u.id ORDER BY max(b.created_at) DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BlockedUser{}
	for rows.Next() {
		var b BlockedUser
		if err := rows.Scan(&b.AuthorID, &b.Name, &b.Blocks, &b.LastBlocked); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ---------- Paketga shikoyat ----------

// ReportPackage — shikoyat; ReportHideThreshold ta turli foydalanuvchidan keyin paket yashiriladi.
func (s *Store) ReportPackage(ctx context.Context, packageID uuid.UUID, userID, reason string) (hidden bool, err error) {
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO package_reports (package_id, user_id, reason) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`,
			packageID, userID, reason); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM package_reports WHERE package_id = $1`, packageID).Scan(&n); err != nil {
			return err
		}
		if n >= ReportHideThreshold {
			tag, err := tx.Exec(ctx, `UPDATE packages SET hidden_at = now() WHERE id = $1 AND hidden_at IS NULL`, packageID)
			hidden = err == nil && tag.RowsAffected() > 0
			return err
		}
		return nil
	})
	return hidden, err
}

type ReportedPackage struct {
	Package
	OwnerName *string
	Reports   int
	Reasons   []string
}

// AdminPackages — status: "reported" (shikoyati bor), "hidden" (yashirilgan).
func (s *Store) AdminPackages(ctx context.Context, status string, limit, offset int) ([]ReportedPackage, error) {
	cond := `EXISTS (SELECT 1 FROM package_reports r WHERE r.package_id = p.id)`
	if status == "hidden" {
		cond = `p.hidden_at IS NOT NULL`
	}
	rows, err := s.DB.Query(ctx, `SELECT p.id, p.user_id, p.name, p.city_id, p.is_public, p.copied_from, p.copies, p.created_at,
		  COALESCE((SELECT array_agg(pp.place_id ORDER BY pp.position, pp.added_at) FROM package_places pp WHERE pp.package_id = p.id), '{}'),
		  p.hidden_at IS NOT NULL, u.display_name,
		  (SELECT count(*) FROM package_reports r WHERE r.package_id = p.id),
		  COALESCE((SELECT array_agg(r.reason ORDER BY r.created_at) FROM package_reports r WHERE r.package_id = p.id), '{}')
		FROM packages p JOIN users u ON u.id = p.user_id WHERE `+cond+`
		ORDER BY p.created_at DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReportedPackage{}
	for rows.Next() {
		var rp ReportedPackage
		p := &rp.Package
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.CityID, &p.IsPublic, &p.CopiedFrom, &p.Copies, &p.CreatedAt, &p.PlaceIDs,
			&p.Hidden, &rp.OwnerName, &rp.Reports, &rp.Reasons); err != nil {
			return nil, err
		}
		out = append(out, rp)
	}
	return out, rows.Err()
}

// AdminSetPackageHidden — yashirish yoki tiklash (tiklanganda eski shikoyatlar yopiladi).
func (s *Store) AdminSetPackageHidden(ctx context.Context, adminID string, id uuid.UUID, hide bool) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var prev bool
		err := tx.QueryRow(ctx, `SELECT hidden_at IS NOT NULL FROM packages WHERE id = $1 FOR UPDATE`, id).Scan(&prev)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if hide {
			_, err = tx.Exec(ctx, `UPDATE packages SET hidden_at = COALESCE(hidden_at, now()) WHERE id = $1`, id)
		} else {
			_, err = tx.Exec(ctx, `UPDATE packages SET hidden_at = NULL WHERE id = $1`, id)
			if err == nil {
				_, err = tx.Exec(ctx, `DELETE FROM package_reports WHERE package_id = $1`, id)
			}
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, adminID, "package.hidden", "package", id.String(), map[string]bool{"hidden": prev}, map[string]bool{"hidden": hide})
	})
}
