package jobapplication

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Repo is the SQLite implementation of Store.
type Repo struct {
	db *sql.DB
}

// NewRepo builds a Repo over the given database. The job_applications table is
// created by the shared schema migration at startup; the repo assumes it exists.
func NewRepo(db *sql.DB) *Repo {
	return &Repo{db: db}
}

var _ Store = (*Repo)(nil)

// columns is the canonical select list for a job application row, shared by
// every read so the scan order and column list cannot drift apart.
const columns = `id, job_offer_id, variant, cover_letter, resume_pdf_path, status, created_at, updated_at`

// Create inserts a new Job Application row at the Drafted status carrying the
// chosen Variant, the drafted Cover Letter, and the built resume PDF path,
// returning the persisted record with its assigned id/timestamps via RETURNING.
// The status literal mirrors the schema column default; it is the single
// canonical starting state.
func (r *Repo) Create(ctx context.Context, jobOfferID int64, variant, coverLetter, resumePDFPath string) (JobApplication, error) {
	const insertSQL = `INSERT INTO job_applications (job_offer_id, variant, cover_letter, resume_pdf_path, status)
		VALUES (?, ?, ?, ?, 'drafted')
		RETURNING ` + columns
	var (
		ja     JobApplication
		status string
	)
	err := r.db.QueryRowContext(ctx, insertSQL, jobOfferID, variant, coverLetter, resumePDFPath).
		Scan(&ja.ID, &ja.JobOfferID, &ja.Variant, &ja.CoverLetter, &ja.ResumePDFPath, &status, &ja.CreatedAt, &ja.UpdatedAt)
	if err != nil {
		return JobApplication{}, fmt.Errorf("job application: insert: %w", err)
	}
	ja.Status = Status(status)
	return ja, nil
}

// GetByID returns the one Job Application, including its Cover Letter text and
// resume PDF path. An unknown id yields ErrNotFound.
func (r *Repo) GetByID(ctx context.Context, id int64) (JobApplication, error) {
	var (
		ja     JobApplication
		status string
	)
	err := r.db.QueryRowContext(ctx,
		`SELECT `+columns+` FROM job_applications WHERE id = ?`,
		id,
	).Scan(&ja.ID, &ja.JobOfferID, &ja.Variant, &ja.CoverLetter, &ja.ResumePDFPath, &status, &ja.CreatedAt, &ja.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return JobApplication{}, ErrNotFound
		}
		return JobApplication{}, fmt.Errorf("job application: get: %w", err)
	}
	ja.Status = Status(status)
	return ja, nil
}

// ListAll returns every Job Application, most recently active first (ordered
// by updated_at DESC, the timestamp that advances on every status change, and
// while a record is still Drafted on every cover-letter edit), with id DESC as
// the deterministic same-second tiebreaker (newest id first). It is the read
// the Job Application tracker (issue 008) is built over: the cross-offer
// worklist, including applications still at Drafted. Every row is selected
// through the shared columns/scan path, so the field set never drifts from the
// other reads.
func (r *Repo) ListAll(ctx context.Context) ([]JobApplication, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+columns+` FROM job_applications ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("job application: list: %w", err)
	}
	defer rows.Close()

	// make (not var) so an empty store yields a non-nil empty slice and the
	// handler serializes a JSON array rather than null — the same guarantee the
	// other list reads give.
	out := make([]JobApplication, 0)
	for rows.Next() {
		var (
			ja     JobApplication
			status string
		)
		if err := rows.Scan(&ja.ID, &ja.JobOfferID, &ja.Variant, &ja.CoverLetter, &ja.ResumePDFPath, &status, &ja.CreatedAt, &ja.UpdatedAt); err != nil {
			return nil, fmt.Errorf("job application: list scan: %w", err)
		}
		ja.Status = Status(status)
		out = append(out, ja)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("job application: list rows: %w", err)
	}
	return out, nil
}

// UpdateCoverLetter overwrites the Cover Letter text of the identified Job
// Application in place and advances updated_at, returning the updated record.
// It sets only the text (and updated_at); the Status-Drafted guard lives in the
// Service, which loads the record first. An unknown id yields ErrNotFound.
func (r *Repo) UpdateCoverLetter(ctx context.Context, id int64, coverLetter string) (JobApplication, error) {
	var (
		ja     JobApplication
		status string
	)
	err := r.db.QueryRowContext(ctx,
		`UPDATE job_applications
		   SET cover_letter = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ?
		 RETURNING `+columns,
		coverLetter, id,
	).Scan(&ja.ID, &ja.JobOfferID, &ja.Variant, &ja.CoverLetter, &ja.ResumePDFPath, &status, &ja.CreatedAt, &ja.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return JobApplication{}, ErrNotFound
		}
		return JobApplication{}, fmt.Errorf("job application: update cover letter: %w", err)
	}
	ja.Status = Status(status)
	return ja, nil
}

// UpdateStatus applies one forward status transition to the identified Job
// Application, setting status and advancing updated_at, returning the updated
// record. It sets only the status column (and updated_at); the transition rule
// (canTransitionTo) lives in the Service, which loads the record first. An
// unknown id yields ErrNotFound.
func (r *Repo) UpdateStatus(ctx context.Context, id int64, status Status) (JobApplication, error) {
	var (
		ja JobApplication
		st string
	)
	err := r.db.QueryRowContext(ctx,
		`UPDATE job_applications
		   SET status = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ?
		 RETURNING `+columns,
		string(status), id,
	).Scan(&ja.ID, &ja.JobOfferID, &ja.Variant, &ja.CoverLetter, &ja.ResumePDFPath, &st, &ja.CreatedAt, &ja.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return JobApplication{}, ErrNotFound
		}
		return JobApplication{}, fmt.Errorf("job application: update status: %w", err)
	}
	ja.Status = Status(st)
	return ja, nil
}
