package joboffer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Repo is the SQLite implementation of Reader and Writer.
type Repo struct {
	db *sql.DB
}

// NewRepo builds a Repo over the given database. The job_offers table is created
// by the shared schema migration at startup; the repo assumes it exists.
func NewRepo(db *sql.DB) *Repo {
	return &Repo{db: db}
}

// Compile-time assertions that Repo satisfies both interfaces it exports.
var (
	_ Reader = (*Repo)(nil)
	_ Writer = (*Repo)(nil)
)

// jobOfferColumns is the canonical select list, shared by every read so the
// scan order and the column list cannot drift apart.
const jobOfferColumns = `id, url, title, company, location, description, created_at`

func (r *Repo) GetByID(ctx context.Context, id int64) (JobOffer, error) {
	return r.queryOne(ctx, `SELECT `+jobOfferColumns+` FROM job_offers WHERE id = ?`, id)
}

func (r *Repo) GetByURL(ctx context.Context, url string) (JobOffer, error) {
	return r.queryOne(ctx, `SELECT `+jobOfferColumns+` FROM job_offers WHERE url = ?`, url)
}

// ListAll returns every captured Job Offer, most recently captured first. As
// with ListByJobOffer's Match ordering, the id DESC tiebreaker matters because
// SQLite's CURRENT_TIMESTAMP has one-second resolution and several offers can
// be captured within the same second. An empty (non-nil) slice is returned when
// nothing has been captured yet, so callers serialize a JSON array, not null.
func (r *Repo) ListAll(ctx context.Context) ([]JobOffer, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+jobOfferColumns+` FROM job_offers ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("job offer: list: %w", err)
	}
	out := []JobOffer{}
	for rows.Next() {
		var o JobOffer
		if err := rows.Scan(&o.ID, &o.URL, &o.Title, &o.Company, &o.Location, &o.Description, &o.CreatedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("job offer: list scan: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("job offer: list rows: %w", err)
	}
	rows.Close()
	return out, nil
}

func (r *Repo) queryOne(ctx context.Context, query string, args ...any) (JobOffer, error) {
	var o JobOffer
	err := r.db.QueryRowContext(ctx, query, args...).
		Scan(&o.ID, &o.URL, &o.Title, &o.Company, &o.Location, &o.Description, &o.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return JobOffer{}, ErrNotFound
	}
	if err != nil {
		return JobOffer{}, fmt.Errorf("job offer: query: %w", err)
	}
	return o, nil
}

// Upsert is the dedup point for Job Offer Capture (see CONTEXT.md). It finds a
// job offer by URL first; only if none exists does it insert. Fields are
// immutable after capture, so a repeat Upsert for the same URL returns the
// original row unchanged.
//
// The SELECT-then-INSERT is safe here because the API opens the database with a
// single connection (SetMaxOpenConns(1)), so nothing can race between the
// lookup and the insert.
func (r *Repo) Upsert(ctx context.Context, in UpsertInput) (JobOffer, error) {
	if in.URL == "" {
		return JobOffer{}, errors.New("job offer: upsert requires a non-empty URL")
	}

	// Existing row wins — never update its (immutable) captured fields.
	if existing, err := r.GetByURL(ctx, in.URL); err == nil {
		return existing, nil
	} else if !errors.Is(err, ErrNotFound) {
		return JobOffer{}, err
	}

	res, err := r.db.ExecContext(ctx,
		`INSERT INTO job_offers (url, title, company, location, description) VALUES (?, ?, ?, ?, ?)`,
		in.URL, in.Title, in.Company, in.Location, in.Description,
	)
	if err != nil {
		return JobOffer{}, fmt.Errorf("job offer: insert: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return JobOffer{}, fmt.Errorf("job offer: insert id: %w", err)
	}
	return r.GetByID(ctx, id)
}
