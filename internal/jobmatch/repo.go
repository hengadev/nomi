package jobmatch

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Repo is the SQLite implementation of Store.
type Repo struct {
	db *sql.DB
}

// NewRepo builds a Repo over the given database. The job_offer_matches and
// job_offer_match_candidates tables are created by the shared schema migration
// at startup; the repo assumes they exist.
func NewRepo(db *sql.DB) *Repo {
	return &Repo{db: db}
}

var _ Store = (*Repo)(nil)

// matchColumns is the canonical select list for match rows, shared by every
// read so the scan order and column list cannot drift apart.
const matchColumns = `id, job_offer_id, created_at`

// candidateColumns is the canonical select list for candidate rows.
const candidateColumns = `id, match_id, rank, variant, fit_level, rationale, created_at`

// Create inserts a new Match row and all of its Candidates inside a single
// transaction, so a Match is all-or-nothing: either the run and every one of its
// ranked Candidates land, or nothing does. IDs and timestamps are read back via
// RETURNING. Candidates are inserted in the given (rank) order, which the schema
// stores verbatim as the rank column.
func (r *Repo) Create(ctx context.Context, jobOfferID int64, candidates []Candidate) (MatchWithCandidates, error) {
	if len(candidates) == 0 {
		// The Service guards against zero candidates (no eligible Variants) before
		// reaching here, but defend in depth: a Match with no Candidates is not a
		// meaningful record and is not persisted.
		return MatchWithCandidates{}, fmt.Errorf("job match: a match requires at least one candidate")
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return MatchWithCandidates{}, fmt.Errorf("job match: begin tx: %w", err)
	}
	defer tx.Rollback() // safe no-op after Commit

	var m Match
	err = tx.QueryRowContext(ctx,
		`INSERT INTO job_offer_matches (job_offer_id) VALUES (?)
		 RETURNING `+matchColumns,
		jobOfferID,
	).Scan(&m.ID, &m.JobOfferID, &m.CreatedAt)
	if err != nil {
		return MatchWithCandidates{}, fmt.Errorf("job match: insert match: %w", err)
	}

	const insertCandidate = `INSERT INTO job_offer_match_candidates (match_id, rank, variant, fit_level, rationale)
		VALUES (?, ?, ?, ?, ?)
		RETURNING ` + candidateColumns

	out := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		var (
			got      Candidate
			fitLevel string
		)
		err := tx.QueryRowContext(ctx, insertCandidate, m.ID, c.Rank, c.Variant, string(c.FitLevel), c.Rationale).
			Scan(&got.ID, &got.MatchID, &got.Rank, &got.Variant, &fitLevel, &got.Rationale, &got.CreatedAt)
		if err != nil {
			return MatchWithCandidates{}, fmt.Errorf("job match: insert candidate: %w", err)
		}
		got.FitLevel = FitLevel(fitLevel)
		out = append(out, got)
	}

	if err := tx.Commit(); err != nil {
		return MatchWithCandidates{}, fmt.Errorf("job match: commit match: %w", err)
	}
	return MatchWithCandidates{Match: m, Candidates: out}, nil
}

// ListByJobOffer returns every Match for a Job Offer with its ranked Candidates
// nested, most recent Match first (candidates in rank order within each). It
// runs two queries rather than an N+1: one for the Match rows, one for every
// Candidate across those Matches, then groups in Go. Older Matches are kept —
// this read never drops them. An empty (non-nil) slice is returned when the Job
// Offer has no Matches yet, so callers serialize a JSON array, not null.
//
// Ordering uses MAX-free per-row created_at DESC with id DESC as a deterministic
// tiebreaker, which matters because SQLite's CURRENT_TIMESTAMP has one-second
// resolution and a test run inserts several Matches within the same second.
func (r *Repo) ListByJobOffer(ctx context.Context, jobOfferID int64) ([]MatchWithCandidates, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+matchColumns+` FROM job_offer_matches
		 WHERE job_offer_id = ? ORDER BY created_at DESC, id DESC`,
		jobOfferID,
	)
	if err != nil {
		return nil, fmt.Errorf("job match: list matches: %w", err)
	}
	matches := []Match{}
	for rows.Next() {
		var m Match
		if err := rows.Scan(&m.ID, &m.JobOfferID, &m.CreatedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("job match: scan match: %w", err)
		}
		matches = append(matches, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("job match: matches rows: %w", err)
	}
	rows.Close()

	if len(matches) == 0 {
		return []MatchWithCandidates{}, nil
	}

	// Fetch every Candidate for these Matches in one query, ordered for stable
	// grouping, then bucket them by match id.
	ids := make([]any, 0, len(matches))
	for _, m := range matches {
		ids = append(ids, m.ID)
	}
	placeholders := strings.Repeat("?,", len(ids))
	placeholders = placeholders[:len(placeholders)-1] // drop trailing comma

	candRows, err := r.db.QueryContext(ctx,
		`SELECT `+candidateColumns+` FROM job_offer_match_candidates
		 WHERE match_id IN (`+placeholders+`) ORDER BY match_id, rank ASC`,
		ids...,
	)
	if err != nil {
		return nil, fmt.Errorf("job match: list candidates: %w", err)
	}
	byMatch := make(map[int64][]Candidate, len(matches))
	for candRows.Next() {
		var (
			c        Candidate
			fitLevel string
		)
		if err := candRows.Scan(&c.ID, &c.MatchID, &c.Rank, &c.Variant, &fitLevel, &c.Rationale, &c.CreatedAt); err != nil {
			candRows.Close()
			return nil, fmt.Errorf("job match: scan candidate: %w", err)
		}
		c.FitLevel = FitLevel(fitLevel)
		byMatch[c.MatchID] = append(byMatch[c.MatchID], c)
	}
	if err := candRows.Err(); err != nil {
		return nil, fmt.Errorf("job match: candidate rows: %w", err)
	}
	candRows.Close()

	// Assemble in Match display order (newest first), defaulting to an empty
	// slice so a Match with no Candidates serializes as [] not null.
	out := make([]MatchWithCandidates, 0, len(matches))
	for _, m := range matches {
		cands := byMatch[m.ID]
		if cands == nil {
			cands = []Candidate{}
		}
		out = append(out, MatchWithCandidates{Match: m, Candidates: cands})
	}
	return out, nil
}
