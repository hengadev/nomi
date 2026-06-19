package suggestion

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"nomi/internal/shared/platform"
)

// Repo is the SQLite implementation of Store.
type Repo struct {
	db *sql.DB
}

// NewRepo builds a Repo over the given database. The post_suggestions table is
// created by the shared schema migration at startup.
func NewRepo(db *sql.DB) *Repo {
	return &Repo{db: db}
}

var _ Store = (*Repo)(nil)

// CreateMany inserts every body for one request+platform inside a single
// transaction, so a batch is all-or-nothing. All rows start Pending. IDs and
// timestamps are read back from each RETURNING row.
func (r *Repo) CreateMany(ctx context.Context, requestID int64, p platform.Platform, bodies []string) ([]Suggestion, error) {
	if len(bodies) == 0 {
		return []Suggestion{}, nil
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("suggestion: begin tx: %w", err)
	}
	defer tx.Rollback() // safe no-op after Commit

	const insertSQL = `INSERT INTO post_suggestions (request_id, platform, body, approval)
		VALUES (?, ?, ?, 'pending')
		RETURNING id, request_id, platform, body, approval, created_at, updated_at`

	out := make([]Suggestion, 0, len(bodies))
	for _, body := range bodies {
		var (
			s          Suggestion
			plat, appr string
		)
		err := tx.QueryRowContext(ctx, insertSQL, requestID, string(p), body).
			Scan(&s.ID, &s.RequestID, &plat, &s.Body, &appr, &s.CreatedAt, &s.UpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("suggestion: insert: %w", err)
		}
		s.Platform = platform.Platform(plat)
		s.Approval = Approval(appr)
		out = append(out, s)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("suggestion: commit: %w", err)
	}
	return out, nil
}

// ListByRequest returns the suggestions for one request in insertion order. An
// empty (non-nil) slice is returned when there are none, so callers serialize
// JSON arrays, not null.
func (r *Repo) ListByRequest(ctx context.Context, requestID int64) ([]Suggestion, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, request_id, platform, body, approval, created_at, updated_at
		 FROM post_suggestions WHERE request_id = ? ORDER BY id ASC`,
		requestID,
	)
	if err != nil {
		return nil, fmt.Errorf("suggestion: list: %w", err)
	}
	defer rows.Close()

	out := []Suggestion{}
	for rows.Next() {
		var (
			s          Suggestion
			plat, appr string
		)
		if err := rows.Scan(&s.ID, &s.RequestID, &plat, &s.Body, &appr, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, fmt.Errorf("suggestion: scan: %w", err)
		}
		s.Platform = platform.Platform(plat)
		s.Approval = Approval(appr)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("suggestion: rows: %w", err)
	}
	return out, nil
}

// UpdateText overwrites the body of one suggestion and forces its approval back
// to pending in a single UPDATE — not two separate statements — so the reset
// rule cannot be bypassed by calling code. updated_at advances so callers can
// tell an edited row from its original. An unknown id yields ErrNotFound.
//
// The 'pending' literal mirrors CreateMany's INSERT literal and the schema's
// column default; it is the single canonical starting approval state.
func (r *Repo) UpdateText(ctx context.Context, id int64, body string) (Suggestion, error) {
	var (
		s          Suggestion
		plat, appr string
	)
	err := r.db.QueryRowContext(ctx,
		`UPDATE post_suggestions
		   SET body = ?, approval = 'pending', updated_at = CURRENT_TIMESTAMP
		 WHERE id = ?
		 RETURNING id, request_id, platform, body, approval, created_at, updated_at`,
		body, id,
	).Scan(&s.ID, &s.RequestID, &plat, &s.Body, &appr, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Suggestion{}, ErrNotFound
		}
		return Suggestion{}, fmt.Errorf("suggestion: update text: %w", err)
	}
	s.Platform = platform.Platform(plat)
	s.Approval = Approval(appr)
	return s, nil
}

// SetApproval records the user's review decision on one suggestion. It updates
// only the approval column (plus updated_at) — the body is deliberately absent
// from the SET list, so an approval decision can never alter a suggestion's
// wording. Only the one identified row changes; sibling suggestions for the
// same platform, request, or article are untouched, because approval is
// independent per suggestion (there is no exclusivity rule). The body is read
// back via RETURNING so the caller receives the unchanged wording in the
// result. An unknown id yields ErrNotFound.
func (r *Repo) SetApproval(ctx context.Context, id int64, approval Approval) (Suggestion, error) {
	var (
		s          Suggestion
		plat, appr string
	)
	err := r.db.QueryRowContext(ctx,
		`UPDATE post_suggestions
		   SET approval = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ?
		 RETURNING id, request_id, platform, body, approval, created_at, updated_at`,
		string(approval), id,
	).Scan(&s.ID, &s.RequestID, &plat, &s.Body, &appr, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Suggestion{}, ErrNotFound
		}
		return Suggestion{}, fmt.Errorf("suggestion: set approval: %w", err)
	}
	s.Platform = platform.Platform(plat)
	s.Approval = Approval(appr)
	return s, nil
}
