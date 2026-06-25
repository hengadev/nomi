package generation

import (
	"context"
	"errors"
	"sync"
	"testing"

	"nomi/internal/article"
	"nomi/internal/shared/platform"
	"nomi/internal/suggestion"
)

// --- Fakes ----------------------------------------------------------------

// fakeArticles is an in-memory article.Writer that mirrors the real repo's
// dedup-by-URL semantics, so the service test can assert the orchestrator
// upserts the article exactly once and reuses its ID.
type fakeArticles struct {
	mu      sync.Mutex
	nextID  int64
	byURL   map[string]article.Article
	upserts []article.UpsertInput
}

func newFakeArticles() *fakeArticles {
	return &fakeArticles{byURL: map[string]article.Article{}, nextID: 1}
}

func (f *fakeArticles) Upsert(ctx context.Context, in article.UpsertInput) (article.Article, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upserts = append(f.upserts, in)
	if a, ok := f.byURL[in.URL]; ok {
		return a, nil
	}
	// Mirror the real repo: an unset source is treated as "manual" at insert, and
	// source is never overwritten on a repeat upsert for the same URL.
	source := in.Source
	if source == "" {
		source = article.SourceManual
	}
	a := article.Article{ID: f.nextID, URL: in.URL, Title: in.Title, Content: in.Content, Source: source}
	f.nextID++
	f.byURL[in.URL] = a
	return a, nil
}

// GetByID / GetByURL satisfy article.Reader, which the regeneration flow needs
// to look an article up by ID. An unknown id/url yields article.ErrNotFound, so
// the service's unknown-article-id path can be exercised.
func (f *fakeArticles) GetByID(ctx context.Context, id int64) (article.Article, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.byURL {
		if a.ID == id {
			return a, nil
		}
	}
	return article.Article{}, article.ErrNotFound
}

func (f *fakeArticles) GetByURL(ctx context.Context, url string) (article.Article, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a, ok := f.byURL[url]; ok {
		return a, nil
	}
	return article.Article{}, article.ErrNotFound
}

// fakeStore is an in-memory suggestion.Store that records what the service
// persisted. createManyCalls lets a test assert "nothing was persisted" after a
// failed generation.
type fakeStore struct {
	mu              sync.Mutex
	createManyCalls []createManyCall
	suggestionsByID map[int64]suggestion.Suggestion
	nextID          int64
}

type createManyCall struct {
	requestID int64
	platform  platform.Platform
	bodies    []string
}

func newFakeStore() *fakeStore {
	return &fakeStore{suggestionsByID: map[int64]suggestion.Suggestion{}, nextID: 1}
}

func (f *fakeStore) CreateMany(ctx context.Context, requestID int64, p platform.Platform, bodies []string) ([]suggestion.Suggestion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createManyCalls = append(f.createManyCalls, createManyCall{requestID: requestID, platform: p, bodies: bodies})
	out := make([]suggestion.Suggestion, 0, len(bodies))
	for _, b := range bodies {
		s := suggestion.Suggestion{
			ID: f.nextID, RequestID: requestID, Platform: p, Body: b, Approval: suggestion.Pending,
		}
		f.suggestionsByID[f.nextID] = s
		f.nextID++
		out = append(out, s)
	}
	return out, nil
}

func (f *fakeStore) ListByRequest(ctx context.Context, requestID int64) ([]suggestion.Suggestion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []suggestion.Suggestion{}
	for i := int64(1); i < f.nextID; i++ {
		if s := f.suggestionsByID[i]; s.RequestID == requestID {
			out = append(out, s)
		}
	}
	return out, nil
}

// UpdateText mirrors the real Store's contract: overwrite the body and reset
// approval to Pending. The generation service never calls this, but the fake
// must satisfy the full Store interface.
func (f *fakeStore) UpdateText(ctx context.Context, id int64, body string) (suggestion.Suggestion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.suggestionsByID[id]
	if !ok {
		return suggestion.Suggestion{}, suggestion.ErrNotFound
	}
	s.Body = body
	s.Approval = suggestion.Pending
	f.suggestionsByID[id] = s
	return s, nil
}

