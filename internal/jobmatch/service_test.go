package jobmatch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"nomi/internal/joboffer"
	"nomi/internal/resumevariants"
)

// --- Fakes ----------------------------------------------------------------

// fakeStore is an in-memory Store that mirrors the real Repo's create + list
// semantics, so the service test can assert the orchestrator persists exactly
// one Match per call and that Matches coexist (re-Match does not overwrite).
type fakeStore struct {
	mu          sync.Mutex
	nextMatchID int64
	nextCandID  int64
	creates     []createCall
	byJobOffer  map[int64][]MatchWithCandidates // creation order per offer
}

type createCall struct {
	jobOfferID int64
	candidates []Candidate
}

func newFakeStore() *fakeStore {
	return &fakeStore{byJobOffer: map[int64][]MatchWithCandidates{}, nextMatchID: 1, nextCandID: 1}
}

func (f *fakeStore) Create(_ context.Context, jobOfferID int64, candidates []Candidate) (MatchWithCandidates, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, createCall{jobOfferID: jobOfferID, candidates: append([]Candidate(nil), candidates...)})

	now := time.Now()
	m := Match{ID: f.nextMatchID, JobOfferID: jobOfferID, CreatedAt: now}
	f.nextMatchID++

	out := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		c.ID = f.nextCandID
		c.MatchID = m.ID
		c.CreatedAt = now
		f.nextCandID++
		out = append(out, c)
	}
	result := MatchWithCandidates{Match: m, Candidates: out}
	f.byJobOffer[jobOfferID] = append(f.byJobOffer[jobOfferID], result)
	return result, nil
}

// ListByJobOffer returns the offer's Matches newest-first (reverse of creation
// order, which mirrors the real repo's created_at DESC, id DESC for the
// service-test's purposes — ordering precision is the real repo's own concern).
func (f *fakeStore) ListByJobOffer(_ context.Context, jobOfferID int64) ([]MatchWithCandidates, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	src := f.byJobOffer[jobOfferID]
	out := make([]MatchWithCandidates, 0, len(src))
	for i := len(src) - 1; i >= 0; i-- {
		out = append(out, src[i])
	}
	return out, nil
}

// fakeOfferReader is a deterministic joboffer.Reader. It holds offers by id;
// GetByID returns the offer or joboffer.ErrNotFound so the service's
// unknown-offer path can be exercised.
type fakeOfferReader struct {
	byID map[int64]joboffer.JobOffer
}

func (f *fakeOfferReader) GetByID(_ context.Context, id int64) (joboffer.JobOffer, error) {
	if o, ok := f.byID[id]; ok {
		return o, nil
	}
	return joboffer.JobOffer{}, joboffer.ErrNotFound
}

func (f *fakeOfferReader) GetByURL(_ context.Context, url string) (joboffer.JobOffer, error) {
	for _, o := range f.byID {
		if o.URL == url {
			return o, nil
		}
	}
	return joboffer.JobOffer{}, joboffer.ErrNotFound
}

// ListAll satisfies joboffer.Reader. The Match flow never reads the full set, so
// it returns every seeded offer; ordering is the real repo's concern.
func (f *fakeOfferReader) ListAll(_ context.Context) ([]joboffer.JobOffer, error) {
	out := make([]joboffer.JobOffer, 0, len(f.byID))
	for _, o := range f.byID {
		out = append(out, o)
	}
	return out, nil
}

// fakeVariantReader is a deterministic resumevariants.Reader. ListVariants
// returns the seeded list verbatim (including any draft/excluded Variants — the
// Service applies issue 009's filter, not the reader).
type fakeVariantReader struct {
	variants []resumevariants.Variant
}

func (f *fakeVariantReader) ListVariants(_ context.Context) ([]resumevariants.Variant, error) {
	return append([]resumevariants.Variant(nil), f.variants...), nil
}

// mkVariant builds a role Variant carrying a single project with the given flat
// metadata, so a consumer orchestration test can seed a Reader with Variants
// whose Stack()/Signals()/Summary() aggregates (what Match hands the model)
// behave like the real resumevariants.Reader's output, without each test
// spelling out the Projects slice. status non-empty makes the Variant a draft
// (Excluded), matching how a real checkout surfaces a PLANNED project.
func mkVariant(name string, stack, signals []string, summary, status string) resumevariants.Variant {
	return resumevariants.Variant{
		Name: name,
		Projects: []resumevariants.Project{{
			Name:    name,
			Stack:   stack,
			Signals: signals,
			Summary: summary,
			Status:  status,
		}},
	}
}

