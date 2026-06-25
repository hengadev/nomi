package joboffer

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Service is the job offer module's front door. It runs Job Offer Capture
// (CONTEXT.md) — given a source URL, it asks the BrightDataClient for the raw
// page text, asks the Extractor to parse title/company/location/description out
// of that text via Ollama, then upserts the Job Offer, deduplicated by URL — and
// fronts the read path (GetByID) for the detail endpoint.
//
// The ordering inside Capture is the load-bearing rule: fetch first, then
// extract, and the store (Upsert) only after both succeed. Any failure along
// that chain — the default stub, a BrightData fetch error, or an extraction
// error — therefore persists nothing: the caller gets a clear error wrapping
// the cause and simply retries the URL. The service is the single producer of
// the joboffer Writer; nothing else creates Job Offer rows.
type Service struct {
	brightData BrightDataClient
	extract    Extractor
	offers     Writer
	reader     Reader
}

// NewService wires the service's four collaborators: the fetch adapter, the
// extraction adapter, the Job Offer store (write), and the Job Offer reader. A
// single Repo value can fill the latter two, exactly as the module wires it.
func NewService(brightData BrightDataClient, extract Extractor, offers Writer, reader Reader) *Service {
	return &Service{brightData: brightData, extract: extract, offers: offers, reader: reader}
}

// Capture runs a single Job Offer Capture for the given source URL. On success
// it returns the captured (or reused) Job Offer. On any failure — fetch or
// extraction — it returns an error wrapping the cause and writes nothing: no
// row, ever. A repeated successful Capture of the same URL returns the existing
// record unchanged, exactly like an Article.
func (s *Service) Capture(ctx context.Context, url string) (JobOffer, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return JobOffer{}, errors.New("job offer: capture requires a non-empty URL")
	}

	// Fetch first, extract second, persist third: a fetch or extraction that
	// errors must not write a row. The store (Upsert) is only reached once both
	// the raw page and the parsed fields are in hand.
	rawPage, err := s.brightData.Fetch(ctx, url)
	if err != nil {
		return JobOffer{}, fmt.Errorf("job offer: capture %s: %w", url, err)
	}

	fields, err := s.extract.Extract(ctx, rawPage)
	if err != nil {
		return JobOffer{}, fmt.Errorf("job offer: capture %s: %w", url, err)
	}

	return s.offers.Upsert(ctx, UpsertInput{
		URL:         url,
		Title:       fields.Title,
		Company:     fields.Company,
		Location:    fields.Location,
		Description: fields.Description,
	})
}

// GetByID returns one Job Offer by id, delegating to the Reader. An unknown id
// yields ErrNotFound so the handler can answer 404.
func (s *Service) GetByID(ctx context.Context, id int64) (JobOffer, error) {
	return s.reader.GetByID(ctx, id)
}
