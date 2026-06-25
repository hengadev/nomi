package jobapplication

import (
	"database/sql"

	"nomi/internal/joboffer"
	"nomi/internal/resumevariants"
)

// Module wires the Job Application store, the service, and its collaborators,
// and exposes what the API composition root (main) consumes. It mirrors
// internal/jobmatch: a Store the service orchestrates, built over the database,
// plus the cross-module Readers (job offer + resume-variants), the
// resume-variants Builder (the `make <variant>` shell-out), and the Ollama
// adapter the single cover-letter-drafting call goes through.
type Module struct {
	store   *Repo
	service *Service
}

// New constructs the job application module. It takes the collaborators the
// service orchestrates — the job offer Reader (to load the offer being applied
// to) and the resume-variants Reader (to re-check the chosen Variant's
// exclusion, issue 009), both cross-module seams the module depends on by
// interface, never by internals — plus the resume-variants Builder (to compile
// the chosen Variant's resume PDF), the OllamaClient (the single drafting call),
// and the database that backs the Job Application store.
func New(
	db *sql.DB,
	offers joboffer.Reader,
	variants resumevariants.Reader,
	ollama OllamaClient,
	builder resumevariants.Builder,
) *Module {
	store := NewRepo(db)
	return &Module{
		store:   store,
		service: NewService(store, offers, variants, ollama, builder),
	}
}

// Service returns the orchestrator the create-application, get-application, and
// cover-letter-edit HTTP handlers drive.
func (m *Module) Service() *Service { return m.service }

// Store returns the Job Application persistence interface. The cross-module
// query view (issue 008's Job Application tracker) reads every application
// through it, exactly as the query view reads generation's RequestStore and
// jobmatch's Store — the view depends on the interface, never the module's
// internals.
func (m *Module) Store() Store { return m.store }