// SetApproval mirrors the real Store's contract: set the approval column on one
// suggestion, leaving its body and every sibling untouched. The generation
// service never calls this, but the fake must satisfy the full Store interface.
func (f *fakeStore) SetApproval(ctx context.Context, id int64, approval suggestion.Approval) (suggestion.Suggestion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.suggestionsByID[id]
	if !ok {
		return suggestion.Suggestion{}, suggestion.ErrNotFound
	}
	s.Approval = approval
	f.suggestionsByID[id] = s
	return s, nil
}

// fakeRequests is an in-memory RequestStore.
type fakeRequests struct {
	mu     sync.Mutex
	nextID int64
	calls  []createRequestCall
	byID   map[int64]ContentGenerationRequest
}

type createRequestCall struct {
	articleID int64
	platforms []platform.Platform
}

func newFakeRequests() *fakeRequests {
	return &fakeRequests{byID: map[int64]ContentGenerationRequest{}, nextID: 1}
}

func (f *fakeRequests) Create(ctx context.Context, articleID int64, platforms []platform.Platform) (ContentGenerationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, createRequestCall{articleID: articleID, platforms: append([]platform.Platform(nil), platforms...)})
	req := ContentGenerationRequest{ID: f.nextID, ArticleID: articleID, Platforms: append([]platform.Platform(nil), platforms...)}
	f.byID[f.nextID] = req
	f.nextID++
	return req, nil
}

func (f *fakeRequests) ListByArticle(ctx context.Context, articleID int64) ([]ContentGenerationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []ContentGenerationRequest{}
	for i := int64(1); i < f.nextID; i++ {
		if r := f.byID[i]; r.ArticleID == articleID {
			out = append(out, r)
		}
	}
	return out, nil
}

// ListByArticle returns the distinct article ids that have at least one
// request, in the order they were first requested (a stable, deterministic
// stand-in for the real repo's most-recent-activity ordering — good enough for
// the service tests, which do not exercise ordering).
func (f *fakeRequests) ListArticleIDs(ctx context.Context) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := map[int64]struct{}{}
	out := []int64{}
	for i := int64(1); i < f.nextID; i++ {
		id := f.byID[i].ArticleID
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

// fakeOllama returns canned candidate bodies per platform. It can be wired to
// return the wrong count, or to error, to exercise the service's failure paths.
// It also records what it was called with (lastURL/lastContent/calls) so a test
// can assert which article the model was pointed at, and whether it was called
// at all.
type fakeOllama struct {
	mu          sync.Mutex
	bodies      map[platform.Platform][]string
	err         error                     // when non-nil, returned for every call
	byCount     map[platform.Platform]int // optional override of count to return
	calls       int                       // number of GenerateCandidates invocations
	lastURL     string                    // article URL passed to the most recent call
	lastContent string                    // article content passed to the most recent call
}

func (f *fakeOllama) GenerateCandidates(ctx context.Context, p platform.Platform, articleURL, articleContent string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastURL, f.lastContent = articleURL, articleContent
	if f.err != nil {
		return nil, f.err
	}
	if override, ok := f.byCount[p]; ok {
		out := make([]string, override)
		for i := range out {
			out[i] = "cand"
		}
		return out, nil
	}
	if bodies, ok := f.bodies[p]; ok {
		return append([]string(nil), bodies...), nil
	}
	// Default: the expected count of canned bodies.
	out := make([]string, ExpectedCandidatesPerPlatform)
	for i := range out {
		out[i] = string(p) + " candidate"
	}
	return out, nil
}

// wasCalled reports whether the model adapter was invoked at all.
func (f *fakeOllama) wasCalled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls > 0
}

// --- Tests ----------------------------------------------------------------

