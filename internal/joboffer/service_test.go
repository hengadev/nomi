package joboffer

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// --- Fakes ----------------------------------------------------------------

// fakeStore is an in-memory joboffer store (Writer + Reader) that mirrors the
// real Repo's dedup-by-URL semantics, so the service test can assert the
// orchestrator upserts exactly once and reuses the id for a repeated URL.
type fakeStore struct {
	mu      sync.Mutex
	nextID  int64
	byURL   map[string]JobOffer
	upserts []UpsertInput
}

func newFakeStore() *fakeStore {
	return &fakeStore{byURL: map[string]JobOffer{}, nextID: 1}
}

func (f *fakeStore) Upsert(_ context.Context, in UpsertInput) (JobOffer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upserts = append(f.upserts, in)
	if in.URL == "" {
		return JobOffer{}, errors.New("job offer: upsert requires a non-empty URL")
	}
	if o, ok := f.byURL[in.URL]; ok {
		return o, nil // existing row wins, exactly like the real Repo
	}
	o := JobOffer{
		ID: f.nextID, URL: in.URL, Title: in.Title, Company: in.Company,
		Location: in.Location, Description: in.Description,
	}
	f.nextID++
	f.byURL[in.URL] = o
	return o, nil
}

// GetByID / GetByURL satisfy Reader. An unknown id/url yields ErrNotFound, so
// the service's GetByID path can be exercised.
func (f *fakeStore) GetByID(_ context.Context, id int64) (JobOffer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.byURL {
		if o.ID == id {
			return o, nil
		}
	}
	return JobOffer{}, ErrNotFound
}

func (f *fakeStore) GetByURL(_ context.Context, url string) (JobOffer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if o, ok := f.byURL[url]; ok {
		return o, nil
	}
	return JobOffer{}, ErrNotFound
}

// ListAll satisfies Reader. The Capture service tests never read the full set,
// so it simply returns every stored offer in insertion order; the ordering
// contract is the real repo's own concern (see repo_test.go).
func (f *fakeStore) ListAll(_ context.Context) ([]JobOffer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]JobOffer, 0, len(f.byURL))
	for _, o := range f.byURL {
		out = append(out, o)
	}
	return out, nil
}

// fakeFetcher is a deterministic stand-in for the BrightDataClient. By
// default it returns a canned raw page derived from the URL; tests set err to
// drive the fetch-failure path, or override the returned page. Its job is only
// the fetch — the parsed fields come from fakeExtractor, mirroring the real
// fetch/extract split.
type fakeFetcher struct {
	mu       sync.Mutex
	calls    int
	lastURL  string
	page     string
	override bool // when true, return page verbatim
	err      error
}

func (f *fakeFetcher) Fetch(_ context.Context, url string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastURL = url
	if f.err != nil {
		return "", f.err
	}
	if f.override {
		return f.page, nil
	}
	// Default canned raw page, derived from the URL so distinct URLs are distinct.
	return "<html>raw page for " + url + "</html>", nil
}

// fakeExtractor is a deterministic stand-in for the Extractor. By default it
// returns canned fields; tests set err to drive the extraction-failure path, or
// override the returned fields. It also tracks how often it ran so a test can
// prove a fetch failure short-circuited before extraction.
type fakeExtractor struct {
	mu       sync.Mutex
	calls    int
	lastPage string
	fields   CapturedFields
	override bool
	err      error
}

func (e *fakeExtractor) Extract(_ context.Context, rawPage string) (CapturedFields, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	e.lastPage = rawPage
	if e.err != nil {
		return CapturedFields{}, e.err
	}
	if e.override {
		return e.fields, nil
	}
	return CapturedFields{
		Title:       "Senior Backend Engineer",
		Company:     "Acme",
		Location:    "Remote",
		Description: "Build Go services.",
	}, nil
}

// --- Tests ----------------------------------------------------------------

func newServiceFixture(t *testing.T) (*Service, *fakeStore, *fakeFetcher, *fakeExtractor) {
	t.Helper()
	store := newFakeStore()
	fetcher := &fakeFetcher{}
	extract := &fakeExtractor{}
	// The same fake fills both Writer and Reader, exactly as the module wires
	// one Repo value into both roles.
	svc := NewService(fetcher, extract, store, store)
	return svc, store, fetcher, extract
}

// TestCaptureHappyPath verifies the full capture flow: the fetcher is called
// with the URL, the extractor parses the raw page it returned, and on success a
// single job offer is upserted carrying the extracted fields.
func TestCaptureHappyPath(t *testing.T) {
	ctx := context.Background()
	svc, store, fetcher, extract := newServiceFixture(t)

	offer, err := svc.Capture(ctx, "https://jobs.example.com/a")
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}

	if fetcher.lastURL != "https://jobs.example.com/a" {
		t.Errorf("fetcher received url = %q, want the captured url", fetcher.lastURL)
	}
	if extract.calls != 1 {
		t.Fatalf("expected the extractor called once, got %d", extract.calls)
	}
	if extract.lastPage == "" {
		t.Error("expected the extractor to receive the fetched raw page")
	}
	if offer.ID == 0 {
		t.Fatal("expected a non-zero job offer id")
	}
	if len(store.upserts) != 1 {
		t.Fatalf("expected exactly 1 upsert, got %d", len(store.upserts))
	}
	if store.upserts[0].URL != "https://jobs.example.com/a" {
		t.Errorf("upsert URL = %q", store.upserts[0].URL)
	}
	if offer.Title != "Senior Backend Engineer" || offer.Company != "Acme" {
		t.Errorf("extracted fields not stored: %+v", offer)
	}
}

