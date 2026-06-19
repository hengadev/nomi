package suggestion

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"nomi/internal/shared/db"
	"nomi/internal/shared/platform"
)

// openDB opens a fresh tempfile SQLite database with the canonical schema
// applied, for repository tests.
func openDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "nomi.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// seedRequest inserts a throwaway article and request row so suggestions have
// valid foreign keys to attach to, and returns the new request id.
func seedRequest(t *testing.T, conn *sql.DB) int64 {
	t.Helper()
	ctx := context.Background()
	var articleID int64
	if err := conn.QueryRowContext(ctx,
		`INSERT INTO articles (url, title, content) VALUES (?, ?, '') RETURNING id`,
		"https://blog.example.com/seed", "seed",
	).Scan(&articleID); err != nil {
		t.Fatalf("seed article: %v", err)
	}
	var requestID int64
	if err := conn.QueryRowContext(ctx,
		`INSERT INTO content_generation_requests (article_id, platforms) VALUES (?, ?) RETURNING id`,
		articleID, `["linkedin"]`,
	).Scan(&requestID); err != nil {
		t.Fatalf("seed request: %v", err)
	}
	return requestID
}

// TestCreateManyInsertsAllPending verifies the write path established in this
// issue: a bulk insert lands one row per body, every one Pending, with the
// requested platform, in a single atomic batch.
func TestCreateManyInsertsAllPending(t *testing.T) {
	ctx := context.Background()
	conn := openDB(t)
	repo := NewRepo(conn)
	requestID := seedRequest(t, conn)

	bodies := []string{"first take", "second take", "third take"}
	created, err := repo.CreateMany(ctx, requestID, platform.LinkedIn, bodies)
	if err != nil {
		t.Fatalf("CreateMany: %v", err)
	}
	if len(created) != len(bodies) {
		t.Fatalf("expected %d created suggestions, got %d", len(bodies), len(created))
	}

	got, err := repo.ListByRequest(ctx, requestID)
	if err != nil {
		t.Fatalf("ListByRequest: %v", err)
	}
	if len(got) != len(bodies) {
		t.Fatalf("expected %d stored suggestions, got %d", len(bodies), len(got))
	}
	for i, s := range got {
		if s.Approval != Pending {
			t.Errorf("suggestion %d: want approval %q, got %q", i, Pending, s.Approval)
		}
		if s.Platform != platform.LinkedIn {
			t.Errorf("suggestion %d: want platform linkedin, got %q", i, s.Platform)
		}
		if s.RequestID != requestID {
			t.Errorf("suggestion %d: want requestID %d, got %d", i, requestID, s.RequestID)
		}
		if s.Body != bodies[i] {
			t.Errorf("suggestion %d: want body %q, got %q", i, bodies[i], s.Body)
		}
		if s.ID == 0 {
			t.Errorf("suggestion %d: expected non-zero id", i)
		}
	}
}

func TestListByRequestEmpty(t *testing.T) {
	ctx := context.Background()
	conn := openDB(t)
	requestID := seedRequest(t, conn)

	got, err := NewRepo(conn).ListByRequest(ctx, requestID)
	if err != nil {
		t.Fatalf("ListByRequest: %v", err)
	}
	if got == nil {
		t.Fatal("expected non-nil empty slice, got nil")
	}
	if len(got) != 0 {
		t.Fatalf("expected empty slice, got %d rows", len(got))
	}
}

func TestCreateManyEmptyBodiesIsNoop(t *testing.T) {
	ctx := context.Background()
	conn := openDB(t)
	requestID := seedRequest(t, conn)

	created, err := NewRepo(conn).CreateMany(ctx, requestID, platform.X, nil)
	if err != nil {
		t.Fatalf("CreateMany nil bodies: %v", err)
	}
	if len(created) != 0 {
		t.Fatalf("expected no created rows, got %d", len(created))
	}
}

// setApproval sets a suggestion's approval directly against the row, bypassing
// the Store. The approval-status operation now exists as Store.SetApproval, but
// these tests deliberately stand up a non-pending starting state without going
// through the code under test: TestUpdateTextResetsApprovalToPending is proving
// UpdateText's reset behavior, so driving the prior state through Store
// SetApproval would couple the assertion to the very operation it ignores. Raw
// SQL keeps the pre-condition independent of the code under test.
func setApproval(t *testing.T, conn *sql.DB, id int64, approval string) {
	t.Helper()
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx,
		`UPDATE post_suggestions SET approval = ? WHERE id = ?`, approval, id,
	); err != nil {
		t.Fatalf("set approval: %v", err)
	}
}

