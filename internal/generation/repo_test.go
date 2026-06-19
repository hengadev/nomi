package generation

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"nomi/internal/shared/db"
	"nomi/internal/shared/platform"
)

// newDB opens a fresh SQLite file under the test temp dir and applies the
// canonical schema, so the request repository is exercised against real tables
// (per the PRD testing decision: tempfile, not :memory:).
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

// insertArticle writes a minimal article row directly, so request rows have a
// valid foreign key to attach to without depending on the article module.
func insertArticle(t *testing.T, conn *sql.DB, url string) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRowContext(context.Background(),
		`INSERT INTO articles (url, title, content) VALUES (?, '', '') RETURNING id`, url,
	).Scan(&id); err != nil {
		t.Fatalf("insert article: %v", err)
	}
	return id
}

// TestListArticleIDsGroupsByArticle is the dedup guarantee the history view
// depends on (acceptance criterion from docs/issues/006-article-history-list.md):
// an article with several Content Generation Requests — including
// regenerations — must surface exactly once in the list.
func TestListArticleIDsGroupsByArticle(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)

	a := insertArticle(t, conn, "https://blog.example.com/a")
	b := insertArticle(t, conn, "https://blog.example.com/b")
	insertArticle(t, conn, "https://blog.example.com/no-request") // never targeted

	// A gets two requests (the second is a regeneration); B gets one.
	if _, err := repo.Create(ctx, a, []platform.Platform{platform.LinkedIn}); err != nil {
		t.Fatalf("create a#1: %v", err)
	}
	if _, err := repo.Create(ctx, b, []platform.Platform{platform.X}); err != nil {
		t.Fatalf("create b: %v", err)
	}
	if _, err := repo.Create(ctx, a, []platform.Platform{platform.X}); err != nil {
		t.Fatalf("create a#2: %v", err)
	}

	ids, err := repo.ListArticleIDs(ctx)
	if err != nil {
		t.Fatalf("ListArticleIDs: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("expected 2 distinct article ids, got %d (%v)", len(ids), ids)
	}
	// No duplicates: collect into a set.
	seen := map[int64]int{}
	for _, id := range ids {
		seen[id]++
	}
	if seen[a] != 1 {
		t.Errorf("article a appeared %d times, want 1", seen[a])
	}
	if seen[b] != 1 {
		t.Errorf("article b appeared %d times, want 1", seen[b])
	}
}

// TestListArticleIDsOrdersByMostRecentActivity confirms the ordering contract:
// the article whose latest request is newest comes first. The MAX(id) DESC
// tiebreaker is what actually orders rows created within the same second (SQLite
// CURRENT_TIMESTAMP has one-second resolution), so this test inserts requests in
// a known id order and asserts the article touched by the highest id leads.
func TestListArticleIDsOrdersByMostRecentActivity(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)

	a := insertArticle(t, conn, "https://blog.example.com/a")
	b := insertArticle(t, conn, "https://blog.example.com/b")
	c := insertArticle(t, conn, "https://blog.example.com/c")

	// Creation order: a, b, c, then regenerate a. The last request (highest id)
	// targets a, so a must lead the list, followed by c, then b.
	if _, err := repo.Create(ctx, a, []platform.Platform{platform.X}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, b, []platform.Platform{platform.X}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, c, []platform.Platform{platform.X}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, a, []platform.Platform{platform.X}); err != nil {
		t.Fatal(err)
	}

	ids, err := repo.ListArticleIDs(ctx)
	if err != nil {
		t.Fatalf("ListArticleIDs: %v", err)
	}
	want := []int64{a, c, b}
	if len(ids) != len(want) {
		t.Fatalf("expected %d ids, got %d (%v)", len(want), len(ids), ids)
	}
	for i, got := range ids {
		if got != want[i] {
			t.Fatalf("order[%d] = %d, want %d (full order %v, want %v)", i, got, want[i], ids, want)
		}
	}
}

// TestListArticleIDsEmptyWhenNoRequests confirms an empty history yields a
// non-nil empty slice — so the handler serializes [] rather than null, and the
// frontend never has to defend against undefined. An article that exists but has
// no requests must not appear.
func TestListArticleIDsEmptyWhenNoRequests(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)

	insertArticle(t, conn, "https://blog.example.com/orphan") // no request

	ids, err := repo.ListArticleIDs(ctx)
	if err != nil {
		t.Fatalf("ListArticleIDs: %v", err)
	}
	if ids == nil {
		t.Fatal("expected non-nil empty slice, got nil")
	}
	if len(ids) != 0 {
		t.Fatalf("expected 0 ids, got %d (%v)", len(ids), ids)
	}
}
