package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// TestMigrateIsIdempotent applies the schema twice in a row against a fresh
// SQLite file and asserts that neither application errors and that the table
// set is unchanged. This is the acceptance criterion from
// docs/issues/001-project-scaffolding-dev-environment.md: "Running the schema
// application twice in a row ... does not error or duplicate anything", and one
// of the explicit testing decisions in the PRD.
func TestMigrateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "nomi.db")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}

	wantTables := map[string]bool{
		"articles":                    true,
		"content_generation_requests": true,
		"post_suggestions":            true,
	}

	gotFirst := tableNames(t, db)
	for name := range wantTables {
		if !gotFirst[name] {
			t.Errorf("after first migrate: missing table %q; got %v", name, gotFirst)
		}
	}

	// Second application must succeed cleanly. A non-idempotent migration would
	// error trying to CREATE TABLE without IF NOT EXISTS; ours must be a no-op.
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("second Migrate should be a no-op, got error: %v", err)
	}

	gotSecond := tableNames(t, db)
	if len(gotSecond) != len(gotFirst) {
		t.Fatalf("table count changed after second migrate: first=%v second=%v", gotFirst, gotSecond)
	}
	for name := range gotFirst {
		if !gotSecond[name] {
			t.Errorf("table %q disappeared after second migrate", name)
		}
	}
	for name := range gotSecond {
		if !gotFirst[name] {
			t.Errorf("table %q appeared after second migrate", name)
		}
	}

	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

// TestOpenCreatesParentDir ensures a deep, non-existent DB path is created,
// so `go run ./cmd/api` works against a fresh checkout with no manual setup.
func TestOpenCreatesParentDir(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "nested", "dir", "nomi.db")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open with nested path: %v", err)
	}
	defer db.Close()

	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping after nested Open: %v", err)
	}
}

func tableNames(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out[name] = true
	}
	return out
}
