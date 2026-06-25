package jobapplication

import (
	"context"
	"errors"
	"sync"
	"testing"

	"nomi/internal/joboffer"
	"nomi/internal/resumevariants"
)

// --- Fakes ----------------------------------------------------------------

// fakeStore is an in-memory Store that mirrors the real Repo's create/get/edit
// semantics, so the service test can assert the orchestrator persists exactly
// one Job Application per Create, returns it by id, and edits the cover letter
// in place. Its records are mutable (the map holds pointers) so a test can
// advance a record's status past Drafted to exercise the cover-letter-lock path
// without going through a status-transition that is not in this issue.
type fakeStore struct {
	mu      sync.Mutex
	nextID  int64
	creates []createCall
	byID    map[int64]*JobApplication
	getErr  error // forces a read failure for the load path
}

type createCall struct {
	jobOfferID    int64
	variant       string
	coverLetter   string
	resumePDFPath string
}

func newFakeStore() *fakeStore {
	return &fakeStore{byID: map[int64]*JobApplication{}, nextID: 1}
}

func (f *fakeStore) Create(_ context.Context, jobOfferID int64, variant, coverLetter, resumePDFPath string) (JobApplication, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, createCall{jobOfferID: jobOfferID, variant: variant, coverLetter: coverLetter, resumePDFPath: resumePDFPath})

	ja := JobApplication{
		ID:            f.nextID,
		JobOfferID:    jobOfferID,
		Variant:       variant,
		CoverLetter:   coverLetter,
		ResumePDFPath: resumePDFPath,
		Status:        StatusDrafted,
	}
	f.nextID++
	f.byID[ja.ID] = &ja
	return ja, nil
}

func (f *fakeStore) GetByID(_ context.Context, id int64) (JobApplication, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return JobApplication{}, f.getErr
	}
	if ja, ok := f.byID[id]; ok {
		return *ja, nil
	}
	return JobApplication{}, ErrNotFound
}

// ListAll satisfies the Store interface for the service-level fake. The Job
// Application Service itself never lists applications, so this is never
// exercised by the service tests; it exists only to keep the fake a complete
// Store now that the query view (a different package) reads through ListAll.
func (f *fakeStore) ListAll(_ context.Context) ([]JobApplication, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]JobApplication, 0, len(f.byID))
	for _, ja := range f.byID {
		out = append(out, *ja)
	}
	return out, nil
}

func (f *fakeStore) UpdateCoverLetter(_ context.Context, id int64, coverLetter string) (JobApplication, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ja, ok := f.byID[id]
	if !ok {
		return JobApplication{}, ErrNotFound
	}
	ja.CoverLetter = coverLetter
	return *ja, nil
}

func (f *fakeStore) UpdateStatus(_ context.Context, id int64, status Status) (JobApplication, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ja, ok := f.byID[id]
	if !ok {
		return JobApplication{}, ErrNotFound
	}
	ja.Status = status
	return *ja, nil
}

// fakeOfferReader is a deterministic joboffer.Reader (same shape as jobmatch's).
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

// ListAll satisfies joboffer.Reader. The Job Application flow never reads the
// full set, so it returns every seeded offer; ordering is the real repo's
// concern.
func (f *fakeOfferReader) ListAll(_ context.Context) ([]joboffer.JobOffer, error) {
	out := make([]joboffer.JobOffer, 0, len(f.byID))
	for _, o := range f.byID {
		out = append(out, o)
	}
	return out, nil
}

// fakeVariantReader is a deterministic resumevariants.Reader. ListVariants
// returns the seeded list verbatim, including any draft (excluded) Variants —
// the Service applies issue 009's filter, not the reader.
type fakeVariantReader struct {
	variants []resumevariants.Variant
}

func (f *fakeVariantReader) ListVariants(_ context.Context) ([]resumevariants.Variant, error) {
	return append([]resumevariants.Variant(nil), f.variants...), nil
}

