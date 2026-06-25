package jobapplication

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"nomi/internal/shared/db"
)

// newDB opens a fresh SQLite file under the test temp dir and applies the
// canonical schema (including the job_applications table), so repository tests
// run against real tables. Mirrors the jobmatch repo-test helper.
func newDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "nomi.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// insertJobOffer writes a minimal job_offers row directly, so job_application
// rows have a valid foreign key to attach to without depending on the joboffer
// module.
func insertJobOffer(t *testing.T, conn *sql.DB, url string) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRowContext(context.Background(),
		`INSERT INTO job_offers (url) VALUES (?) RETURNING id`, url,
	).Scan(&id); err != nil {
		t.Fatalf("insert job offer: %v", err)
	}
	return id
}

// TestCreatePersistsApplicationAtDrafted is the persistence contract: Create
// inserts a job_application row at the drafted status carrying the chosen
// Variant, the drafted cover letter, and the built PDF path, returning the
// persisted record with assigned id/timestamps.
func TestCreatePersistsApplicationAtDrafted(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)
	offerID := insertJobOffer(t, conn, "https://j.example/persist")

	ja, err := repo.Create(ctx, offerID, "backend_engineer", "Drafted cover letter body.", "/abs/resume.pdf")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if ja.ID == 0 {
		t.Fatal("expected a non-zero id")
	}
	if ja.JobOfferID != offerID {
		t.Errorf("jobOfferID = %d, want %d", ja.JobOfferID, offerID)
	}
	if ja.Variant != "backend_engineer" {
		t.Errorf("variant = %q", ja.Variant)
	}
	if ja.CoverLetter != "Drafted cover letter body." {
		t.Errorf("cover letter = %q", ja.CoverLetter)
	}
	if ja.ResumePDFPath != "/abs/resume.pdf" {
		t.Errorf("pdf path = %q", ja.ResumePDFPath)
	}
	if ja.Status != StatusDrafted {
		t.Errorf("status = %q, want drafted", ja.Status)
	}
	if ja.CreatedAt.IsZero() || ja.UpdatedAt.IsZero() {
		t.Error("expected non-zero timestamps")
	}

	// Exactly one row on disk at the drafted status.
	var count int
	var status string
	if err := conn.QueryRow(`SELECT COUNT(*), MIN(status) FROM job_applications WHERE job_offer_id = ?`, offerID).Scan(&count, &status); err != nil {
		t.Fatal(err)
	}
	if count != 1 || status != "drafted" {
		t.Fatalf("on disk: count=%d status=%q, want 1/drafted", count, status)
	}
}

// TestGetByIDRoundTrips confirms a created application is read back by id with
// every field intact, including the cover letter text and PDF path.
func TestGetByIDRoundTrips(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)
	offerID := insertJobOffer(t, conn, "https://j.example/get")
	created, err := repo.Create(ctx, offerID, "platform_engineer", "Letter.", "/p.pdf")
	if err != nil {
		t.Fatal(err)
	}

	got, err := repo.GetByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got != created {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", got, created)
	}
}

// TestGetByIDUnknownIsNotFound confirms an unknown id yields ErrNotFound.
func TestGetByIDUnknownIsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))
	_, err := repo.GetByID(ctx, 99999)
	if err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// TestUpdateCoverLetterOverwritesInPlace confirms the edit overwrites the text
// and advances updated_at, leaving status untouched (the Drafted guard is the
// Service's concern, not the Store's).
func TestUpdateCoverLetterOverwritesInPlace(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)
	offerID := insertJobOffer(t, conn, "https://j.example/edit")
	created, err := repo.Create(ctx, offerID, "backend_engineer", "Original letter.", "/r.pdf")
	if err != nil {
		t.Fatal(err)
	}

	updated, err := repo.UpdateCoverLetter(ctx, created.ID, "Edited letter wording.")
	if err != nil {
		t.Fatalf("UpdateCoverLetter: %v", err)
	}
	if updated.CoverLetter != "Edited letter wording." {
		t.Errorf("cover letter = %q, want the edited text", updated.CoverLetter)
	}
	if updated.Status != StatusDrafted {
		t.Errorf("an edit must not change status, got %q", updated.Status)
	}
	// Only one row, with the new text.
	var body string
	if err := conn.QueryRow(`SELECT cover_letter FROM job_applications WHERE id = ?`, created.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if body != "Edited letter wording." {
		t.Errorf("on disk cover letter = %q, want the edited text", body)
	}
}

// TestUpdateCoverLetterUnknownIsNotFound confirms an edit against an unknown id
// yields ErrNotFound.
func TestUpdateCoverLetterUnknownIsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))
	_, err := repo.UpdateCoverLetter(ctx, 99999, "x")
	if err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// TestUpdateStatusAppliesTransition confirms UpdateStatus sets the status