// TestCaptureDedupReusesURL confirms the orchestrator drives persistence through
// the (dedup-by-URL) Writer rather than assuming a fresh row. Two successful
// captures of the same URL reuse the same id and upsert exactly twice (once per
// request), exactly mirroring article's behaviour.
func TestCaptureDedupReusesURL(t *testing.T) {
	ctx := context.Background()
	svc, store, fetcher, extract := newServiceFixture(t)

	first, err := svc.Capture(ctx, "https://jobs.example.com/same")
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Capture(ctx, "https://jobs.example.com/same")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID {
		t.Fatalf("same URL should reuse id: first=%d second=%d", first.ID, second.ID)
	}
	if len(store.upserts) != 2 {
		t.Fatalf("expected the service to call Upsert once per capture (2), got %d", len(store.upserts))
	}
	if fetcher.calls != 2 {
		t.Fatalf("expected the fetcher called once per capture (2), got %d", fetcher.calls)
	}
	if extract.calls != 2 {
		t.Fatalf("expected the extractor called once per capture (2), got %d", extract.calls)
	}
}

// TestCaptureFetchFailurePersistsNothing is the "failed Capture persists
// nothing" acceptance criterion (CONTEXT.md), at the fetch step. When the
// fetcher errors, no row is written, the caller gets a clear error, and the
// extractor is never even reached.
func TestCaptureFetchFailurePersistsNothing(t *testing.T) {
	ctx := context.Background()
	svc, store, fetcher, extract := newServiceFixture(t)
	fetcher.err = errors.New("brightdata: could not unlock page")

	_, err := svc.Capture(ctx, "https://jobs.example.com/x")
	if err == nil {
		t.Fatal("expected the fetch error to surface, got nil")
	}
	if len(store.upserts) != 0 {
		t.Fatalf("a fetch failure must not persist anything, got %d upserts", len(store.upserts))
	}
	if extract.calls != 0 {
		t.Fatalf("a fetch failure must not reach extraction, got %d extractor calls", extract.calls)
	}
}

// TestCaptureExtractionFailurePersistsNothing extends the "persists nothing"
// rule to the extraction step: a fetch that succeeds but an extraction that
// fails still writes nothing, proving capture-first-persist-second holds across
// both steps of the pipeline.
func TestCaptureExtractionFailurePersistsNothing(t *testing.T) {
	ctx := context.Background()
	svc, store, fetcher, extract := newServiceFixture(t)
	extract.err = errors.New("ollama: model returned malformed JSON")

	_, err := svc.Capture(ctx, "https://jobs.example.com/x")
	if err == nil {
		t.Fatal("expected the extraction error to surface, got nil")
	}
	if fetcher.calls != 1 {
		t.Fatalf("expected the fetcher still called (1), got %d", fetcher.calls)
	}
	if len(store.upserts) != 0 {
		t.Fatalf("an extraction failure must not persist anything, got %d upserts", len(store.upserts))
	}
}

// TestCaptureNotConfiguredStubPersistsNothing proves the default stub
// (today's always-failing BrightDataClient) is captured by the same
// "persists nothing" rule, and surfaces the distinguishable sentinel.
func TestCaptureNotConfiguredStubPersistsNothing(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	extract := &fakeExtractor{}
	// The real DefaultClient — the wiring a freshly-cloned Nomi uses today. The
	// extractor is wired but never reached, since Fetch fails first.
	svc := NewService(NewDefaultClient(), extract, store, store)

	_, err := svc.Capture(ctx, "https://jobs.example.com/x")
	if err == nil {
		t.Fatal("expected the not-configured error, got nil")
	}
	if !errors.Is(err, ErrBrightDataNotConfigured) {
		t.Fatalf("expected the error to wrap ErrBrightDataNotConfigured, got %v", err)
	}
	if len(store.upserts) != 0 {
		t.Fatalf("the not-configured stub must not persist anything, got %d upserts", len(store.upserts))
	}
	if extract.calls != 0 {
		t.Fatalf("the not-configured stub must not reach extraction, got %d calls", extract.calls)
	}
}

// TestCaptureRequiresURL guards the url-required rule at the service layer (the
// handler also rejects empty urls), and crucially that neither the fetcher nor
// the extractor is even called for an empty url.
func TestCaptureRequiresURL(t *testing.T) {
	ctx := context.Background()
	svc, store, fetcher, extract := newServiceFixture(t)

	if _, err := svc.Capture(ctx, "   "); err == nil {
		t.Fatal("expected error for empty url")
	}
	if len(store.upserts) != 0 {
		t.Fatal("an empty url must not persist anything")
	}
	if fetcher.calls != 0 {
		t.Fatal("an empty url must not call the fetcher")
	}
	if extract.calls != 0 {
		t.Fatal("an empty url must not call the extractor")
	}
}

// TestGetByIDDelegatesToReader confirms the read-through used by the detail
// endpoint: an existing id returns the offer, an unknown id yields ErrNotFound.
func TestGetByIDDelegatesToReader(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _ := newServiceFixture(t)

	created, err := store.Upsert(ctx, UpsertInput{URL: "https://jobs.example.com/a", Title: "T"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetByID(ctx, created.ID)
	if err != nil || got.URL != created.URL {
		t.Fatalf("GetByID: got %v err %v", got, err)
	}
	if _, err := svc.GetByID(ctx, 99999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: want ErrNotFound, got %v", err)
	}
}