func newServiceFixture(t *testing.T) (*Service, *fakeArticles, *fakeStore, *fakeRequests, *fakeOllama) {
	t.Helper()
	articles := newFakeArticles()
	store := newFakeStore()
	requests := newFakeRequests()
	ollama := &fakeOllama{bodies: map[platform.Platform][]string{}}
	// The same fake satisfies both article.Writer (upsert) and article.Reader
	// (lookup by id), mirroring the real Repo that the composition root wires.
	svc := NewService(requests, articles, articles, store, ollama)
	return svc, articles, store, requests, ollama
}

// TestCreateForNewArticleHappyPath verifies the full new-article flow:
// article upserted once, one request created, ExpectedCandidatesPerPlatform
// suggestions per requested platform — all Pending.
func TestCreateForNewArticleHappyPath(t *testing.T) {
	ctx := context.Background()
	svc, articles, store, requests, _ := newServiceFixture(t)

	result, err := svc.CreateForNewArticle(ctx, NewArticleInput{
		ArticleURL:     "https://blog.example.com/post-1",
		ArticleContent: "The whole article body.",
		Platforms:      []platform.Platform{platform.LinkedIn, platform.X},
	})
	if err != nil {
		t.Fatalf("CreateForNewArticle: %v", err)
	}

	if result.ArticleID == 0 {
		t.Fatal("expected a non-zero article id")
	}
	if len(articles.upserts) != 1 {
		t.Fatalf("expected exactly 1 article upsert, got %d", len(articles.upserts))
	}
	if articles.upserts[0].URL != "https://blog.example.com/post-1" {
		t.Errorf("upsert URL = %q", articles.upserts[0].URL)
	}

	if len(requests.calls) != 1 {
		t.Fatalf("expected exactly 1 request created, got %d", len(requests.calls))
	}
	if requests.calls[0].articleID != result.ArticleID {
		t.Errorf("request articleID = %d, want %d", requests.calls[0].articleID, result.ArticleID)
	}

	// ExpectedCandidatesPerPlatform per platform => 2 * N total suggestions.
	wantTotal := 2 * ExpectedCandidatesPerPlatform
	if len(result.Suggestions) != wantTotal {
		t.Fatalf("expected %d suggestions, got %d", wantTotal, len(result.Suggestions))
	}

	// CreateMany should have been called once per platform.
	if len(store.createManyCalls) != 2 {
		t.Fatalf("expected 2 CreateMany calls, got %d", len(store.createManyCalls))
	}
	perPlatform := map[platform.Platform]int{}
	for _, s := range result.Suggestions {
		if s.Approval != suggestion.Pending {
			t.Errorf("suggestion %d: want approval pending, got %q", s.ID, s.Approval)
		}
		perPlatform[s.Platform]++
	}
	if perPlatform[platform.LinkedIn] != ExpectedCandidatesPerPlatform {
		t.Errorf("linkedin suggestions = %d, want %d", perPlatform[platform.LinkedIn], ExpectedCandidatesPerPlatform)
	}
	if perPlatform[platform.X] != ExpectedCandidatesPerPlatform {
		t.Errorf("x suggestions = %d, want %d", perPlatform[platform.X], ExpectedCandidatesPerPlatform)
	}
}