// mkVariant builds a role Variant carrying a single project with the given flat
// metadata, so an orchestration test can seed a Reader with Variants whose
// Stack()/Signals()/Summary() aggregates behave like the real
// resumevariants.Reader's output, without each test spelling out the Projects
// slice. status non-empty makes the Variant a draft (Excluded).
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
// returns a non-empty cover letter; tests set err (failure) or letter (empty)
// to drive the service's validation and failure branches. It records what it was
// handed so a test can assert which offer/variant the model drafted against.
type fakeOllama struct {
	mu          sync.Mutex
	calls       int
	lastOffer   JobOfferInput
	lastVariant VariantInput
	err         error
	letter      string // when non-default, returned verbatim (lets a test emit "")
	letterSet   bool
}

func (f *fakeOllama) DraftCoverLetter(_ context.Context, offer JobOfferInput, variant VariantInput) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastOffer = offer
	f.lastVariant = variant
	if f.err != nil {
		return "", f.err
	}
	if f.letterSet {
		return f.letter, nil
	}
	return "Dear Acme team,\n\nMy Go services in production make me a strong fit for the Senior Backend Engineer role.\n\n— Gary", nil
}

// letterSet lets a test distinguish "return the default" from "return empty
// string" (the latter drives the empty-letter rejection path).
func (f *fakeOllama) setLetter(s string) { f.letterSet = true; f.letter = s }

// fakeBuilder is a deterministic stand-in for resumevariants.Builder. By
// default it returns a fake PDF path and records the variant it was asked to
// build; tests set err to drive the build-failure path. It records whether it
// was called so a test can assert the build never happens for a draft Variant.
type fakeBuilder struct {
	mu        sync.Mutex
	calls     int
	lastBuild string
	err       error
	pdfPath   string // returned PDF path when err == nil
}

func (f *fakeBuilder) Build(_ context.Context, variant string) (resumevariants.BuildResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastBuild = variant
	if f.err != nil {
		return resumevariants.BuildResult{}, f.err
	}
	if f.pdfPath != "" {
		return resumevariants.BuildResult{PDFPath: f.pdfPath}, nil
	}
	return resumevariants.BuildResult{PDFPath: "/fake/resume/" + variant + ".pdf"}, nil
}

func (f *fakeBuilder) wasCalled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls > 0
}

// --- Fixture --------------------------------------------------------------

func newServiceFixture(t *testing.T) (*Service, *fakeStore, *fakeOfferReader, *fakeVariantReader, *fakeOllama, *fakeBuilder) {
	t.Helper()
	store := newFakeStore()
	offers := &fakeOfferReader{byID: map[int64]joboffer.JobOffer{
		1: {ID: 1, URL: "https://jobs.example.com/a", Title: "Senior Backend Engineer", Company: "Acme", Location: "Remote", Description: "Build Go services."},
	}}
	variants := &fakeVariantReader{variants: []resumevariants.Variant{
		mkVariant("backend_engineer", []string{"Go"}, []string{"backend"}, "Go services in production", ""),
		mkVariant("platform_engineer", []string{"Kubernetes"}, []string{"platform"}, "Infra tooling", ""),
	}}
	ollama := &fakeOllama{}
	builder := &fakeBuilder{}
	svc := NewService(store, offers, variants, ollama, builder)
	return svc, store, offers, variants, ollama, builder
}

// --- Create tests ---------------------------------------------------------

// TestCreateHappyPath verifies the full commitment flow: the offer is loaded,
// the chosen Variant is resolved and passes the exclusion re-check, a cover
// letter is drafted against the offer + Variant metadata, the resume PDF is
// built, and a Job Application is persisted once at the Drafted status carrying
// the letter and the PDF path.
func TestCreateHappyPath(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama, builder := newServiceFixture(t)

	ja, err := svc.Create(ctx, 1, "backend_engineer")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if ja.JobOfferID != 1 {
		t.Errorf("jobOfferID = %d, want 1", ja.JobOfferID)
	}
	if ja.Variant != "backend_engineer" {
		t.Errorf("variant = %q, want backend_engineer", ja.Variant)
	}
	if ja.Status != StatusDrafted {
		t.Errorf("status = %q, want drafted", ja.Status)
	}
	if ja.CoverLetter == "" {
		t.Error("expected a non-empty drafted cover letter")
	}
	if ja.ResumePDFPath == "" {
		t.Error("expected a non-empty resume PDF path")
	}

	// The model drafted against the offer's requirements and the chosen
	// Variant's metadata (not the other Variant's, not a fit level).
	if ollama.lastOffer.Title != "Senior Backend Engineer" {
		t.Errorf("model received title = %q", ollama.lastOffer.Title)
	}
	if ollama.lastVariant.Name != "backend_engineer" {
		t.Errorf("model drafted against variant %q, want backend_engineer", ollama.lastVariant.Name)
	}
	// The PDF was built for the chosen Variant name.
	if builder.lastBuild != "backend_engineer" {
		t.Errorf("builder received variant %q, want backend_engineer", builder.lastBuild)
	}
	// Exactly one record persisted, carrying the letter and the PDF path.
	if len(store.creates) != 1 {
		t.Fatalf("expected exactly 1 persisted application, got %d", len(store.creates))
	}
	c := store.creates[0]
	if c.coverLetter != ja.CoverLetter || c.resumePDFPath != ja.ResumePDFPath {
		t.Errorf("persisted create = %+v, want the drafted letter + built path", c)
	}
}

