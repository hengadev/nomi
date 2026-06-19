// Package db owns the SQLite connection lifecycle and startup migration.
//
// It opens the database file (creating parent directories as needed), applies
// the embedded schema idempotently on every open, and returns a ready-to-use
// *sql.DB. The schema is intentionally safe to apply repeatedly — startup runs
// it on every process start, including back-to-back restarts.
package db

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no CGO)
)

// schemaSQL is the canonical schema. Embedding it keeps the binary
// self-contained — no external file lookups at startup.
//
//go:embed schema.sql
var schemaSQL string

// Open connects to (or creates) the SQLite database at dbPath, applies the
// schema, and returns a *sql.DB configured for concurrent local use.
//
// The driver is the pure-Go modernc.org/sqlite, so there is no CGO dependency
// and the resulting binary is portable.
func Open(ctx context.Context, dbPath string) (*sql.DB, error) {
	if err := ensureParentDir(dbPath); err != nil {
		return nil, fmt.Errorf("db: prepare directory: %w", err)
	}

	dsn := "file:" + dbPath + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", dbPath, err)
	}

	// SQLite serializes writes, so a single connection pool entry avoids
	// "database is locked" contention for a local single-user tool while still
	// allowing concurrent reads.
	db.SetMaxOpenConns(1)

	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("db: ping %s: %w", dbPath, err)
	}

	if err := Migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Migrate applies the embedded schema. Idempotent by construction — every
// statement is CREATE ... IF NOT EXISTS — so it is safe (and intended) to call
// on every startup.
func Migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("db: apply schema: %w", err)
	}
	return nil
}

func ensureParentDir(dbPath string) error {
	dir := filepath.Dir(dbPath)
	if dir == "" || dir == "." {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return nil
}
