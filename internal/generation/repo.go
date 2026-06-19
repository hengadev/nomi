package generation

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"nomi/internal/shared/platform"
)

// Repo is the SQLite implementation of RequestStore.
type Repo struct {
	db *sql.DB
}

// NewRepo builds a Repo over the given database.
func NewRepo(db *sql.DB) *Repo {
	return &Repo{db: db}
}

var _ RequestStore = (*Repo)(nil)

// Create inserts a request row. The target platforms are stored as a JSON array
// on the row (not a join table) because they are fixed at creation and never
// queried independently of their parent request.
func (r *Repo) Create(ctx context.Context, articleID int64, platforms []platform.Platform) (ContentGenerationRequest, error) {
	if len(platforms) == 0 {
		return ContentGenerationRequest{}, fmt.Errorf("generation: no platforms to store")
	}
	names := make([]string, len(platforms))
	for i, p := range platforms {
		names[i] = string(p)
	}
	platformsJSON, err := json.Marshal(names)
	if err != nil {
		return ContentGenerationRequest{}, fmt.Errorf("generation: marshal platforms: %w", err)
	}

	var (
		req          ContentGenerationRequest
		rawPlatforms string
	)
	err = r.db.QueryRowContext(ctx,
		`INSERT INTO content_generation_requests (article_id, platforms)
		 VALUES (?, ?)
		 RETURNING id, article_id, platforms, created_at`,
		articleID, string(platformsJSON),
	).Scan(&req.ID, &req.ArticleID, &rawPlatforms, &req.CreatedAt)
	if err != nil {
		return ContentGenerationRequest{}, fmt.Errorf("generation: insert request: %w", err)
	}
	req.Platforms = parsePlatforms(rawPlatforms)
	return req, nil
}

// ListByArticle returns every request for an article in creation order.
func (r *Repo) ListByArticle(ctx context.Context, articleID int64) ([]ContentGenerationRequest, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, article_id, platforms, created_at
		 FROM content_generation_requests WHERE article_id = ? ORDER BY id ASC`,
		articleID,
	)
	if err != nil {
		return nil, fmt.Errorf("generation: list requests: %w", err)
	}
	defer rows.Close()

	out := []ContentGenerationRequest{}
	for rows.Next() {
		var (
			req          ContentGenerationRequest
			rawPlatforms string
		)
		if err := rows.Scan(&req.ID, &req.ArticleID, &rawPlatforms, &req.CreatedAt); err != nil {
			return nil, fmt.Errorf("generation: scan request: %w", err)
		}
		req.Platforms = parsePlatforms(rawPlatforms)
		out = append(out, req)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("generation: rows: %w", err)
	}
	return out, nil
}

// ListArticleIDs returns the distinct article ids that have at least one
// Content Generation Request, most recently active first. Grouping by
// article_id collapses an article's many requests (including regenerations)
// into a single row, so the history view never shows duplicates. Ordering by
// MAX(created_at) DESC surfaces the articles the user touched most recently;
// MAX(id) DESC is a deterministic tiebreaker, which matters because SQLite's
// CURRENT_TIMESTAMP has one-second resolution and a test run inserts many rows
// within the same second.
func (r *Repo) ListArticleIDs(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT article_id
		 FROM content_generation_requests
		 GROUP BY article_id
		 ORDER BY MAX(created_at) DESC, MAX(id) DESC, article_id DESC`)
	if err != nil {
		return nil, fmt.Errorf("generation: list article ids: %w", err)
	}
	defer rows.Close()

	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("generation: scan article id: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("generation: rows: %w", err)
	}
	return out, nil
}

// parsePlatforms decodes the JSON array stored on a request row back into
// platform values. A malformed row yields an empty slice rather than an error,
// since the column is written exclusively by Create and is always valid.
func parsePlatforms(raw string) []platform.Platform {
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return nil
	}
	out := make([]platform.Platform, len(names))
	for i, n := range names {
		out[i] = platform.Platform(n)
	}
	return out
}