// TestCreateDoesNotGateOnFitLevel is the "Weak fit is allowed" acceptance
// criterion (CONTEXT.md): nothing blocks Job Application creation based on fit
// level. The Service.Create signature carries only the chosen Variant name —
// fit level lives exclusively on Match's candidates and is never an input here
// — so a Variant is as usable as any other regardless of how it scored. This
// test documents that structural guarantee: creating for any named, real
// Variant succeeds, and the service has no fit signal to consult.
func TestCreateDoesNotGateOnFitLevel(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _, _ := newServiceFixture(t)

	// Both real Variants create fine; neither carries a fit level into this
	// step, and the service never reads one. ("Weak" is a Match-only concept.)
	for _, name := range []string{"backend_engineer", "platform_engineer"} {
		if _, err := svc.Create(ctx, 1, name); err != nil {
			t.Fatalf("Create for %q: %v (creation must never be gated on fit level)", name, err)
		}
	}
}

// TestCreateRejectsDraftVariant is issue 009's independent re-check at the Job
// Application level: a Variant whose project carries a non-empty %% status
// value is a draft, so creating an application for it is refused with
// ErrVariantExcluded — no cover letter drafted, no PDF built, no record
// persisted. This holds even when the caller names the Variant directly,
// bypassing Match's own filtering.
func TestCreateRejectsDraftVariant(t *testing.T) {
	ctx := context.Background()
	offers := &fakeOfferReader{byID: map[int64]joboffer.JobOffer{1: {ID: 1, Title: "T"}}}
	variants := &fakeVariantReader{variants: []resumevariants.Variant{
		mkVariant("backend_engineer", []string{"Go"}, nil, "real", ""),
		mkVariant("not_yet_real", []string{"Zig"}, nil, "", "PLANNED — not yet implemented"),
	}}
	store := newFakeStore()
	ollama := &fakeOllama{}
	builder := &fakeBuilder{}
	svc := NewService(store, offers, variants, ollama, builder)

	_, err := svc.Create(ctx, 1, "not_yet_real")
	if !errors.Is(err, ErrVariantExcluded) {
		t.Fatalf("expected ErrVariantExcluded for a draft variant, got %v", err)
	}
	if len(store.creates) != 0 {
		t.Fatalf("a draft variant must persist nothing, got %d creates", len(store.creates))
	}
	if ollama.calls != 0 {
		t.Fatal("a draft variant must not draft a cover letter")
	}
	if builder.wasCalled() {
		t.Fatal("a draft variant must not build a resume PDF")
	}
}

// TestCreateRejectsUnknownVariant confirms a Variant name not in the catalogue
// is refused with ErrUnknownVariant and creates nothing — neither drafting nor
// building happens.
func TestCreateRejectsUnknownVariant(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama, builder := newServiceFixture(t)

	_, err := svc.Create(ctx, 1, "no_such_variant")
	if !errors.Is(err, ErrUnknownVariant) {
		t.Fatalf("expected ErrUnknownVariant, got %v", err)
	}
	if len(store.creates) != 0 {
		t.Fatalf("an unknown variant must persist nothing, got %d creates", len(store.creates))
	}
	if ollama.calls != 0 || builder.wasCalled() {
		t.Fatal("an unknown variant must not draft or build")
	}
}

