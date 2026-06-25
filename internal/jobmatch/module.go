package jobmatch

import (
	"database/sql"

	"nomi/internal/joboffer"
	"nomi/internal/resumevariants"
)

// Module wires the Match store, the Match service, and its collaborators, and
// exposes what the API composition root (main) consumes. It mirrors
// internal/generation: a Store the service orchestrates, built over the
// database, plus the cross-module Readers (job offer + resume-variants) and the
// Ollama adapter the single ranking call goes through.
type Module struct {
	store   *Repo
	service *Service
}

// New constructs the job match module. It takes the collaborators the service
// orchestrates — the job offer Reader (to load the offer being matched) and the
// resume-variants Reader (to load the Variants ranked), both cross-module seams
// the module depends on by interface, never by internals — plus the OllamaClient
// (the single ranking call) and the database that backs the Match store.
func New(db *sql.DB, offers joboffer.Reader, variants resumevariants.Reader, ollama OllamaClient) *Module {
	store := NewRepo(db)
	return &Module{
		store:   store,
		service: NewService(store, offers, variants, ollama),
	}
}

// Service returns the Match orchestrator the create-match HTTP handler drives,
// and which also fronts the list-matches read for the matches-list endpoint.
func (m *Module) Service() *Service { return m.service }

// Store returns the Match persistence interface. The cross-module query view
// (issue 007's /jobs browse list) reads each offer's most recent Match through
// it, exactly as the query view reads generation's RequestStore — the view
// depends on the interface, never the module's internals.
func (m *Module) Store() Store { return m.store }