// TestCreateForNewArticleDedupsURLs confirms the orchestrator drives article
// creation through the (dedup-by-URL) Writer rather than assuming a fresh row.
// Reusing the same URL across two requests upserts the same article ID both
// times.
func TestCreateForNewArticleDedupsURLs(t *testing.T) {
	ctx := context.Background()
	svc, articles, _, _, _ := newServiceFixture(t)

	first, err := svc.CreateForNewArticle(ctx, NewArticleInput{
		ArticleURL: "https://blog.example.com/same", ArticleContent: "v1",
		Platforms: []platform.Platform{platform.X},
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.CreateForNewArticle(ctx, NewArticleInput{
		ArticleURL: "https://blog.example.com/same", ArticleContent: "v2 ignored by dedup",
		Platforms: []platform.Platform{platform.X},
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ArticleID != second.ArticleID {
		t.Fatalf("same URL should reuse article id: first=%d second=%d", first.ArticleID, second.ArticleID)
	}
	if len(articles.upserts) != 2 {
		t.Fatalf("expected the service to call Upsert once per request (2), got %d", len(articles.upserts))
	}
}

// TestCreateForNewArticlePlatformValidation covers the platform-list validation
// acceptance criterion: empty list and unknown platforms both error before any
// persistence.
func TestCreateForNewArticlePlatformValidation(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name      string
		platforms []platform.Platform
	}{
		{"empty", nil},
		{"unknown", []platform.Platform{platform.LinkedIn, "myspace"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, articles, store, requests, _ := newServiceFixture(t)
			_, err := svc.CreateForNewArticle(ctx, NewArticleInput{
				ArticleURL: "https://blog.example.com/p", ArticleContent: "body",
				Platforms: tc.platforms,
			})
			if err == nil {
				t.Fatal("expected a validation error, got nil")
			}
			if len(articles.upserts) != 0 || len(store.createManyCalls) != 0 || len(requests.calls) != 0 {
				t.Fatal("validation failure must not persist anything")
			}
		})
	}
}

// TestCreateForNewArticleRequiresURLAndContent ensures the required input
// fields are enforced at the service layer (not just the HTTP handler).
func TestCreateForNewArticleRequiresURLAndContent(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _ := newServiceFixture(t)

	if _, err := svc.CreateForNewArticle(ctx, NewArticleInput{
		ArticleContent: "body", Platforms: []platform.Platform{platform.X},
	}); err == nil {
		t.Fatal("expected error for missing URL")
	}
	if _, err := svc.CreateForNewArticle(ctx, NewArticleInput{
		ArticleURL: "u", Platforms: []platform.Platform{platform.X},
	}); err == nil {
		t.Fatal("expected error for missing content")
	}
}

// TestCreateForNewArticleWrongCandidateCountIsAtomic is the "fail loudly, no
// partial batch" acceptance criterion: when the model returns the wrong number
// of candidates for any platform, the request fails with a clear error and
// nothing is persisted — no request row, no suggestions.
func TestCreateForNewArticleWrongCandidateCountIsAtomic(t *testing.T) {
	ctx := context.Background()
	svc, _, store, requests, ollama := newServiceFixture(t)

	// LinkedIn returns the right count; X returns too few.
	ollama.byCount = map[platform.Platform]int{
		platform.LinkedIn: ExpectedCandidatesPerPlatform,
		platform.X:        ExpectedCandidatesPerPlatform - 1,
	}

	_, err := svc.CreateForNewArticle(ctx, NewArticleInput{
		ArticleURL: "https://blog.example.com/p", ArticleContent: "body",
		Platforms: []platform.Platform{platform.LinkedIn, platform.X},
	})
	if err == nil {
		t.Fatal("expected an error for the wrong candidate count, got nil")
	}

	if len(store.createManyCalls) != 0 {
		t.Fatalf("no suggestions should be persisted on failure, got %d CreateMany calls", len(store.createManyCalls))
	}
	if len(requests.calls) != 0 {
		t.Fatalf("no request should be created on failure, got %d Create calls", len(requests.calls))
	}
}

// TestCreateForNewArticleModelErrorIsAtomic confirms an outright model failure
// (e.g. Ollama unreachable) likewise leaves the database untouched.
func TestCreateForNewArticleModelErrorIsAtomic(t *testing.T) {
	ctx := context.Background()
	svc, _, store, requests, ollama := newServiceFixture(t)
	ollama.err = errors.New("ollama: connection refused")

	_, err := svc.CreateForNewArticle(ctx, NewArticleInput{
		ArticleURL: "https://blog.example.com/p", ArticleContent: "body",
		Platforms: []platform.Platform{platform.X},
	})
	if err == nil {
		t.Fatal("expected the model error to surface, got nil")
	}
	if len(store.createManyCalls) != 0 || len(requests.calls) != 0 {
		t.Fatal("a model error must not persist anything")
	}
}

// --- Regeneration (CreateForExistingArticle) -------------------------------

// seedArticle upserts an article through the fake Writer and returns its id,
// so a regeneration test has a real, known article to point at. The returned
// upsertCount snapshots how many upserts exist after seeding, so the test can
// prove regeneration added none on top of it.
func seedArticle(t *testing.T, ctx context.Context, articles *fakeArticles, url string) (int64, int) {
	t.Helper()
	art, err := articles.Upsert(ctx, article.UpsertInput{URL: url, Title: url, Content: "the article body"})
	if err != nil {
		t.Fatalf("seed article: %v", err)
	}
	return art.ID, len(articles.upserts)
}

// TestCreateForExistingArticle_Regeneration is the headline regeneration
// acceptance criterion at the service level: pointing at an existing article
// with a subset of platforms creates a new request containing only those
// platforms' suggestions, all pending — and crucially creates no new article
// (Upsert is never called by this flow).
func TestCreateForExistingArticle_Regeneration(t *testing.T) {
	ctx := context.Background()
	svc, articles, store, requests, _ := newServiceFixture(t)

	articleID, upsertsBefore := seedArticle(t, ctx, articles, "https://blog.example.com/existing")

	// Regenerate for a single platform (a subset of the supported set).
	result, err := svc.CreateForExistingArticle(ctx, ExistingArticleInput{
		ArticleID: articleID,
		Platforms: []platform.Platform{platform.X},
	})
	if err != nil {
		t.Fatalf("CreateForExistingArticle: %v", err)
	}

	if result.ArticleID != articleID {
		t.Fatalf("result article id = %d, want existing %d (regeneration must not create an article)", result.ArticleID, articleID)
	}
	// No article was created by the regeneration flow.
	if got := len(articles.upserts); got != upsertsBefore {
		t.Fatalf("regeneration must not upsert an article: upserts before=%d after=%d", upsertsBefore, got)
	}

	if len(requests.calls) != 1 {
		t.Fatalf("expected exactly 1 request created, got %d", len(requests.calls))
	}
	if requests.calls[0].articleID != articleID {
		t.Errorf("request articleID = %d, want %d", requests.calls[0].articleID, articleID)
	}
	// The request targets only the requested subset.
	if got := requests.calls[0].platforms; len(got) != 1 || got[0] != platform.X {
		t.Errorf("request platforms = %v, want [x]", got)
	}

	// Only the requested platform's suggestions were generated, all pending.
	if len(result.Suggestions) != ExpectedCandidatesPerPlatform {
		t.Fatalf("expected %d suggestions for the one platform, got %d", ExpectedCandidatesPerPlatform, len(result.Suggestions))
	}
	if len(store.createManyCalls) != 1 {
		t.Fatalf("expected 1 CreateMany call (one platform), got %d", len(store.createManyCalls))
	}
	for _, s := range result.Suggestions {
		if s.Platform != platform.X {
			t.Errorf("suggestion platform = %q, want x", s.Platform)
		}
		if s.Approval != suggestion.Pending {
			t.Errorf("suggestion approval = %q, want pending", s.Approval)
		}
	}
}

// TestCreateForExistingArticle_RegenerationUsesArticleContent confirms the
// regeneration flow feeds the existing article's stored content to the model
// (not empty/new content), since the article is looked up rather than supplied
// by the caller.
func TestCreateForExistingArticle_RegenerationUsesArticleContent(t *testing.T) {
	ctx := context.Background()
	svc, articles, _, _, ollama := newServiceFixture(t)

	articleID, _ := seedArticle(t, ctx, articles, "https://blog.example.com/content-check")

	if _, err := svc.CreateForExistingArticle(ctx, ExistingArticleInput{
		ArticleID: articleID, Platforms: []platform.Platform{platform.X},
	}); err != nil {
		t.Fatalf("regenerate: %v", err)
	}
	if ollama.lastURL != "https://blog.example.com/content-check" {
		t.Errorf("model received url = %q, want the seeded article url", ollama.lastURL)
	}
	if ollama.lastContent != "the article body" {
		t.Errorf("model received content = %q, want the seeded article body", ollama.lastContent)
	}
}

// TestCreateForExistingArticle_UnknownArticleID is the unknown-article-id error
// path: a regeneration against an id that does not exist returns a clear error
// wrapping article.ErrNotFound, and creates nothing — no request, no
// suggestions, no model call.
func TestCreateForExistingArticle_UnknownArticleID(t *testing.T) {
	ctx := context.Background()
	svc, _, store, requests, ollama := newServiceFixture(t)

	_, err := svc.CreateForExistingArticle(ctx, ExistingArticleInput{
		ArticleID: 99999, Platforms: []platform.Platform{platform.X},
	})
	if err == nil {
		t.Fatal("expected an error for an unknown article id, got nil")
	}
	if !errors.Is(err, article.ErrNotFound) {
		t.Fatalf("expected the error to wrap article.ErrNotFound, got %v", err)
	}

	if len(requests.calls) != 0 || len(store.createManyCalls) != 0 {
		t.Fatal("an unknown article id must not persist anything")
	}
	if ollama.wasCalled() {
		t.Fatal("an unknown article id must not call the model")
	}
}

// TestCreateForExistingArticle_PlatformValidation covers the same platform-list
// rules for the regeneration flow: an empty list or an unknown platform errors
// before any lookup, generation, or persistence.
func TestCreateForExistingArticle_PlatformValidation(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name      string
		platforms []platform.Platform
	}{
		{"empty", nil},
		{"unknown", []platform.Platform{platform.LinkedIn, "myspace"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Seed a real article so the only thing that can fail is platform
			// validation (which runs before the article lookup).
			svc, articles, store, requests, ollama := newServiceFixture(t)
			articleID, _ := seedArticle(t, ctx, articles, "https://blog.example.com/p")

			_, err := svc.CreateForExistingArticle(ctx, ExistingArticleInput{
				ArticleID: articleID, Platforms: tc.platforms,
			})
			if err == nil {
				t.Fatal("expected a validation error, got nil")
			}
			if len(store.createManyCalls) != 0 || len(requests.calls) != 0 {
				t.Fatal("validation failure must not persist anything")
			}
			if ollama.wasCalled() {
				t.Fatal("validation failure must not call the model")
			}
		})
	}
}

// TestCreateForExistingArticle_RequiresArticleID guards the id-required rule at
// the service layer (the handler also rejects non-positive ids).
func TestCreateForExistingArticle_RequiresArticleID(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, _ := newServiceFixture(t)
	if _, err := svc.CreateForExistingArticle(ctx, ExistingArticleInput{
		ArticleID: 0, Platforms: []platform.Platform{platform.X},
	}); err == nil {
		t.Fatal("expected error for missing article id")
	}
}

// TestCreateForExistingArticle_WrongCandidateCountIsAtomic mirrors the
// new-article guarantee for the regeneration flow: a wrong candidate count
// fails loudly and persists nothing.
func TestCreateForExistingArticle_WrongCandidateCountIsAtomic(t *testing.T) {
	ctx := context.Background()
	svc, articles, store, requests, ollama := newServiceFixture(t)
	ollama.byCount = map[platform.Platform]int{platform.X: ExpectedCandidatesPerPlatform - 1}

	articleID, _ := seedArticle(t, ctx, articles, "https://blog.example.com/p")

	_, err := svc.CreateForExistingArticle(ctx, ExistingArticleInput{
		ArticleID: articleID, Platforms: []platform.Platform{platform.X},
	})
	if err == nil {
		t.Fatal("expected an error for the wrong candidate count, got nil")
	}
	if len(store.createManyCalls) != 0 || len(requests.calls) != 0 {
		t.Fatal("a wrong candidate count must not persist anything")
	}
}
