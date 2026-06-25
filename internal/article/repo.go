package article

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

// NewRepo builds a Repo over the given database. The articles table is created
// by the shared schema migration at startup; the repo assumes it exists.
func NewRepo(db *sql.DB) *Repo {
	return &Repo{db: db}
}

// Compile-time assertions that Repo satisfies both interfaces it exports.
var (
	_ Reader = (*Repo)(nil)
	_ Writer = (*Repo)(nil)
)

func (r *Repo) GetByID(ctx context.Context, id int64) (Article, error) {
	return r.queryOne(ctx, `SELECT id, url, title, content, source, created_at FROM articles WHERE id = ?`, id)
}

func (r *Repo) GetByURL(ctx context.Context, url string) (Article, error) {
	return r.queryOne(ctx, `SELECT id, url, title, content, source, created_at FROM articles WHERE url = ?`, url)
}

func (r *Repo) queryOne(ctx context.Context, query string, args ...any) (Article, error) {
	var a Article
	err := r.db.QueryRowContext(ctx, query, args...).
		Scan(&a.ID, &a.URL, &a.Title, &a.Content, &a.Source, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Article{}, ErrNotFound
	}
	if err != nil {
		return Article{}, fmt.Errorf("article: query: %w", err)
	}
	return a, nil
}

// Upsert is the dedup point for the whole system (see CONTEXT.md / PRD). It
// finds an article by URL first; only if none exists does it insert. Content
// and source are immutable after creation, so a repeat Upsert for the same URL
// returns the original row unchanged.
//
// The SELECT-then-INSERT is safe here because the API opens the database with a
// single connection (SetMaxOpenConns(1)), so nothing can race between the
// lookup and the insert.
func (r *Repo) Upsert(ctx context.Context, in UpsertInput) (Article, error) {
	if in.URL == "" {
		return Article{}, errors.New("article: upsert requires a non-empty URL")
	}

	// Existing row wins — never update its (immutable) content, title, or source.
	if existing, err := r.GetByURL(ctx, in.URL); err == nil {
		return existing, nil
	} else if !errors.Is(err, ErrNotFound) {
		return Article{}, err
	}

	// The manual creation path may leave Source unset; treat the zero value as
	// "manual" so callers that don't pass a source get the default label here
	// (mirroring the column's DEFAULT, which covers rows created any other way).
	source := in.Source
	if source == "" {
		source = SourceManual
	}

	res, err := r.db.ExecContext(ctx,
		`INSERT INTO articles (url, title, content, source) VALUES (?, ?, ?, ?)`,
		in.URL, in.Title, in.Content, source,
	)
	if err != nil {
		return Article{}, fmt.Errorf("article: insert: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Article{}, fmt.Errorf("article: insert id: %w", err)
	}
	return r.GetByID(ctx, id)
}
