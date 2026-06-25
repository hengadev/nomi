package joboffer

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"nomi/internal/shared/db"
)

// newDB opens a fresh SQLite file under the test temp dir and applies the
// canonical schema, so repository tests run against real tables (per the PRD
// testing decision: tempfile, not :memory:). It closes the connection when the
// test finishes.
func newDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	dbConn, err := db.Open(ctx, filepath.Join(t.TempDir(), "nomi.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { dbConn.Close() })
	return dbConn
}

// TestUpsertDedupReusesRow is the dedup guarantee the Job Offer Capture flow
// depends on (acceptance criterion from
// docs/issues/002-capture-and-view-a-job-offer.md). Upserting the same URL
// twice must return the same job offer ID, must not create a duplicate row, and
// (because fields are immutable) must return the original captured fields even
// when the second call passes different ones.
func TestUpsertDedupReusesRow(t *testing.T) {
	ctx := context.Background()
	dbConn := newDB(t)
	repo := NewRepo(dbConn)

	first, err := repo.Upsert(ctx, UpsertInput{
		URL: "https://jobs.example.com/a", Title: "Senior Backend Engineer",
		Company: "Acme", Location: "Remote", Description: "first body",
	})
	if err != nil {
		t.Fatalf("first Upsert: %v", err)
	}

	second, err := repo.Upsert(ctx, UpsertInput{
		URL: "https://jobs.example.com/a", Title: "IGNORED", Company: "IGNORED",
		Location: "IGNORED", Description: "different body",
	})
	if err != nil {
		t.Fatalf("second Upsert: %v", err)
	}

	if second.ID != first.ID {
		t.Fatalf("dedup: expected same ID %d, got %d", first.ID, second.ID)
	}
	if second.Description != "first body" {
		t.Fatalf("dedup: description should be immutable (first body), got %q", second.Description)
	}
	if second.Title != "Senior Backend Engineer" {
		t.Fatalf("dedup: title should be immutable, got %q", second.Title)
	}
	if second.Company != "Acme" {
		t.Fatalf("dedup: company should be immutable, got %q", second.Company)
	}

	// Exactly one row for that URL.
	var count int
	if err := dbConn.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM job_offers WHERE url = ?`, "https://jobs.example.com/a",
	).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("dedup: expected 1 row for the URL, got %d", count)
	}

	var totalRows int
	if err := dbConn.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_offers`).Scan(&totalRows); err != nil {
		t.Fatalf("total count: %v", err)
	}
	if totalRows != 1 {
		t.Fatalf("dedup: expected 1 total job offer row, got %d", totalRows)
	}
}

// TestUpsertCreatesDistinctRows confirms a different URL produces a distinct
// job offer — the flip side of dedup.
func TestUpsertCreatesDistinctRows(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))

	a, err := repo.Upsert(ctx, UpsertInput{URL: "https://jobs.example.com/a", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := repo.Upsert(ctx, UpsertInput{URL: "https://jobs.example.com/b", Title: "B"})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatalf("distinct URLs must have distinct IDs, both %d", a.ID)
	}
}

func TestUpsertRequiresURL(t *testing.T) {
	repo := NewRepo(newDB(t))
	if _, err := repo.Upsert(context.Background(), UpsertInput{Title: "x"}); err == nil {
		t.Fatal("expected error upserting with empty URL")
	}
}

func TestGetByIDAndByURL(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))

	created, err := repo.Upsert(ctx, UpsertInput{
		URL: "https://jobs.example.com/a", Title: "T", Company: "C",
		Location: "L", Description: "D",
	})
	if err != nil {
		t.Fatal(err)
	}
	if byID, err := repo.GetByID(ctx, created.ID); err != nil || byID.URL != created.URL {
		t.Fatalf("GetByID: got %v err %v", byID, err)
	}
	if byURL, err := repo.GetByURL(ctx, created.URL); err != nil || byURL.ID != created.ID {
		t.Fatalf("GetByURL: got %v err %v", byURL, err)
	}
	if _, err := repo.GetByID(ctx, 99999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetByID missing: want ErrNotFound, got %v", err)
	}
	if _, err := repo.GetByURL(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetByURL missing: want ErrNotFound, got %v", err)
	}
}

// TestListAllNewestFirst is the ordering contract the /jobs browse list (issue
// 007) depends on: every captured Job Offer comes back most recently captured
// first. Created within the same second-level timestamp, the id DESC tiebreaker
// keeps the order deterministic so the list is stable.
func TestListAllNewestFirst(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))

	a, err := repo.Upsert(ctx, UpsertInput{URL: "https://jobs.example.com/a", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := repo.Upsert(ctx, UpsertInput{URL: "https://jobs.example.com/b", Title: "B"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := repo.Upsert(ctx, UpsertInput{URL: "https://jobs.example.com/c", Title: "C"})
	if err != nil {
		t.Fatal(err)
	}

	got, err := repo.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 offers, got %d", len(got))
	}
	// Newest-captured first: C, B, A (reverse insertion order, since ids ascend
	// with insertion and the second-level timestamps tie).
	want := []int64{c.ID, b.ID, a.ID}
	for i, o := range got {
		if o.ID != want[i] {
			t.Fatalf("position %d: got id %d, want %d", i, o.ID, want[i])
		}
	}
}

// TestListAllEmptyReturnsNonNil confirms an empty store yields an empty (non-nil)
// slice, so the handler serializes a JSON array, not null — the same guarantee
// ListByJobOffer gives for Matches.
func TestListAllEmptyReturnsNonNil(t *testing.T) {
	repo := NewRepo(newDB(t))
	got, err := repo.ListAll(context.Background())
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	if got == nil {
		t.Fatal("expected a non-nil empty slice, got nil")
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 offers, got %d", len(got))
	}
}