// TestUpdateTextResetsApprovalToPending is the headline rule from CONTEXT.md:
// editing a suggestion's text always resets its Approval to Pending, regardless
// of whether it was previously Approved, Rejected, or already Pending. Approval
// is a judgment about specific wording, so changing the wording voids the prior
// judgment. This is the single most important behavior in the package.
func TestUpdateTextResetsApprovalToPending(t *testing.T) {
	ctx := context.Background()
	for _, prior := range []Approval{Approved, Rejected, Pending} {
		t.Run(string(prior), func(t *testing.T) {
			conn := openDB(t)
			repo := NewRepo(conn)
			requestID := seedRequest(t, conn)

			created, err := repo.CreateMany(ctx, requestID, platform.LinkedIn, []string{"original wording"})
			if err != nil {
				t.Fatalf("CreateMany: %v", err)
			}
			target := created[0]
			setApproval(t, conn, target.ID, string(prior))

			updated, err := repo.UpdateText(ctx, target.ID, "edited wording")
			if err != nil {
				t.Fatalf("UpdateText: %v", err)
			}
			if updated.Approval != Pending {
				t.Errorf("after editing a %q suggestion: want approval %q, got %q", prior, Pending, updated.Approval)
			}
			if updated.Body != "edited wording" {
				t.Errorf("want body %q, got %q", "edited wording", updated.Body)
			}
			if updated.ID != target.ID {
				t.Errorf("want id %d, got %d", target.ID, updated.ID)
			}
		})
	}
}

// TestUpdateTextPersistsBody verifies the new body lands on the row and survives
// a fresh read, that the update is scoped to the one targeted suggestion (its
// sibling is untouched), and that the row's identity columns (platform, request
// id) are preserved.
func TestUpdateTextPersistsBody(t *testing.T) {
	ctx := context.Background()
	conn := openDB(t)
	repo := NewRepo(conn)
	requestID := seedRequest(t, conn)

	created, err := repo.CreateMany(ctx, requestID, platform.X, []string{"one", "two"})
	if err != nil {
		t.Fatalf("CreateMany: %v", err)
	}
	target, sibling := created[0], created[1]

	updated, err := repo.UpdateText(ctx, target.ID, "new body")
	if err != nil {
		t.Fatalf("UpdateText: %v", err)
	}
	if updated.UpdatedAt.IsZero() {
		t.Errorf("expected non-zero updated_at")
	}
	if updated.RequestID != requestID || updated.Platform != platform.X {
		t.Errorf("identity columns changed: requestID=%d platform=%q", updated.RequestID, updated.Platform)
	}

	got, err := repo.ListByRequest(ctx, requestID)
	if err != nil {
		t.Fatalf("ListByRequest: %v", err)
	}
	byID := map[int64]Suggestion{}
	for _, s := range got {
		byID[s.ID] = s
	}
	if byID[target.ID].Body != "new body" {
		t.Errorf("target body not persisted: want %q, got %q", "new body", byID[target.ID].Body)
	}
	if byID[target.ID].Approval != Pending {
		t.Errorf("target approval = %q, want %q", byID[target.ID].Approval, Pending)
	}
	// The sibling row is untouched by the edit.
	if byID[sibling.ID].Body != "two" {
		t.Errorf("sibling body changed: want %q, got %q", "two", byID[sibling.ID].Body)
	}
	if byID[sibling.ID].Approval != Pending {
		t.Errorf("sibling approval = %q, want %q", byID[sibling.ID].Approval, Pending)
	}
}