// TestCreateUnknownOfferIs404AndPersistsNothing confirms an unknown Job Offer id
// aborts before any Variant lookup, drafting, building, or persistence, wrapping
// joboffer.ErrNotFound so the handler can answer 404.
func TestCreateUnknownOfferIs404AndPersistsNothing(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama, builder := newServiceFixture(t)

	_, err := svc.Create(ctx, 99999, "backend_engineer")
	if !errors.Is(err, joboffer.ErrNotFound) {
		t.Fatalf("expected the error to wrap joboffer.ErrNotFound, got %v", err)
	}
	if len(store.creates) != 0 {
		t.Fatalf("an unknown job offer must persist nothing, got %d creates", len(store.creates))
	}
	if ollama.calls != 0 || builder.wasCalled() {
		t.Fatal("an unknown job offer must not draft or build")
	}
}

// TestCreateModelFailurePersistsNothing confirms a cover-letter drafting failure
// (Ollama down) surfaces a clear error, never reaches the build, and persists
// nothing — atomic creation.
func TestCreateModelFailurePersistsNothing(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama, builder := newServiceFixture(t)
	ollama.err = errors.New("ollama: connection refused")

	_, err := svc.Create(ctx, 1, "backend_engineer")
	if err == nil {
		t.Fatal("expected the model error to surface, got nil")
	}
	if len(store.creates) != 0 {
		t.Fatalf("a model error must persist nothing, got %d creates", len(store.creates))
	}
	if builder.wasCalled() {
		t.Fatal("a model error must not reach the resume build")
	}
}

// TestCreateEmptyLetterPersistsNothing is the defense-in-depth check: a model
// that returns the constrained object but an empty letter is treated as a
// generation failure — nothing is built or persisted.
func TestCreateEmptyLetterPersistsNothing(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama, builder := newServiceFixture(t)
	ollama.setLetter("")

	_, err := svc.Create(ctx, 1, "backend_engineer")
	if err == nil {
		t.Fatal("expected an error for an empty cover letter, got nil")
	}
	if len(store.creates) != 0 {
		t.Fatalf("an empty letter must persist nothing, got %d creates", len(store.creates))
	}
	if builder.wasCalled() {
		t.Fatal("an empty letter must not reach the resume build")
	}
}

// TestCreateBuildFailurePersistsNothing confirms a resume build failure surfaces
// a clear error and persists nothing — even though the cover letter drafted
// successfully, the record is not created half-way (letter with no resume).
func TestCreateBuildFailurePersistsNothing(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama, builder := newServiceFixture(t)
	builder.err = errors.New("make: no rule to make target")

	_, err := svc.Create(ctx, 1, "backend_engineer")
	if err == nil {
		t.Fatal("expected the build error to surface, got nil")
	}
	if len(store.creates) != 0 {
		t.Fatalf("a build failure must persist nothing, got %d creates", len(store.creates))
	}
	if ollama.calls != 1 {
		t.Fatalf("expected the cover letter to be drafted before the build failed, got %d draft calls", ollama.calls)
	}
}

// TestCreateRequiresInputs guards the id- and variant-required rules at the
// service layer (the handler also rejects them), and that neither the model nor
// the builder is touched for a bad input.
func TestCreateRequiresInputs(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, ollama, builder := newServiceFixture(t)

	if _, err := svc.Create(ctx, 0, "backend_engineer"); err == nil {
		t.Fatal("expected error for a non-positive job offer id")
	}
	if _, err := svc.Create(ctx, 1, "  "); err == nil {
		t.Fatal("expected error for an empty variant name")
	}
	if len(store.creates) != 0 || ollama.calls != 0 || builder.wasCalled() {
		t.Fatal("bad input must not draft, build, or persist")
	}
}

// --- Get tests ------------------------------------------------------------

// TestGetReturnsApplication confirms Get returns the persisted record by id,
// including its cover letter text and resume PDF path.
func TestGetReturnsApplication(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _, _ := newServiceFixture(t)
	created, err := svc.Create(ctx, 1, "backend_engineer")
	if err != nil {
		t.Fatal(err)
	}

	got, err := svc.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != created.ID {
		t.Errorf("id = %d, want %d", got.ID, created.ID)
	}
	if got.CoverLetter != created.CoverLetter {
		t.Errorf("cover letter mismatch")
	}
	if got.ResumePDFPath != created.ResumePDFPath {
		t.Errorf("pdf path mismatch")
	}
}

