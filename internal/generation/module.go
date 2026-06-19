package generation

import (
	"database/sql"

	"nomi/internal/article"
	"nomi/internal/suggestion"
)

// Module wires the generation service and its request repository, and exposes
// the collaborators the API composition root (main) and the query/view layer
// need.
type Module struct {
	repo    *Repo
	service *Service
}

// New constructs the generation module. It takes the collaborators the service
// orchestrates — the article Writer (for upserting a new article) and Reader
// (for validating an existing article by ID during regeneration), the
// suggestion Store (for persisting candidates), and the OllamaClient (for
// generating them) — plus the database that backs the request repository.
func New(db *sql.DB, articles article.Writer, reader article.Reader, store suggestion.Store, ollama OllamaClient) *Module {
	repo := NewRepo(db)
	return &Module{
		repo:    repo,
		service: NewService(repo, articles, reader, store, ollama),
	}
}

// Service returns the orchestrator used by the create-request HTTP handler.
func (m *Module) Service() *Service { return m.service }

// RequestReader returns the request persistence interface used by the
// query/view layer to build article detail and history reads.
func (m *Module) RequestReader() RequestStore { return m.repo }