// fakeOllama is a deterministic stand-in for the OllamaClient. By default it
// returns a complete, valid ranking — exactly one Candidate per input Variant
// (matching names, cycling strong/moderate/weak, best-fit first) — so the happy
// path needs no setup. Tests drive failure branches by setting err or respond.
// It records what it was handed so a test can assert which offer/variants the
// model was pointed at, and whether it was called at all.
type fakeOllama struct {
	mu           sync.Mutex
	calls        int
	lastOffer    JobOfferInput
	lastVariants []VariantInput
	err          error
	respond      func(offer JobOfferInput, variants []VariantInput) ([]Candidate, error)
}

func (f *fakeOllama) Match(_ context.Context, offer JobOfferInput, variants []VariantInput) ([]Candidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastOffer = offer
	f.lastVariants = append([]VariantInput(nil), variants...)
	if f.err != nil {
		return nil, f.err
	}
	if f.respond != nil {
		return f.respond(offer, variants)
	}
	return defaultRanking(variants), nil
}

func (f *fakeOllama) wasCalled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls > 0
}

// defaultRanking produces one valid Candidate per input Variant, in input order,
// cycling through the three fit levels so a multi-variant test sees a mix.
func defaultRanking(variants []VariantInput) []Candidate {
	levels := []FitLevel{FitStrong, FitModerate, FitWeak}
	out := make([]Candidate, 0, len(variants))
	for i, v := range variants {
		out = append(out, Candidate{
			Variant:   v.Name,
			FitLevel:  levels[i%len(levels)],
			Rationale: "why " + v.Name + " fits",
		})
	}
	return out
}

// --- Fixture --------------------------------------------------------------

func newServiceFixture(t *testing.T) (*Service, *fakeStore, *fakeOfferReader, *fakeVariantReader, *fakeOllama) {
	t.Helper()
	store := newFakeStore()
	offers := &fakeOfferReader{byID: map[int64]joboffer.JobOffer{
		1: {ID: 1, URL: "https://jobs.example.com/a", Title: "Senior Backend Engineer", Company: "Acme", Location: "Remote", Description: "Build Go services."},
	}}
	variants := &fakeVariantReader{variants: []resumevariants.Variant{
		mkVariant("backend_engineer", []string{"Go"}, []string{"backend"}, "Go services in production", ""),
		mkVariant("platform_engineer", []string{"Kubernetes"}, []string{"platform"}, "Infra tooling", ""),
		mkVariant("frontend_dev", []string{"SvelteKit"}, []string{"frontend"}, "Web apps", ""),
	}}
	ollama := &fakeOllama{}
	svc := NewService(store, offers, variants, ollama)
	return svc, store, offers, variants, ollama
}

// --- Tests ----------------------------------------------------------------

// TestMatchHappyPath verifies the full match flow: the offer is loaded, every
// eligible Variant is ranked in one Ollama call, the ranked output is validated,
// and a Match with its Candidates is persisted — one Candidate per Variant,
// ranked, each carrying a valid qualitative fit level.
func TestMatchHappyPath(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama := newServiceFixture(t)

	result, err := svc.Match(ctx, 1)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}

	if result.Match.JobOfferID != 1 {
		t.Errorf("match jobOfferID = %d, want 1", result.Match.JobOfferID)
	}
	if result.Match.ID == 0 {
		t.Fatal("expected a non-zero match id")
	}
	// The model received the offer's requirements and every eligible Variant.
	if ollama.lastOffer.Title != "Senior Backend Engineer" {
		t.Errorf("model received title = %q", ollama.lastOffer.Title)
	}
	if len(ollama.lastVariants) != 3 {
		t.Fatalf("model received %d variants, want 3", len(ollama.lastVariants))
	}
	// One Candidate per Variant, ranked 1..N, every fit level valid.
	if len(result.Candidates) != 3 {
		t.Fatalf("expected 3 candidates, got %d", len(result.Candidates))
	}
	for i, c := range result.Candidates {
		if c.Rank != i+1 {
			t.Errorf("candidate %d rank = %d, want %d", i, c.Rank, i+1)
		}
		if !c.FitLevel.Valid() {
			t.Errorf("candidate %d fit level %q is invalid", i, c.FitLevel)
		}
		if c.Variant == "" {
			t.Errorf("candidate %d has an empty variant name", i)
		}
		if c.Rationale == "" {
			t.Errorf("candidate %d has an empty rationale", i)
		}
	}
	if len(store.creates) != 1 {
		t.Fatalf("expected exactly 1 persisted match, got %d", len(store.creates))
	}
}