// TestGetUnknownIsNotFound confirms an unknown id yields ErrNotFound.
func TestGetUnknownIsNotFound(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _, _ := newServiceFixture(t)
	_, err := svc.Get(ctx, 99999)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- EditCoverLetter tests ------------------------------------------------

// TestEditCoverLetterOverwritesInPlace confirms the cover letter is editable
// while the Job Application is Drafted: an edit overwrites the text in place
// (no separate record of the original is kept), exactly like a Post
// Suggestion's body edit.
func TestEditCoverLetterOverwritesInPlace(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _, _ := newServiceFixture(t)
	created, err := svc.Create(ctx, 1, "backend_engineer")
	if err != nil {
		t.Fatal(err)
	}
	original := created.CoverLetter

	edited, err := svc.EditCoverLetter(ctx, created.ID, "A freshly edited letter body.")
	if err != nil {
		t.Fatalf("EditCoverLetter: %v", err)
	}
	if edited.CoverLetter != "A freshly edited letter body." {
		t.Errorf("cover letter = %q, want the edited text", edited.CoverLetter)
	}
	if edited.CoverLetter == original {
		t.Error("the edit did not change the cover letter text")
	}
	if edited.ID != created.ID {
		t.Errorf("id = %d, want %d (edit must be in place on the same record)", edited.ID, created.ID)
	}
}

// TestEditCoverLetterLockedWhenNotDrafted confirms the lock: once the Job
// Application's status has moved past Drafted (here forced directly, since the
// status transition is a later issue), editing the cover letter is refused with
// ErrCoverLetterLocked and the wording is left untouched. CONTEXT.md: "The
// cover letter is now locked — further changes would need a new Job Application."
func TestEditCoverLetterLockedWhenNotDrafted(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, _, _ := newServiceFixture(t)
	created, err := svc.Create(ctx, 1, "backend_engineer")
	if err != nil {
		t.Fatal(err)
	}
	// Advance the record past Drafted directly, to stand up the locked state
	// independently of a status-transition that is out of scope here.
	store.byID[created.ID].Status = StatusApplied

	_, err = svc.EditCoverLetter(ctx, created.ID, "trying to edit after sending")
	if !errors.Is(err, ErrCoverLetterLocked) {
		t.Fatalf("expected ErrCoverLetterLocked once status leaves Drafted, got %v", err)
	}
	// The wording is untouched.
	got, _ := svc.Get(ctx, created.ID)
	if got.CoverLetter != created.CoverLetter {
		t.Errorf("a locked cover letter must not change; got %q", got.CoverLetter)
	}
}

// TestEditCoverLetterUnknownIsNotFound confirms an edit against an unknown id
// yields ErrNotFound (not the locked error).
func TestEditCoverLetterUnknownIsNotFound(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _, _ := newServiceFixture(t)
	_, err := svc.EditCoverLetter(ctx, 99999, "x")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// TestEditCoverLetterRequiresText guards the non-empty-text rule at the service
// layer (the handler also rejects it).
func TestEditCoverLetterRequiresText(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _, _ := newServiceFixture(t)
	created, _ := svc.Create(ctx, 1, "backend_engineer")

	if _, err := svc.EditCoverLetter(ctx, created.ID, "   "); err == nil {
		t.Fatal("expected error for an all-whitespace cover letter")
	}
}

// --- State machine tests --------------------------------------------------

// TestStatusLegalTransitions is the full set of legal forward transitions
// (CONTEXT.md, issue 006). Each pair must be accepted by canTransitionTo and
// appear in the source status's next() list. Drafted may only go to Applied;
// Applied and Interviewing may each reach any terminal directly; the terminals
// reach nothing.
func TestStatusLegalTransitions(t *testing.T) {
	legal := map[Status][]Status{
		StatusDrafted:      {StatusApplied},
		StatusApplied:      {StatusInterviewing, StatusHired, StatusRejected, StatusWithdrawn},
		StatusInterviewing: {StatusHired, StatusRejected, StatusWithdrawn},
	}
	for from, nexts := range legal {
		for _, to := range nexts {
			if !from.canTransitionTo(to) {
				t.Errorf("expected legal transition %s -> %s", from, to)
			}
		}
	}
}

// TestStatusIllegalTransitions is the full set of illegal transitions: every
// status must refuse to move to anything not in its next() list. This covers
// skipping forward (Drafted -> Interviewing / a terminal), every backward
// move, and — crucially — every move out of a terminal status (Hired /
// Rejected / Withdrawn), which must be locked.
func TestStatusIllegalTransitions(t *testing.T) {
	all := []Status{StatusDrafted, StatusApplied, StatusInterviewing, StatusHired, StatusRejected, StatusWithdrawn}
	for _, from := range all {
		allowed := map[Status]bool{}
		for _, n := range from.next() {
			allowed[n] = true
		}
		for _, to := range all {
			if allowed[to] {
				continue
			}
			if from.canTransitionTo(to) {
				t.Errorf("expected transition %s -> %s to be refused", from, to)
			}
		}
	}
}

// TestStatusTerminal confirms exactly Hired, Rejected, and Withdrawn are
// terminal (next() is empty and terminal() is true), and the in-progress
// statuses are not.
func TestStatusTerminal(t *testing.T) {
	for _, s := range []Status{StatusHired, StatusRejected, StatusWithdrawn} {
		if !s.terminal() {
			t.Errorf("%s should be terminal", s)
		}
		if next := s.next(); next != nil {
			t.Errorf("%s.next() = %v, want nil", s, next)
		}
	}
	for _, s := range []Status{StatusDrafted, StatusApplied, StatusInterviewing} {
		if s.terminal() {
			t.Errorf("%s should not be terminal", s)
		}
	}
}

// TestParseStatus mirrors suggestion.ParseApproval's contract: each known
// status string parses to its Status, and any other value is a clear error
// rather than being stored verbatim.
func TestParseStatus(t *testing.T) {
	cases := map[string]Status{
		"drafted":      StatusDrafted,
		"applied":      StatusApplied,
		"interviewing": StatusInterviewing,
		"hired":        StatusHired,
		"rejected":     StatusRejected,
		"withdrawn":    StatusWithdrawn,
	}
	for in, want := range cases {
		got, err := ParseStatus(in)
		if err != nil || got != want {
			t.Errorf("ParseStatus(%q) = %q, %v; want %q, nil", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "DRAFTED", "sent", "offer", "pending"} {
		if _, err := ParseStatus(bad); err == nil {
			t.Errorf("ParseStatus(%q) should error", bad)
		}
	}
}

// --- UpdateStatus service tests -------------------------------------------

// TestUpdateStatusAppliesValidTransition drives a full happy path through the
// service: created at Drafted, Drafted -> Applied is accepted and persisted,
// and Applied -> Interviewing -> Hired follow. Each call returns the updated
// record at its new status.
func TestUpdateStatusAppliesValidTransition(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, _, _ := newServiceFixture(t)
	created, err := svc.Create(ctx, 1, "backend_engineer")
	if err != nil {
		t.Fatal(err)
	}

	steps := []Status{StatusApplied, StatusInterviewing, StatusHired}
	for _, next := range steps {
		updated, err := svc.UpdateStatus(ctx, created.ID, next)
		if err != nil {
			t.Fatalf("UpdateStatus -> %s: %v", next, err)
		}
		if updated.Status != next {
			t.Errorf("after -> %s, status = %q", next, updated.Status)
		}
		// Persisted: the store reflects the new status.
		got := *store.byID[created.ID]
		if got.Status != next {
			t.Errorf("store status after -> %s = %q", next, got.Status)
		}
		// A status change must never alter the cover letter wording.
		if got.CoverLetter != created.CoverLetter {
			t.Errorf("status change altered cover letter")
		}
	}
}

// TestUpdateStatusAppliesTerminalDirectlyFromApplied confirms the acceptance
// criterion that Hired/Rejected/Withdrawn are each reachable directly from
// Applied (not every hire involves a tracked Interviewing step).
func TestUpdateStatusAppliesTerminalDirectlyFromApplied(t *testing.T) {
	ctx := context.Background()
	for _, terminal := range []Status{StatusHired, StatusRejected, StatusWithdrawn} {
		svc, store, _, _, _, _ := newServiceFixture(t)
		created, _ := svc.Create(ctx, 1, "backend_engineer")
		store.byID[created.ID].Status = StatusApplied // stand up Applied

		updated, err := svc.UpdateStatus(ctx, created.ID, terminal)
		if err != nil {
			t.Fatalf("Applied -> %s: %v", terminal, err)
		}
		if updated.Status != terminal {
			t.Errorf("status = %q, want %s", updated.Status, terminal)
		}
	}
}

// TestUpdateStatusRejectsInvalidTransition is the headline invalid-transition
// acceptance criterion at the service layer: each illegal transition is
// refused with ErrInvalidTransition and changes nothing — the record's status
// and cover letter are untouched. Covers skips (Drafted -> Interviewing / a
// terminal), backward moves, and moves out of a terminal status.
func TestUpdateStatusRejectsInvalidTransition(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		from Status
		to   Status
	}{
		{"skip drafted to interviewing", StatusDrafted, StatusInterviewing},
		{"skip drafted to hired", StatusDrafted, StatusHired},
		{"backward applied to drafted", StatusApplied, StatusDrafted},
		{"out of hired", StatusHired, StatusApplied},
		{"hired to rejected (re-outcome)", StatusHired, StatusRejected},
		{"out of rejected", StatusRejected, StatusWithdrawn},
		{"out of withdrawn", StatusWithdrawn, StatusApplied},
		{"interviewing back to applied", StatusInterviewing, StatusApplied},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, store, _, _, _, _ := newServiceFixture(t)
			created, _ := svc.Create(ctx, 1, "backend_engineer")
			store.byID[created.ID].Status = tc.from
			originalLetter := created.CoverLetter

			_, err := svc.UpdateStatus(ctx, created.ID, tc.to)
			if !errors.Is(err, ErrInvalidTransition) {
				t.Fatalf("expected ErrInvalidTransition for %s -> %s, got %v", tc.from, tc.to, err)
			}
			got := *store.byID[created.ID]
			if got.Status != tc.from {
				t.Errorf("invalid transition changed status: got %q, want %q", got.Status, tc.from)
			}
			if got.CoverLetter != originalLetter {
				t.Errorf("invalid transition altered cover letter")
			}
		})
	}
}

// TestUpdateStatusUnknownIsNotFound confirms an unknown id yields ErrNotFound
// (not the invalid-transition error).
func TestUpdateStatusUnknownIsNotFound(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _, _ := newServiceFixture(t)
	_, err := svc.UpdateStatus(ctx, 99999, StatusApplied)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// TestUpdateStatusRequiresID guards the id-required rule at the service layer
// (the handler also rejects it).
func TestUpdateStatusRequiresID(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _, _ := newServiceFixture(t)
	if _, err := svc.UpdateStatus(ctx, 0, StatusApplied); err == nil {
		t.Fatal("expected error for a non-positive id")
	}
}

// TestUpdateStatusTransitionLocksCoverLetter confirms the cover-letter lock
// boundary is exactly the status transition: once the service moves a record
// from Drafted to Applied, a subsequent EditCoverLetter is refused with
// ErrCoverLetterLocked. This is the end-to-end rule the two operations jointly
// enforce, now driven through the real status path rather than a forced row.
func TestUpdateStatusTransitionLocksCoverLetter(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _, _ := newServiceFixture(t)
	created, _ := svc.Create(ctx, 1, "backend_engineer")

	// Editable while Drafted.
	if _, err := svc.EditCoverLetter(ctx, created.ID, "tweak before sending"); err != nil {
		t.Fatalf("edit while drafted: %v", err)
	}
	// Advance through the status endpoint.
	if _, err := svc.UpdateStatus(ctx, created.ID, StatusApplied); err != nil {
		t.Fatalf("apply: %v", err)
	}
	// Now locked.
	_, err := svc.EditCoverLetter(ctx, created.ID, "tweak after sending")
	if !errors.Is(err, ErrCoverLetterLocked) {
		t.Fatalf("expected ErrCoverLetterLocked after Applied, got %v", err)
	}
}
