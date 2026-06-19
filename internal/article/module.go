package article

import "database/sql"

// Module wires the article repository and exposes the Reader/Writer interfaces
// other modules consume. It owns no business logic — Upsert's dedup rule lives
// in the Repo.
type Module struct {
	repo *Repo
}

// New constructs the article module over an already-migrated database.
func New(db *sql.DB) *Module {
	return &Module{repo: NewRepo(db)}
}

// Reader returns the lookup interface used by read paths (the query/view layer).
func (m *Module) Reader() Reader { return m.repo }

// Writer returns the Upsert interface used by the generation orchestrator.
func (m *Module) Writer() Writer { return m.repo }
