// Package jobapplication implements the commitment step of Job Application
// (CONTEXT.md, issue 005): picking one Variant out of a Job Offer Match's
// ranked candidates creates a Job Application — a record separate from its Job
// Offer (per docs/adr/0003-job-offer-and-job-application-are-separate-records.md),
// starting at the Drafted status. Creating it drafts a Cover Letter via one
// Ollama call (given the Job Offer and the chosen Variant's metadata) and builds
// the compiled resume PDF by shelling out to resume-variants' `make <variant>`
// via resumevariants.Builder.
//
// The package mirrors internal/jobmatch's shape: a Service orchestrating one
// action (here, creating a Job Application), its own Store for the persisted
// record, and an OllamaClient adapter that owns the single HTTP call. The
// Builder is the resumevariants package's seam (its Builder interface), injected
// so the orchestration is unit-testable with a fake — exactly as jobmatch
// injects a fake OllamaClient and fake cross-module Readers.
//
// Match never blocks this step based on fit level: any Variant a caller names is
// usable regardless of how it scored (CONTEXT.md — "the user picks whichever
// Variant to proceed with, regardless of its fit level"). The service does not
// consult Match's fit levels at all; it takes only the chosen Variant name. The
// one hard rule this issue re-applies independently of Match (issue 009) is that
// a draft Variant — one whose project carries a non-empty %% status value — must
// never be buildable, even if a caller names it directly, bypassing Match. The
// service re-checks exclusion (via resumevariants.Reader + Variant.Excluded)
// before drafting or building anything, and refuses with a clear error if the
// chosen Variant is excluded, creating nothing — verified independently of
// Match's own filtering.
package jobapplication

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Status is the real-world progress of a Job Application (CONTEXT.md: Job
// Application Status). It starts at Drafted when the Job Application is created,
// moves forward to Applied, then optionally Interviewing, and ends at exactly
// one of Hired, Rejected, or Withdrawn. The legal forward transitions are the
// state machine in CONTEXT.md, encoded in Status.next / canTransitionTo:
//
//	Drafted   → Applied
//	Applied   → Interviewing | Hired | Rejected | Withdrawn
//	Interviewing → Hired | Rejected | Withdrawn
//	Hired | Rejected | Withdrawn → (terminal)
//
// An invalid transition — skipping forward (e.g. Drafted → Interviewing),
// moving backward, or moving out of a terminal status — is rejected by the
// service with ErrInvalidTransition and changes nothing.
type Status string

const (
	// StatusDrafted is the starting state: the Job Application was just created,
	// the cover letter drafted, the resume built. The cover letter is editable
	// only while the record is in this state.
	StatusDrafted Status = "drafted"
	// StatusApplied means the user has actually sent the application; the cover
	// letter is now locked.
	StatusApplied Status = "applied"
	// StatusInterviewing means the employer is in active contact.
	StatusInterviewing Status = "interviewing"
	// StatusHired is one terminal outcome: the employer said yes.
	StatusHired Status = "hired"
	// StatusRejected is a terminal outcome: the employer said no.
	StatusRejected Status = "rejected"
	// StatusWithdrawn is a terminal outcome: the user stopped pursuing it.
	StatusWithdrawn Status = "withdrawn"
)

// coverLetterEditable reports whether the cover letter may still be edited in
// place. Per CONTEXT.md the cover letter is editable only while the Job
// Application is Drafted; once it moves forward (Applied and beyond) the wording
// is locked, and further changes require a new Job Application. This is the
// single status check the edit path performs.
func (s Status) coverLetterEditable() bool { return s == StatusDrafted }

// terminal reports whether s is a terminal Job Application Status (Hired,
// Rejected, or Withdrawn) from which no further transition is possible. A
// terminal record is locked: nothing moves it forward again.
func (s Status) terminal() bool {
	switch s {
	case StatusHired, StatusRejected, StatusWithdrawn:
		return true
	default:
		return false
	}
}

// next returns the statuses a Job Application in status s may legally move to
// next, per the state machine in CONTEXT.md. Drafted may only go to Applied
// (Applied is the one required forward step — Drafted cannot skip to
// Interviewing or a terminal). Applied and Interviewing may each go to any
// terminal directly (not every hire involves a tracked Interviewing step), and
// Interviewing additionally may go to Hired/Rejected/Withdrawn. A terminal
// status returns nil: nothing follows it.
func (s Status) next() []Status {
	switch s {
	case StatusDrafted:
		return []Status{StatusApplied}
	case StatusApplied:
		return []Status{StatusInterviewing, StatusHired, StatusRejected, StatusWithdrawn}
	case StatusInterviewing:
		return []Status{StatusHired, StatusRejected, StatusWithdrawn}
	default: // Hired, Rejected, Withdrawn are terminal.
		return nil
	}
}

// canTransitionTo reports whether moving from s to next is a legal forward
// transition. It is the single authority the service consults before applying a
// status change: any pair not in s.next() (a skip, a backward move, or a move
// out of a terminal status) is refused with ErrInvalidTransition.
func (s Status) canTransitionTo(next Status) bool {
	for _, n := range s.next() {
		if n == next {
			return true
		}
	}
	return false
}

// ParseStatus maps a wire-formatted status string to a Status. It is the single
// source of truth for which status values the status endpoint accepts, so the
// handler cannot drift from the domain's enum (mirrors suggestion.ParseApproval).
// An unrecognized value yields a descriptive error rather than being stored
// verbatim. Note that a *known* status is not necessarily a *legal* transition:
// the transition rule (canTransitionTo) is enforced separately by the service.
func ParseStatus(s string) (Status, error) {
	switch Status(s) {
	case StatusDrafted, StatusApplied, StatusInterviewing, StatusHired, StatusRejected, StatusWithdrawn:
		return Status(s), nil
	default:
		return "", fmt.Errorf("job application: invalid status %q (want drafted, applied, interviewing, hired, rejected, or withdrawn)", s)
	}
}

// JobApplication is the commitment record: a chosen Variant of a Job Offer,
// carrying the drafted Cover Letter, the compiled resume PDF path, and the
// real-world progress Status. Separate from its Job Offer (ADR 0003): a Job
// Offer can exist and be Matched repeatedly without ever having a Job
// Application — Matching is exploration, a Job Application is commitment.
//
// CoverLetter and ResumePDFPath are populated at creation (the drafted letter
// and the built PDF) and CoverLetter is editable in place while Status is
// Drafted. Variant is the resume-variants project name the user chose.
type JobApplication struct {
	ID            int64
	JobOfferID    int64
	Variant       string
	CoverLetter   string
	ResumePDFPath string
	Status        Status
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Store persists Job Application records and reads them back. It is
// jobapplication's own persistence point (the record has no home in any other
// module), mirroring jobmatch's Store. Creation is the one write that sets
// CoverLetter + ResumePDFPath; UpdateCoverLetter is the in-place edit path
// (the Status-Drafted guard is enforced by the Service, which loads the record
// first, not by the Store).
type Store interface {
	// Create inserts a new Job Application row for the Job Offer at the Drafted
	// status, carrying the chosen Variant, the drafted Cover Letter, and the
	// built resume PDF path. It returns the persisted record with its assigned
	// id/timestamps.
	Create(ctx context.Context, jobOfferID int64, variant, coverLetter, resumePDFPath string) (JobApplication, error)

	// GetByID returns the one Job Application, including its Cover Letter text
	// and resume PDF path. An unknown id yields ErrNotFound.
	GetByID(ctx context.Context, id int64) (JobApplication, error)

	// ListAll returns every Job Application, most recently active first. It is
	// the read the Job Application tracker (issue 008) is built over: the
	// cross-offer worklist orders by recency of progress so the application a
	// user just advanced floats to the top, and it includes applications still
	// at Drafted — they are real commitments being tracked, not filtered out.
	// Ordering is by updated_at DESC then id DESC: updated_at advances on every
	// status change (the dominant driver of movement once a record leaves
	// Drafted, since the cover letter then locks) and — while a record is still
	// Drafted — on every cover-letter edit; the id DESC tiebreaker keeps the
	// order deterministic within the same second (newest id first), mirroring
	// the other list reads' newest-first convention.
	ListAll(ctx context.Context) ([]JobApplication, error)

	// UpdateCoverLetter overwrites the Cover Letter text of the identified Job
	// Application in place and advances updated_at — same overwrite-in-place
	// semantics as a Post Suggestion's body edit. It does not enforce the
	// Drafted-only guard (the Service does, by loading first); it only sets the
	// text. An unknown id yields ErrNotFound.
	UpdateCoverLetter(ctx context.Context, id int64, coverLetter string) (JobApplication, error)

	// UpdateStatus applies one forward status transition to the identified Job
	// Application, setting status and advancing updated_at. It does not enforce
	// the transition rule (the Service does, by loading first); it only sets the
	// column. An unknown id yields ErrNotFound.
	UpdateStatus(ctx context.Context, id int64, status Status) (JobApplication, error)
}

// OllamaClient drafts a cover letter in a single call given the Job Offer's
// requirements and the chosen Variant's metadata. Implementations own the prompt
// building and the HTTP call (the sole adapter, ollama.go's HTTPClient, uses an
// Ollama structured-output call so the letter body is extracted deterministically
// — no preamble stripping). The Service does not trust the model output beyond
// requiring a non-empty letter.
type OllamaClient interface {
	DraftCoverLetter(ctx context.Context, offer JobOfferInput, variant VariantInput) (string, error)
}

// JobOfferInput is the Job Offer's requirements handed to the model — the
// captured fields that define what the role asks for. Built from a
// joboffer.JobOffer by the Service, so the OllamaClient stays decoupled from the
// joboffer package's internals (mirrors jobmatch's JobOfferInput).
type JobOfferInput struct {
	Title       string
	Company     string
	Location    string
	Description string
}

// VariantInput is the chosen Variant's metadata handed to the model: the name
// plus the stack/signals/summary the cover letter should be grounded in. Built
// from a resumevariants.Variant by the Service, so the OllamaClient depends on
// this shape rather than the resumevariants package's internals. A draft Variant
// never reaches here — the Service re-checks exclusion (issue 009) before
// building inputs.
type VariantInput struct {
	Name    string
	Stack   []string
	Signals []string
	Summary string
}

// Domain errors. The Handler maps each to a distinct HTTP status so callers can
// react: ErrNotFound (404), ErrUnknownVariant / ErrVariantExcluded (400 — the
// requested variant is not a valid, buildable choice), ErrCoverLetterLocked /
// ErrInvalidTransition (409 — the operation conflicts with the record's state).
var (
	// ErrNotFound is returned by Store lookups and Service reads when no Job
	// Application matches the given id.
	ErrNotFound = errors.New("job application: not found")

	// ErrUnknownVariant is returned by Create when the named Variant is not in
	// the resume-variants catalogue. The service refuses and creates nothing.
	ErrUnknownVariant = errors.New("job application: unknown variant")

	// ErrVariantExcluded is returned by Create when the named Variant is a draft
	// (its project carries a non-empty %% status value) — issue 009's
	// independent re-check. The service refuses and creates nothing, with no
	// draft attempted and no PDF build, even if a caller names the Variant
	// directly and bypasses Match.
	ErrVariantExcluded = errors.New("job application: variant is a draft and cannot be built")

	// ErrCoverLetterLocked is returned by EditCoverLetter when the Job
	// Application's status has moved past Drafted: the cover letter wording is
	// locked, and further changes require a new Job Application.
	ErrCoverLetterLocked = errors.New("job application: cover letter is locked once status leaves drafted")

	// ErrInvalidTransition is returned by UpdateStatus when the requested status
	// is not a legal forward transition from the record's current status: a skip
	// (e.g. Drafted → Interviewing, which must go through Applied), a backward
	// move, or any move out of a terminal status (Hired/Rejected/Withdrawn). The
	// record's status and cover letter are left unchanged.
	ErrInvalidTransition = errors.New("job application: status transition is not allowed")
)