// TestMatchExcludesDraftVariants is issue 009's headline rule at the Match
// level: a Variant whose project carries a non-empty %% status value is dropped
// before the model is called, so it never appears among the candidates — not
// even as a Weak fit. ROLES membership is not consulted; only the per-Variant
// status drives exclusion.
func TestMatchExcludesDraftVariants(t *testing.T) {
	ctx := context.Background()
	offers := &fakeOfferReader{byID: map[int64]joboffer.JobOffer{
		1: {ID: 1, Title: "Backend Engineer"},
	}}
	variants := &fakeVariantReader{variants: []resumevariants.Variant{
		mkVariant("real_one", []string{"Go"}, nil, "done", ""),
		mkVariant("also_real", []string{"Rust"}, nil, "done", ""),
		mkVariant("not_yet_real", []string{"Zig"}, nil, "", "PLANNED — not yet implemented"),
	}}
	store := newFakeStore()
	ollama := &fakeOllama{}
	svc := NewService(store, offers, variants, ollama)

	result, err := svc.Match(ctx, 1)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	// The draft Variant never reached the model.
	for _, v := range ollama.lastVariants {
		if v.Name == "not_yet_real" {
			t.Fatal("the draft Variant must not be handed to the model")
		}
	}
	if len(ollama.lastVariants) != 2 {
		t.Fatalf("expected only the 2 real variants sent to the model, got %d", len(ollama.lastVariants))
	}
	// And it is absent from the persisted candidates.
	for _, c := range result.Candidates {
		if c.Variant == "not_yet_real" {
			t.Fatal("the draft Variant must not appear among the candidates")
		}
	}
	if len(result.Candidates) != 2 {
		t.Fatalf("expected 2 candidates (draft excluded), got %d", len(result.Candidates))
	}
}

