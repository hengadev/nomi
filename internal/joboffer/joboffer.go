// Package joboffer owns Job Offer records — job postings from external job
// boards, captured into Nomi by the user pasting their source URL.
//
// The package mirrors internal/article's shape: a Reader (GetByID, GetByURL)
// and a Writer whose single operation is Upsert, the find-or-create-by-URL that
// is the dedup point for the whole system. As with Article, the captured fields
// are immutable, and a second Upsert for the same URL returns the original
// record unchanged.
//
// Unlike Article, the Writer's only producer is Job Offer Capture (CONTEXT.md):
// the user supplies just a URL, and the Capture service (service.go) turns that
// URL into the stored fields in two steps — a BrightDataClient fetches the
// posting's raw page text/HTML, then an Extractor parses title/company/location/
// description out of that text via an Ollama structured-output call. A failed
// Capture (fetch OR extract) persists nothing — no row is written, and the
// caller simply retries the URL.
//
// The BrightData fetch is gated behind a real account: the default
// BrightDataClient (brightdata.go) returns a clear "BrightData is not
// configured" error every time, keeping the whole URL-in, structured-Job-Offer-
// out pipeline buildable, wired, and testable today; the real fetch adapter
// (also in brightdata.go) is wired in only when NOMI_BRIGHTDATA_API_KEY is set
// (issue 003). The Extractor always runs against the real Ollama instance.
package joboffer

import (
	"context"
	"errors"
	"time"
)

// JobOffer is one job posting from an external job board, captured into Nomi by
// the user pasting its source URL. Fields are captured at first use and never
// edited thereafter.
type JobOffer struct {
	ID          int64
	URL         string
	Title       string
	Company     string
	Location    string
	Description string
	CreatedAt   time.Time
}

// Reader exposes lookups against stored job offers.
type Reader interface {
	GetByID(ctx context.Context, id int64) (JobOffer, error)
	GetByURL(ctx context.Context, url string) (JobOffer, error)
	// ListAll returns every captured Job Offer, most recently captured first.
	// It is the read the /jobs browse list (issue 007) is built over: unlike the
	// article history (which surfaces only articles that have had a request),
	// every captured Job Offer appears here regardless of whether it has been
	// Matched or pursued — per CONTEXT.md a Job Offer can sit unreviewed
	// indefinitely.
	ListAll(ctx context.Context) ([]JobOffer, error)
}

// Writer exposes the single write operation: a find-or-create by URL.
type Writer interface {
	// Upsert finds a job offer by URL and returns it, or creates it if none
	// exists. Fields are immutable: a second Upsert for the same URL returns the
	// original record unchanged. The Writer's only producer is the Capture
	// service, which calls this only after a successful fetch AND extraction — so
	// in practice Upsert is never reached for a URL whose capture failed.
	Upsert(ctx context.Context, in UpsertInput) (JobOffer, error)
}

// UpsertInput is the argument to Writer.Upsert.
type UpsertInput struct {
	URL         string
	Title       string
	Company     string
	Location    string
	Description string
}

// ErrNotFound is returned by Reader lookups when no job offer matches.
var ErrNotFound = errors.New("job offer: not found")

// CapturedFields is the structured output of the extraction step of Job Offer
// Capture: the title/company/location/description parsed out of a job posting's
// raw page text. It is what an Extractor returns and what the Capture service
// hands to Upsert. The source URL is deliberately not part of this value — it
// is an input to Capture, not a product of it (the user supplied it; neither
// BrightData nor the Extractor produces it).
type CapturedFields struct {
	Title       string
	Company     string
	Location    string
	Description string
}

// BrightDataClient fetches a job posting's raw page text/HTML from its source
// URL via BrightData. It owns only the fetch — NOT the extraction: per
// CONTEXT.md's Flagged ambiguities, turning that raw text into structured fields
// (title/company/location/description) is deliberately an Ollama
// structured-output concern owned by the Capture service, so the extraction is
// resilient to per-site markup changes and independent of which BrightData
// product (generic Web Unlocker vs. a structured per-site scraper) ends up in
// use. A Fetch that errors produces no Job Offer — the service persists nothing
// on any fetch failure, full stop.
//
// The default implementation (brightdata.go's DefaultClient) is the
// not-configured stub inherited from issue 002: its Fetch always fails with
// ErrBrightDataNotConfigured, so a freshly-cloned Nomi builds and runs end to
// end. Issue 003 adds the real adapter (brightdata.go's HTTPClient) wired in
// only when NOMI_BRIGHTDATA_API_KEY is set; the interface shape stays stable
// across that swap.
type BrightDataClient interface {
	// Fetch returns the raw page text/HTML BrightData produced for the URL. The
	// returned string is handed verbatim to the Extractor — it is never
	// interpreted as structured fields by this interface.
	Fetch(ctx context.Context, url string) (string, error)
}

// Extractor turns a job posting's raw page text/HTML into the structured fields
// a Job Offer stores. The sole implementation (ollama.go's HTTPExtractor) does
// this with an Ollama structured-output call — the same JSON-Schema-as-`format`
// mechanism internal/generation and internal/inspiration use — so the extraction
// is the responsibility of a single collaborator the Capture service can inject
// and unit-test with fakes, exactly like the BrightData fetcher.
type Extractor interface {
	Extract(ctx context.Context, rawPage string) (CapturedFields, error)
}
