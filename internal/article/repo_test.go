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

// TestUpsertSourceStoredAndImmutable is the source-label contract from
// docs/issues/002-article-source-label.md. Source is set at creation and never
// changed: an Upsert with Source "rss" stores "rss"; a second Upsert for the
// same URL with a different Source returns the original "rss" unchanged (first
// write wins, exactly like content); and the reader surfaces the stored value.
func TestUpsertSourceStoredAndImmutable(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))

	rss, err := repo.Upsert(ctx, UpsertInput{
		URL: "https://blog.example.com/a", Title: "A", Content: "body", Source: SourceRSS,
	})
	if err != nil {
		t.Fatalf("rss Upsert: %v", err)
	}
	if rss.Source != SourceRSS {
		t.Fatalf("first Upsert: want source %q, got %q", SourceRSS, rss.Source)
	}

	// A second Upsert for the same URL must not overwrite the source (nor
	// anything else) — first write wins.
	second, err := repo.Upsert(ctx, UpsertInput{
		URL: "https://blog.example.com/a", Title: "IGNORED", Content: "ignored", Source: SourceManual,
	})
	if err != nil {
		t.Fatalf("second Upsert: %v", err)
	}
	if second.ID != rss.ID {
		t.Fatalf("dedup: expected same ID %d, got %d", rss.ID, second.ID)
	}
	if second.Source != SourceRSS {
		t.Fatalf("source should be immutable (%q), got %q", SourceRSS, second.Source)
	}

	// The reader surfaces the stored source by both lookup paths.
	if byID, err := repo.GetByID(ctx, rss.ID); err != nil || byID.Source != SourceRSS {
		t.Fatalf("GetByID source: got %q err %v", byID.Source, err)
	}
	if byURL, err := repo.GetByURL(ctx, rss.URL); err != nil || byURL.Source != SourceRSS {
		t.Fatalf("GetByURL source: got %q err %v", byURL.Source, err)
	}
}

// TestUpsertSourceDefaultsToManual covers the manual creation path: when the
// caller omits Source (the zero value), the article is stored as "manual".
// This is how the existing manual paste path and the generation orchestrator
// behave, with no caller change required.
func TestUpsertSourceDefaultsToManual(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))

	manual, err := repo.Upsert(ctx, UpsertInput{
		URL: "https://blog.example.com/m", Title: "M", Content: "body",
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if manual.Source != SourceManual {
		t.Fatalf("want default source %q, got %q", SourceManual, manual.Source)
	}
}

// TestSourceColumnDefaultIsManual asserts the schema's column DEFAULT is itself
// "manual", so a row inserted without referencing the source column at all (as
// an older binary would have done) lands as manual rather than NULL or empty.
// This is what makes the migration safe for any pre-existing write path.
func TestSourceColumnDefaultIsManual(t *testing.T) {
	ctx := context.Background()
	dbConn := newDB(t)

	res, err := dbConn.ExecContext(ctx,
		`INSERT INTO articles (url, title, content) VALUES (?, ?, ?)`,
		"https://blog.example.com/d", "D", "body",
	)
	if err != nil {
		t.Fatalf("insert without source column: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}

	var source string
	if err := dbConn.QueryRowContext(ctx,
		`SELECT source FROM articles WHERE id = ?`, id,
	).Scan(&source); err != nil {
		t.Fatalf("select source: %v", err)
	}
	if source != SourceManual {
		t.Fatalf("column DEFAULT: want %q, got %q", SourceManual, source)
	}
}