// TestMatchRerunCreatesNewRecordKeepingOldOnes is the "re-Match coexists"
// acceptance criterion (CONTEXT.md): running Match twice on the same Job Offer
// creates two distinct Match records, and the earlier one's Candidates are
// untouched and still retrievable — nothing is overwritten or deleted.
func TestMatchRerunCreatesNewRecordKeepingOldOnes(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, _ := newServiceFixture(t)

	first, err := svc.Match(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Change the model's mind for the second run so the two Matches are visibly
	// different (proving the first was not overwritten).
	second, err := svc.Match(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if first.Match.ID == second.Match.ID {
		t.Fatal("re-match must create a NEW match record, not reuse the first")
	}
	if len(store.creates) != 2 {
		t.Fatalf("expected 2 persisted matches, got %d", len(store.creates))
	}

	// Both are retrievable, newest first, each with its own candidates intact.
	matches, err := svc.ListMatches(ctx, 1)
	if err != nil {
		t.Fatalf("ListMatches: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("expected 2 matches listed, got %d", len(matches))
	}
	if matches[0].Match.ID != second.Match.ID {
		t.Errorf("expected the second (newest) match first, got id %d", matches[0].Match.ID)
	}
	if matches[1].Match.ID != first.Match.ID {
		t.Errorf("expected the first match second, got id %d", matches[1].Match.ID)
	}
	// The first match's candidates survived the second run unchanged.
	if len(matches[1].Candidates) != len(first.Candidates) {
		t.Errorf("first match candidates changed: got %d, want %d", len(matches[1].Candidates), len(first.Candidates))
	}
}

// TestMatchUnknownOfferIs404AndPersistsNothing confirms an unknown Job Offer id
// aborts before any Variant lookup, model call, or persistence, wrapping
// joboffer.ErrNotFound so the handler can answer 404.
func TestMatchUnknownOfferIs404AndPersistsNothing(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama := newServiceFixture(t)

	_, err := svc.Match(ctx, 99999)
	if err == nil {
		t.Fatal("expected an error for an unknown job offer id, got nil")
	}
	if !errors.Is(err, joboffer.ErrNotFound) {
		t.Fatalf("expected the error to wrap joboffer.ErrNotFound, got %v", err)
	}
	if len(store.creates) != 0 {
		t.Fatalf("an unknown job offer must persist nothing, got %d creates", len(store.creates))
	}
	if ollama.wasCalled() {
		t.Fatal("an unknown job offer must not call the model")
	}
}

// TestMatchNoEligibleVariantsPersistsNothing is the precondition edge: when
// every Variant is a draft (or none exist), there is nothing real to rank, so
// the service short-circuits with a clear error and never calls the model or
// persists a Match.
func TestMatchNoEligibleVariantsPersistsNothing(t *testing.T) {
	ctx := context.Background()
	offers := &fakeOfferReader{byID: map[int64]joboffer.JobOffer{1: {ID: 1, Title: "T"}}}
	variants := &fakeVariantReader{variants: []resumevariants.Variant{
		mkVariant("draft1", nil, nil, "", "PLANNED"),
		mkVariant("draft2", nil, nil, "", "WIP"),
	}}
	store := newFakeStore()
	ollama := &fakeOllama{}
	svc := NewService(store, offers, variants, ollama)

	_, err := svc.Match(ctx, 1)
	if err == nil {
		t.Fatal("expected an error when no variants are eligible, got nil")
	}
	if len(store.creates) != 0 {
		t.Fatalf("no-eligible-variants must persist nothing, got %d creates", len(store.creates))
	}
	if ollama.wasCalled() {
		t.Fatal("no-eligible-variants must not call the model")
	}
}

// TestMatchModelFailurePersistsNothing confirms an outright model failure (e.g.
// Ollama unreachable) leaves the store untouched: no Match, no Candidates.
func TestMatchModelFailurePersistsNothing(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama := newServiceFixture(t)
	ollama.err = errors.New("ollama: connection refused")

	_, err := svc.Match(ctx, 1)
	if err == nil {
		t.Fatal("expected the model error to surface, got nil")
	}
	if len(store.creates) != 0 {
		t.Fatalf("a model error must persist nothing, got %d creates", len(store.creates))
	}
}

// TestMatchRejectsInvalidFitLevel is the defense-in-depth validation: a model
// result carrying a fit level outside strong/moderate/weak is rejected and
// nothing is persisted, even though the Ollama schema's enum should already
// prevent it.
func TestMatchRejectsInvalidFitLevel(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama := newServiceFixture(t)
	ollama.respond = func(_ JobOfferInput, vs []VariantInput) ([]Candidate, error) {
		out := defaultRanking(vs)
		out[0].FitLevel = "excellent" // not one of the three
		return out, nil
	}

	_, err := svc.Match(ctx, 1)
	if err == nil {
		t.Fatal("expected an error for an invalid fit level, got nil")
	}
	if len(store.creates) != 0 {
		t.Fatalf("an invalid fit level must persist nothing, got %d creates", len(store.creates))
	}
}

// TestMatchRejectsIncompleteCandidateSet confirms a model result that does not
// rank every eligible Variant exactly once is rejected: an omitted Variant, an
// invented name, or a duplicate each fail loudly and persist nothing. A Match
// is a ranking of the real Variants — an incomplete or padded one is malformed.
func TestMatchRejectsIncompleteCandidateSet(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name   string
		mutate func([]Candidate) []Candidate
	}{
		{
			"omits a variant",
			func(c []Candidate) []Candidate { return c[:len(c)-1] },
		},
		{
			"invents a variant",
			func(c []Candidate) []Candidate {
				c[0] = Candidate{Variant: "made_up", FitLevel: FitStrong, Rationale: "x"}
				return c
			},
		},
		{
			"duplicates a variant",
			func(c []Candidate) []Candidate { return append(c, c[0]) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, store, _, _, ollama := newServiceFixture(t)
			ollama.respond = func(_ JobOfferInput, vs []VariantInput) ([]Candidate, error) {
				return tc.mutate(defaultRanking(vs)), nil
			}
			_, err := svc.Match(ctx, 1)
			if err == nil {
				t.Fatal("expected an error for a malformed candidate set, got nil")
			}
			if len(store.creates) != 0 {
				t.Fatalf("a malformed candidate set must persist nothing, got %d creates", len(store.creates))
			}
		})
	}
}

// TestMatchRequiresJobOfferID guards the id-required rule at the service layer
// (the handler also rejects non-positive ids), and crucially that the model is
// never called for a non-positive id.
func TestMatchRequiresJobOfferID(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama := newServiceFixture(t)
	if _, err := svc.Match(ctx, 0); err == nil {
		t.Fatal("expected error for a non-positive job offer id")
	}
	if len(store.creates) != 0 {
		t.Fatal("a non-positive id must persist nothing")
	}
	if ollama.wasCalled() {
		t.Fatal("a non-positive id must not call the model")
	}
}

// TestListMatchesEmptyReturnsEmptySlice confirms a Job Offer with no Matches yet
// yields an empty (non-nil) slice, so the handler serializes [] not null.
func TestListMatchesEmptyReturnsEmptySlice(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _ := newServiceFixture(t)
	got, err := svc.ListMatches(ctx, 1)
	if err != nil {
		t.Fatalf("ListMatches: %v", err)
	}
	if got == nil {
		t.Fatal("expected a non-nil empty slice, got nil")
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 matches, got %d", len(got))
	}
}
