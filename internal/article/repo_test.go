package article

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

// TestUpsertDedupReusesRow is the dedup guarantee the whole history view
// depends on (acceptance criterion from
// docs/issues/002-generate-suggestions-new-article.md). Upserting the same URL
// twice must return the same article ID, must not create a duplicate row, and
// (because content is immutable) must return the original content even when the
// second call passes different content.
func TestUpsertDedupReusesRow(t *testing.T) {
	ctx := context.Background()
	dbConn := newDB(t)
	repo := NewRepo(dbConn)

	first, err := repo.Upsert(ctx, UpsertInput{
		URL: "https://blog.example.com/a", Title: "A", Content: "first body",
	})
	if err != nil {
		t.Fatalf("first Upsert: %v", err)
	}

	second, err := repo.Upsert(ctx, UpsertInput{
		URL: "https://blog.example.com/a", Title: "IGNORED", Content: "different body",
	})
	if err != nil {
		t.Fatalf("second Upsert: %v", err)
	}

	if second.ID != first.ID {
		t.Fatalf("dedup: expected same ID %d, got %d", first.ID, second.ID)
	}
	if second.Content != "first body" {
		t.Fatalf("dedup: content should be immutable (first body), got %q", second.Content)
	}
	if second.Title != "A" {
		t.Fatalf("dedup: title should be immutable (A), got %q", second.Title)
	}

	// Exactly one row for that URL.
	var count int
	if err := dbConn.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM articles WHERE url = ?`, "https://blog.example.com/a",
	).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("dedup: expected 1 row for the URL, got %d", count)
	}

	var totalRows int
	if err := dbConn.QueryRowContext(ctx, `SELECT COUNT(*) FROM articles`).Scan(&totalRows); err != nil {
		t.Fatalf("total count: %v", err)
	}
	if totalRows != 1 {
		t.Fatalf("dedup: expected 1 total article row, got %d", totalRows)
	}
}

// TestUpsertCreatesDistinctRows confirms a different URL produces a distinct
// article — the flip side of dedup.
func TestUpsertCreatesDistinctRows(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))

	a, err := repo.Upsert(ctx, UpsertInput{URL: "https://blog.example.com/a", Content: "a"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := repo.Upsert(ctx, UpsertInput{URL: "https://blog.example.com/b", Content: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatalf("distinct URLs must have distinct IDs, both %d", a.ID)
	}
}

func TestUpsertRequiresURL(t *testing.T) {
	repo := NewRepo(newDB(t))
	if _, err := repo.Upsert(context.Background(), UpsertInput{Content: "x"}); err == nil {
		t.Fatal("expected error upserting with empty URL")
	}
}

func TestGetByIDAndByURL(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))

	created, err := repo.Upsert(ctx, UpsertInput{URL: "https://blog.example.com/a", Title: "T", Content: "C"})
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
