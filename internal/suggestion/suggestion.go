// Package suggestion owns Post Suggestion records and their Approval status.
//
// A Post Suggestion is one candidate post for one Social Platform, produced by
// a Content Generation Request — always a single post, never a thread. The body
// is editable in place by the user, and an edit resets Approval back to pending
// (enforced by UpdateText in a single SQL statement, so the rule cannot be
// bypassed).
//
// This package exports a Store interface that the generation orchestrator
// writes through and the query/view layer reads through. The Store exposes the
// write paths (CreateMany for bulk-inserting candidates, UpdateText for editing
// a suggestion's body, SetApproval for recording a review decision) and the read
// path (ListByRequest).
package suggestion

import (
	"context"
	"errors"
	"fmt"
	"time"

	"nomi/internal/shared/platform"
)

// ErrNotFound is returned by Store operations when no suggestion matches the
// given id.
var ErrNotFound = errors.New("suggestion: not found")

// Approval records the user's review decision on a Post Suggestion. It is
// independent per suggestion (approving one never affects another).
type Approval string

const (
	// Pending is the starting state for every generated suggestion. Editing a
	// suggestion's text also resets it back to Pending — approval is a judgment
	// about specific wording, so once the wording changes the prior judgment no
	// longer applies.
	Pending Approval = "pending"
	// Approved means the user accepted this wording as-is. It is the final
	// status this context ever records (publication is out of scope).
	Approved Approval = "approved"
	// Rejected means the user dismissed this candidate.
	Rejected Approval = "rejected"
)

// ParseApproval maps a wire-formatted approval string to an Approval. It is the
// single source of truth for which approval values the API accepts, so the
// handler cannot drift from the domain's enum. An unrecognized value yields a
// descriptive error rather than being stored verbatim.
func ParseApproval(s string) (Approval, error) {
	switch Approval(s) {
	case Pending, Approved, Rejected:
		return Approval(s), nil
	default:
		return "", fmt.Errorf("suggestion: invalid approval %q (want pending, approved, or rejected)", s)
	}
}

// Suggestion is one candidate post for one platform, belonging to one request.
type Suggestion struct {
	ID        int64
	RequestID int64
	Platform  platform.Platform
	Body      string
	Approval  Approval
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Store is the persistence interface other modules depend on.
type Store interface {
	// CreateMany bulk-inserts candidate bodies for one request+platform. Every
	// created row starts in the Pending approval state. It is atomic for the
	// batch: either all bodies are inserted or none.
	CreateMany(ctx context.Context, requestID int64, p platform.Platform, bodies []string) ([]Suggestion, error)

	// UpdateText overwrites the body of the suggestion with the given id and
	// resets its Approval to Pending in the same operation. The reset is enforced
	// here — as a single SQL UPDATE that sets both columns — rather than left to
	// the caller, so the rule that "approval is a judgment about specific
	// wording" cannot be bypassed: after any edit the wording must be re-reviewed
	// regardless of whether it had been Approved or Rejected. It returns the
	// updated suggestion. An unknown id yields ErrNotFound.
	UpdateText(ctx context.Context, id int64, body string) (Suggestion, error)

	// ListByRequest returns all suggestions for one Content Generation Request,
	// oldest first (by id).
	ListByRequest(ctx context.Context, requestID int64) ([]Suggestion, error)

	// SetApproval records the user's review decision on one suggestion. It
	// touches only the approval column (and updated_at) — never the body — and
	// only the one identified suggestion, never its siblings. Approval is
	// independent per suggestion: setting it has no effect on other suggestions
	// for the same Article or Social Platform, and more than one suggestion may
	// share the same Approval at once (there is no exclusivity rule). It returns
	// the updated suggestion. An unknown id yields ErrNotFound.
	SetApproval(ctx context.Context, id int64, approval Approval) (Suggestion, error)
}
