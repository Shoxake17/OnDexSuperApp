package listings

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore — Postgres ombori (`listings` sxemasi, migratsiya 0089_listings.sql).
// Hamma so'rov to'liq nom bilan (`listings.listing`) — R6 modul chegarasi.
type PGStore struct{ pool *pgxpool.Pool }

func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

const listingCols = `id, category, author_id, title, body, city, district, lat, lng,
	salary_min, salary_max, attrs, show_phone, status, reject_reason, report_count,
	created_at, updated_at, published_at, expires_at`

func scanListing(row pgx.Row) (*Listing, error) {
	var l Listing
	var attrs []byte
	if err := row.Scan(&l.ID, &l.Category, &l.AuthorID, &l.Title, &l.Body, &l.City, &l.District,
		&l.Lat, &l.Lng, &l.SalaryMin, &l.SalaryMax, &attrs, &l.ShowPhone, &l.Status,
		&l.RejectReason, &l.ReportCount, &l.CreatedAt, &l.UpdatedAt, &l.PublishedAt, &l.ExpiresAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	l.Attrs = attrs
	return &l, nil
}

func (p *PGStore) Insert(ctx context.Context, l Listing) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO listings.listing (`+listingCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
		l.ID, l.Category, l.AuthorID, l.Title, l.Body, l.City, l.District, l.Lat, l.Lng,
		l.SalaryMin, l.SalaryMax, []byte(l.Attrs), l.ShowPhone, l.Status, l.RejectReason, l.ReportCount,
		l.CreatedAt, l.UpdatedAt, l.PublishedAt, l.ExpiresAt)
	return mapErr(err)
}

func (p *PGStore) Get(ctx context.Context, id string) (*Listing, error) {
	return scanListing(p.pool.QueryRow(ctx, `SELECT `+listingCols+` FROM listings.listing WHERE id = $1`, id))
}

// Update — optimistik qulf: faqat updated_at = prev bo'lsa. author_id,
// category va created_at o'zgarmaydi (SET ro'yxatida yo'q).
func (p *PGStore) Update(ctx context.Context, l Listing, prev time.Time) error {
	tag, err := p.pool.Exec(ctx, `
		UPDATE listings.listing SET
			title=$2, body=$3, city=$4, district=$5, lat=$6, lng=$7, salary_min=$8, salary_max=$9,
			attrs=$10, show_phone=$11, status=$12, reject_reason=$13, report_count=$14,
			updated_at=$15, published_at=$16, expires_at=$17
		WHERE id=$1 AND updated_at=$18`,
		l.ID, l.Title, l.Body, l.City, l.District, l.Lat, l.Lng, l.SalaryMin, l.SalaryMax,
		[]byte(l.Attrs), l.ShowPhone, l.Status, l.RejectReason, l.ReportCount,
		l.UpdatedAt, l.PublishedAt, l.ExpiresAt, prev)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		if _, gerr := p.Get(ctx, l.ID); errors.Is(gerr, ErrNotFound) {
			return ErrNotFound
		}
		return ErrConflict
	}
	return nil
}

func (p *PGStore) ListByAuthor(ctx context.Context, authorID string, limit int) ([]Listing, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+listingCols+` FROM listings.listing
		WHERE author_id = $1 ORDER BY created_at DESC LIMIT $2`, authorID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Listing{}
	for rows.Next() {
		l, err := scanListing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

func (p *PGStore) CountByAuthorSince(ctx context.Context, authorID string, since time.Time) (int, error) {
	var n int
	err := p.pool.QueryRow(ctx, `SELECT count(*) FROM listings.listing WHERE author_id = $1 AND created_at >= $2`,
		authorID, since).Scan(&n)
	return n, err
}

func (p *PGStore) AddModeration(ctx context.Context, e ModerationEntry) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO listings.moderation (listing_id, actor, action, reason, at)
		VALUES ($1, $2, $3, $4, $5)`, e.ListingID, e.Actor, e.Action, e.Reason, e.At)
	return mapErr(err)
}

func (p *PGStore) ListExpired(ctx context.Context, now time.Time, limit int) ([]Listing, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+listingCols+` FROM listings.listing
		WHERE status = 'published' AND expires_at <= $1 ORDER BY expires_at LIMIT $2`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Listing{}
	for rows.Next() {
		l, err := scanListing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// mapErr — baza cheklovlari foydalanuvchi xatosiga: CHECK -> ErrInvalid,
// UNIQUE -> ErrConflict, FK -> ErrNotFound.
func mapErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "23514":
			return ErrInvalid
		case "23505":
			return ErrConflict
		case "23503":
			return ErrNotFound
		}
	}
	return err
}
