package joboffer

import "database/sql"

// Module wires the job offer repository, the Capture service, the BrightData
// fetch adapter, and the Ollama extraction adapter, and exposes the
// collaborators the API composition root (main) consumes. It mirrors
// internal/article: a Reader/Writer over the repo, plus the Capture service
// (the Writer's only producer) built from an injected fetcher and extractor.
type Module struct {
	repo    *Repo
	service *Service
}

// New constructs the job offer module over an already-migrated database, a
// BrightData fetcher, and a field extractor. Pass NewDefaultClient() as the
// fetcher until a BrightData account exists — the default stub fails every
// Fetch with a clear "not configured" error, which is the intended behaviour
// for a freshly-cloned Nomi; main swaps in NewHTTPClient(...) once
// NOMI_BRIGHTDATA_API_KEY is set. The extractor is always the real Ollama
// adapter.
func New(db *sql.DB, brightData BrightDataClient, extract Extractor) *Module {
	repo := NewRepo(db)
	// The repo implements both Writer and Reader; the same value is wired into
	// both roles, exactly as the composition root wires the article repo.
	return &Module{
		repo:    repo,
		service: NewService(brightData, extract, repo, repo),
	}
}

// Reader returns the lookup interface used by read paths (the job-offer detail
// endpoint, and later the Match and Job-Application flows).
func (m *Module) Reader() Reader { return m.repo }

// Writer returns the Upsert interface. Today only the module's own Capture
// service uses it; it is exported for later flows (e.g. re-capture) that may
// write a Job Offer directly.
func (m *Module) Writer() Writer { return m.repo }

// Service returns the Capture orchestrator the create-job-offer HTTP handler
// drives, and which also fronts the by-id read for the detail endpoint.
func (m *Module) Service() *Service { return m.service }
