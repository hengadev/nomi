package suggestion

import "database/sql"

// Module wires the suggestion repository and exposes the Store interface other
// modules consume.
type Module struct {
	repo *Repo
}

// New constructs the suggestion module over an already-migrated database.
func New(db *sql.DB) *Module {
	return &Module{repo: NewRepo(db)}
}

// Store returns the persistence interface used by the generation orchestrator
// (writes) and the query/view layer (reads).
func (m *Module) Store() Store { return m.repo }