// TestUpdateTextUnknownID proves an edit against a missing id surfaces the
// not-found sentinel rather than a silent no-op or a generic error.
func TestUpdateTextUnknownID(t *testing.T) {
	ctx := context.Background()
	conn := openDB(t)
	repo := NewRepo(conn)

	_, err := repo.UpdateText(ctx, 99999, "anything")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

// TestParseApproval locks in the single source of truth for which approval
// values the API accepts: the three domain states parse, anything else is
// rejected with a clear error (so a typo from the client never lands as a
// garbage approval value on the row).
func TestParseApproval(t *testing.T) {
	cases := []struct {
		in      string
		want    Approval
		wantErr bool
	}{
		{"pending", Pending, false},
		{"approved", Approved, false},
		{"rejected", Rejected, false},
		{"", "", true},
		{"approve", "", true},
		{"PENDING", "", true},
		{"published", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := ParseApproval(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSetApprovalLeavesBodyUntouched is the headline rule for this issue:
// recording a review decision must never alter the suggestion's wording, no
// matter which approval value is set or what the prior state was. The body is
// absent from SetApproval's SET list, and this test pins that contract so a
// future refactor cannot quietly widen the update.
func TestSetApprovalLeavesBodyUntouched(t *testing.T) {
	ctx := context.Background()
	for _, next := range []Approval{Approved, Rejected, Pending} {
		t.Run(string(next), func(t *testing.T) {
			conn := openDB(t)
			repo := NewRepo(conn)
			requestID := seedRequest(t, conn)

			created, err := repo.CreateMany(ctx, requestID, platform.LinkedIn, []string{"the exact wording"})
			if err != nil {
				t.Fatalf("CreateMany: %v", err)
			}
			target := created[0]

			updated, err := repo.SetApproval(ctx, target.ID, next)
			if err != nil {
				t.Fatalf("SetApproval: %v", err)
			}
			// The returned suggestion carries the original body.
			if updated.Body != "the exact wording" {
				t.Errorf("returned body changed: want %q, got %q", "the exact wording", updated.Body)
			}
			if updated.Approval != next {
				t.Errorf("returned approval = %q, want %q", updated.Approval, next)
			}

			// The body on the row itself is unchanged on a fresh read.
			got, err := repo.ListByRequest(ctx, requestID)
			if err != nil {
				t.Fatalf("ListByRequest: %v", err)
			}
			if len(got) != 1 {
				t.Fatalf("expected 1 suggestion, got %d", len(got))
			}
			if got[0].Body != "the exact wording" {
				t.Errorf("persisted body changed: want %q, got %q", "the exact wording", got[0].Body)
			}
			if got[0].Approval != next {
				t.Errorf("persisted approval = %q, want %q", got[0].Approval, next)
			}
		})
	}
}

// TestSetApprovalDoesNotAffectSiblings proves approval is independent per
// suggestion: setting one suggestion's approval leaves every sibling — even
// siblings for the same platform on the same request — exactly as it was.
func TestSetApprovalDoesNotAffectSiblings(t *testing.T) {
	ctx := context.Background()
	conn := openDB(t)
	repo := NewRepo(conn)
	requestID := seedRequest(t, conn)

	created, err := repo.CreateMany(ctx, requestID, platform.X, []string{"first", "second", "third"})
	if err != nil {
		t.Fatalf("CreateMany: %v", err)
	}
	target := created[0]
	originalBodies := map[int64]string{}
	for _, s := range created {
		originalBodies[s.ID] = s.Body
	}

	if _, err := repo.SetApproval(ctx, target.ID, Approved); err != nil {
		t.Fatalf("SetApproval: %v", err)
	}

	got, err := repo.ListByRequest(ctx, requestID)
	if err != nil {
		t.Fatalf("ListByRequest: %v", err)
	}
	for _, s := range got {
		if s.Body != originalBodies[s.ID] {
			t.Errorf("sibling %d body changed: want %q, got %q", s.ID, originalBodies[s.ID], s.Body)
		}
		if s.ID == target.ID {
			if s.Approval != Approved {
				t.Errorf("target approval = %q, want %q", s.Approval, Approved)
			}
			continue
		}
		// Every sibling stays pending (and its body is verified above).
		if s.Approval != Pending {
			t.Errorf("sibling %d approval = %q, want %q", s.ID, s.Approval, Pending)
		}
	}
}

// TestSetApprovalAllowsMultipleApprovedSamePlatform proves there is no
// exclusivity rule: two suggestions for the same platform on the same article
// can both be approved at once, with no error and no mutual interference.
func TestSetApprovalAllowsMultipleApprovedSamePlatform(t *testing.T) {
	ctx := context.Background()
	conn := openDB(t)
	repo := NewRepo(conn)
	requestID := seedRequest(t, conn)

	created, err := repo.CreateMany(ctx, requestID, platform.LinkedIn, []string{"option a", "option b"})
	if err != nil {
		t.Fatalf("CreateMany: %v", err)
	}

	if _, err := repo.SetApproval(ctx, created[0].ID, Approved); err != nil {
		t.Fatalf("SetApproval first: %v", err)
	}
	// Approving the second one for the same platform must not error and must not
	// flip the first back to pending.
	if _, err := repo.SetApproval(ctx, created[1].ID, Approved); err != nil {
		t.Fatalf("SetApproval second: %v", err)
	}

	got, err := repo.ListByRequest(ctx, requestID)
	if err != nil {
		t.Fatalf("ListByRequest: %v", err)
	}
	approved := 0
	for _, s := range got {
		if s.Approval == Approved {
			approved++
		}
	}
	if approved != 2 {
		t.Fatalf("expected both suggestions approved, got %d", approved)
	}
}

// TestSetApprovalUnknownID proves an approval change against a missing id
// surfaces the not-found sentinel rather than a silent no-op.
func TestSetApprovalUnknownID(t *testing.T) {
	ctx := context.Background()
	conn := openDB(t)
	repo := NewRepo(conn)

	_, err := repo.SetApproval(ctx, 99999, Approved)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}