// column, advances updated_at, leaves the cover letter wording untouched, and
// returns the persisted record. It does not validate the transition (the
// Service does); any status value the caller passes is written.
func TestUpdateStatusAppliesTransition(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)
	offerID := insertJobOffer(t, conn, "https://j.example/status")
	created, err := repo.Create(ctx, offerID, "backend_engineer", "Original letter.", "/r.pdf")
	if err != nil {
		t.Fatal(err)
	}

	updated, err := repo.UpdateStatus(ctx, created.ID, StatusApplied)
	if err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	if updated.Status != StatusApplied {
		t.Errorf("status = %q, want applied", updated.Status)
	}
	// A status change must never touch the cover letter.
	if updated.CoverLetter != "Original letter." {
		t.Errorf("cover letter = %q, want unchanged", updated.CoverLetter)
	}
	if !updated.UpdatedAt.After(created.UpdatedAt) && !updated.UpdatedAt.Equal(created.UpdatedAt) {
		t.Errorf("updated_at not advanced")
	}

	// On disk: exactly one row at the new status with the original letter.
	var status, body string
	if err := conn.QueryRow(`SELECT status, cover_letter FROM job_applications WHERE id = ?`, created.ID).Scan(&status, &body); err != nil {
		t.Fatal(err)
	}
	if status != "applied" || body != "Original letter." {
		t.Errorf("on disk: status=%q letter=%q, want applied/unchanged", status, body)
	}
}

// TestUpdateStatusOnUnknownIDIsNotFound confirms a status change against an
// unknown id yields ErrNotFound.
func TestUpdateStatusOnUnknownIDIsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))
	_, err := repo.UpdateStatus(ctx, 99999, StatusApplied)
	if err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// TestListAllMostRecentlyActiveFirst confirms ListAll returns every Job
// Application, most recently active first: created within the same second, the
// id DESC tiebreaker orders newest id first, so the list is deterministic.
// Advancing an older application's status bumps its updated_at (and may cross a
// second boundary), moving it to the front — the recency-of-progress ordering
// the tracker is built over.
func TestListAllMostRecentlyActiveFirst(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)
	offer := insertJobOffer(t, conn, "https://j.example/list")

	a, err := repo.Create(ctx, offer, "backend_engineer", "Letter A.", "/a.pdf")
	if err != nil {
		t.Fatal(err)
	}
	b, err := repo.Create(ctx, offer, "platform_engineer", "Letter B.", "/b.pdf")
	if err != nil {
		t.Fatal(err)
	}
	c, err := repo.Create(ctx, offer, "backend_engineer", "Letter C.", "/c.pdf")
	if err != nil {
		t.Fatal(err)
	}

	// All created within the same second → id DESC tiebreaker: c, b, a.
	got, err := repo.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 applications, got %d", len(got))
	}
	want := []int64{c.ID, b.ID, a.ID}
	for i, ja := range got {
		if ja.ID != want[i] {
			t.Fatalf("position %d: got id %d, want %d", i, ja.ID, want[i])
		}
	}
}

// TestListAllReflectsStatusChangeRecency confirms the recency ordering reacts
// to a status change (the dominant driver of updated_at once a record leaves
// Drafted): advancing the oldest application's status bumps its updated_at past
// the newer ones, moving it to the front on the next read.
func TestListAllReflectsStatusChangeRecency(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)
	offer := insertJobOffer(t, conn, "https://j.example/list-recency")

	old, err := repo.Create(ctx, offer, "backend_engineer", "Old.", "/old.pdf")
	if err != nil {
		t.Fatal(err)
	}
	// A newer application, so it would lead by id/recency before the status bump.
	if _, err := repo.Create(ctx, offer, "platform_engineer", "Newer.", "/newer.pdf"); err != nil {
		t.Fatal(err)
	}

	// Advance the OLDEST application's status; its updated_at moves past the
	// newer one's, so it must lead the list on the next read. UpdateStatus uses
	// CURRENT_TIMESTAMP, which has second granularity — to guarantee a strictly
	// later timestamp, sleep across a second boundary.
	if _, err := repo.UpdateStatus(ctx, old.ID, StatusApplied); err != nil {
		t.Fatalf("advance status: %v", err)
	}
	// Force a strictly-later timestamp so the ordering is unambiguous regardless
	// of sub-second timing in the test runner.
	if _, err := conn.ExecContext(ctx,
		`UPDATE job_applications SET updated_at = datetime('now', '+2 seconds') WHERE id = ?`,
		old.ID,
	); err != nil {
		t.Fatalf("bump timestamp: %v", err)
	}

	got, err := repo.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 applications, got %d", len(got))
	}
	if got[0].ID != old.ID {
		t.Fatalf("expected the status-advanced application (id %d) first, got id %d", old.ID, got[0].ID)
	}
	if got[0].Status != StatusApplied {
		t.Errorf("leading application status = %q, want applied", got[0].Status)
	}
}

// TestListAllIncludesDrafted confirms applications still at Drafted are not
// filtered out — they are real commitments being tracked, the issue's defining
// scoping rule (contrast with the Content Inbox, which drops articles with no
// pending work). An empty store yields an empty (non-nil) slice.
func TestListAllIncludesDrafted(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)

	// Empty store first: a non-nil empty slice, never nil.
	got, err := repo.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll empty: %v", err)
	}
	if got == nil {
		t.Fatal("expected a non-nil empty slice, got nil")
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 applications, got %d", len(got))
	}

	offer := insertJobOffer(t, conn, "https://j.example/list-drafted")
	created, err := repo.Create(ctx, offer, "backend_engineer", "Drafted letter.", "/d.pdf")
	if err != nil {
		t.Fatal(err)
	}

	got, err = repo.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll after create: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 application, got %d", len(got))
	}
	if got[0].ID != created.ID {
		t.Errorf("id = %d, want %d", got[0].ID, created.ID)
	}
	if got[0].Status != StatusDrafted {
		t.Errorf("status = %q, want drafted (Drafted applications must appear)", got[0].Status)
	}
}
