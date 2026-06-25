// Package integration exercises the wired HTTP stack — real article,
// suggestion, and generation repositories against a real SQLite file, plus a
// stub Ollama client — so the JSON contract the SvelteKit frontend consumes is
// locked in by a test. (The real Ollama round-trip is covered separately by the
// network-gated smoke test in internal/generation.)
package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"nomi/internal/article"
	"nomi/internal/generation"
	"nomi/internal/inspiration"
	"nomi/internal/jobapplication"
	"nomi/internal/jobmatch"
	"nomi/internal/joboffer"
	"nomi/internal/query"
	"nomi/internal/resumevariants"
	"nomi/internal/shared/db"
	"nomi/internal/shared/platform"
	"nomi/internal/suggestion"
)

// stubOllama is a deterministic stand-in for the Ollama adapter. It returns N
// platform-prefixed candidate bodies, or an error, or the wrong count, so the
// tests can drive each branch of the service.
type stubOllama struct {
	count int
	err   error
}

func (s *stubOllama) GenerateCandidates(ctx context.Context, p platform.Platform, _, _ string) ([]string, error) {
	if s.err != nil {
		return nil, s.err
	}
	n := s.count
	if n == 0 {
		n = generation.ExpectedCandidatesPerPlatform
	}
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s candidate %d", p, i+1)
	}
	return out, nil
}

// inspirationStub is a deterministic stand-in for the Content Suggestion Ollama
// adapter. By default it returns a valid batch (BatchSize distinct, non-empty
// suggestions spread across all four types); tests override out/err to drive
// the service's validation and failure branches through the wired handler.
type inspirationStub struct {
	override bool // when true, return out verbatim (no count fixing)
	out      []inspiration.Suggestion
	err      error
}

func (s *inspirationStub) GenerateSuggestions(ctx context.Context) ([]inspiration.Suggestion, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.override {
		return append([]inspiration.Suggestion(nil), s.out...), nil
	}
	types := inspiration.AllTypes()
	out := make([]inspiration.Suggestion, inspiration.BatchSize)
	for i := range out {
		out[i] = inspiration.Suggestion{
			Text: fmt.Sprintf("content idea %d", i+1),
			Type: types[i%len(types)],
		}
	}
	return out, nil
}

// stubFetcher is a deterministic stand-in for the BrightDataClient fetcher. By
// default it returns a canned raw page derived from the URL (so distinct URLs
// produce distinct pages and dedup is observable); tests set err to drive the
// fetch-failure path through the wired handler. Setting err to the real
// joboffer.ErrBrightDataNotConfigured exercises the exact failure shape the
// default (not-configured) client produces when no BrightData account exists.
type stubFetcher struct {
	err error
}

func (s *stubFetcher) Fetch(_ context.Context, url string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return "<html>raw job posting page for " + url + "</html>", nil
}

// stubExtractor is a deterministic stand-in for the Extractor: it returns the
// same canned fields for every page, so the wired pipeline's fetch->extract->
// upsert path is exercised end to end without a live Ollama call.
type stubExtractor struct{}

func (stubExtractor) Extract(_ context.Context, rawPage string) (joboffer.CapturedFields, error) {
	return joboffer.CapturedFields{
		Title:       "Senior Backend Engineer",
		Company:     "Acme",
		Location:    "Remote",
		Description: "Build Go services. Page bytes: " + strconv.Itoa(len(rawPage)),
	}, nil
}

// stubVariantReader is a deterministic stand-in for resumevariants.Reader. It
// returns a couple of real Variants plus one draft (excluded) Variant, so the
// Match pipeline's eligible-filter (issue 009) is exercised in the wired stack:
// the draft must never reach the model and never appear among the candidates.
type stubVariantReader struct {
	err error
}

func (s *stubVariantReader) ListVariants(_ context.Context) ([]resumevariants.Variant, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []resumevariants.Variant{
		mkVariant("backend_engineer", []string{"Go", "PostgreSQL"}, []string{"backend"}, "Go services in production", ""),
		mkVariant("platform_engineer", []string{"Kubernetes"}, []string{"platform"}, "Infra tooling", ""),
		mkVariant("not_yet_real", []string{"Zig"}, []string{"experimental"}, "draft", "PLANNED — not yet implemented"),
	}, nil
}

// mkVariant builds a role Variant carrying a single project with the given flat
// metadata, so a wired stub can expose Variants whose Stack()/Signals()/
// Summary() aggregates behave like the real resumevariants.Reader's output.
// status non-empty makes the Variant a draft (Excluded).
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

// stubMatchOllama is a deterministic stand-in for jobmatch.OllamaClient. By
// default it returns a complete, valid ranking — one Candidate per input
// Variant, best-fit first — so the wired Match pipeline is exercised end to end
// without a live Ollama call. Tests override out/err to drive the validation
// and failure branches.
type stubMatchOllama struct {
	override bool // when true, return out verbatim (no completeness fixing)
	out      []jobmatch.Candidate
	err      error
}

func (s *stubMatchOllama) Match(_ context.Context, _ jobmatch.JobOfferInput, variants []jobmatch.VariantInput) ([]jobmatch.Candidate, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.override {
		return append([]jobmatch.Candidate(nil), s.out...), nil
	}
	// Default: one valid candidate per input variant, cycling fit levels so a
	// multi-variant wired test sees a mix.
	levels := []jobmatch.FitLevel{jobmatch.FitStrong, jobmatch.FitModerate, jobmatch.FitWeak}
	out := make([]jobmatch.Candidate, 0, len(variants))
	for i, v := range variants {
		out = append(out, jobmatch.Candidate{
			Variant:   v.Name,
			FitLevel:  levels[i%len(levels)],
			Rationale: fmt.Sprintf("why %s fits", v.Name),
		})
	}
	return out, nil
}

// stubCoverLetterOllama is a deterministic stand-in for
// jobapplication.OllamaClient. By default it returns a canned non-empty cover
// letter grounded in the inputs; tests override letter/err to drive the
// drafting and failure branches through the wired handler. It records the
// variant it drafted against so a test can assert the right one was chosen.
type stubCoverLetterOllama struct {
	letter    string // when non-empty (default), returned verbatim
	letterSet bool
	err       error
	lastVar   string
}

func (s *stubCoverLetterOllama) DraftCoverLetter(_ context.Context, _ jobapplication.JobOfferInput, variant jobapplication.VariantInput) (string, error) {
	s.lastVar = variant.Name
	if s.err != nil {
		return "", s.err
	}
	if s.letterSet {
		return s.letter, nil
	}
	return fmt.Sprintf("Dear %s team,\n\nMy %s work makes me a strong fit.\n\n— Gary", variant.Name, strings.Join(variant.Stack, "/")), nil
}

// stubBuilder is a deterministic stand-in for resumevariants.Builder. By
// default it returns a fake PDF path for the requested variant; tests set err
// to drive the build-failure path. It records the variant it was asked to build.
type stubBuilder struct {
	err     error
	lastVar string
	built   bool
}

func (s *stubBuilder) Build(_ context.Context, variant string) (resumevariants.BuildResult, error) {
	s.lastVar = variant
	s.built = true
	if s.err != nil {
		return resumevariants.BuildResult{}, s.err
	}
	return resumevariants.BuildResult{PDFPath: "/fake/resume/" + variant + ".pdf"}, nil
}

type harness struct {
	mux         *http.ServeMux
	db          *sql.DB
	ollama      *stubOllama
	insp        *inspirationStub
	fetcher     *stubFetcher
	extractor   *stubExtractor
	matcher     *stubMatchOllama
	variants    *stubVariantReader
	coverLetter *stubCoverLetterOllama
	builder     *stubBuilder
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "nomi.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	articles := article.NewRepo(conn)
	store := suggestion.NewRepo(conn)
	requests := generation.NewRepo(conn)
	ollama := &stubOllama{}
	insp := &inspirationStub{}
	fetcher := &stubFetcher{}
	extractor := &stubExtractor{}
	matcher := &stubMatchOllama{}
	variants := &stubVariantReader{}
	coverLetter := &stubCoverLetterOllama{}
	builder := &stubBuilder{}
	// The article repo implements both Reader and Writer; the same value is
	// wired into both roles, exactly as the composition root does.
	svc := generation.NewService(requests, articles, articles, store, ollama)
	// Job Offer Capture is its own module mirroring article, with the BrightData
	// fetcher and Ollama extractor injected — succeeding stubs here, so the wired
	// pipeline (URL in, structured Job Offer out) is exercised end to end. The
	// default (not-configured) fetcher is the one main wires when no key is set;
	// it is driven through the same handler by stubbing fetcher.err with the real
	// sentinel.
	jobOfferModule := joboffer.New(conn, fetcher, extractor)
	// Job Offer Match (issue 004) is its own module: it ranks a Job Offer
	// against every resume-variants Variant in one Ollama call, persisting a
	// Match. It depends on the job offer and resume-variants Readers by
	// interface. The matcher stub returns a canned, valid ranking; the variant
	// reader stub returns a couple of real Variants (plus an excluded draft, so
	// the filter path is wired) so the wired pipeline is exercised end to end
	// without a live Ollama call or the sibling repo on disk.
	jobMatchModule := jobmatch.New(conn, jobOfferModule.Reader(), variants, matcher)
	// Job Application (issue 005) is the commitment step: picking one Variant
	// creates a separate record at Drafted, drafts a cover letter via one Ollama
	// call, and builds the resume PDF via the resume-variants Builder. It
	// depends on the job offer and resume-variants Readers by interface and
	// re-checks the chosen Variant's exclusion independently of Match (issue
	// 009). The cover-letter stub returns a canned letter; the builder stub
	// returns a fake PDF path — so the wired pipeline is exercised end to end
	// without a live Ollama call or the sibling repo on disk. It is constructed
	// before the cross-module view, since the Job Application tracker (issue
	// 008) joins each application to its parent Job Offer through the view.
	jobApplicationModule := jobapplication.New(
		conn,
		jobOfferModule.Reader(),
		variants,
		coverLetter,
		builder,
	)
	// The cross-module view is wired after the job modules exist, since its
	// cross-module joins need each module's reader/store: the Job Offer browse
	// list (issue 007) joins each offer to its most recent Match, and the Job
	// Application tracker (issue 008) pairs each application with its parent
	// Job Offer. It takes the job-offer Reader, job-match Store, and
	// job-application Store by interface, alongside the article/request/
	// suggestion readers the content-suggestion views use.
	view := query.New(articles, requests, store, jobOfferModule.Reader(), jobMatchModule.Store(), jobApplicationModule.Store())

	mux := http.NewServeMux()
	generation.NewHandler(svc).Register(mux)
	// Content Suggestions share the mux but are their own module: no Article,
	// no persistence. The same stub value backs the service, exactly as the
	// composition root wires the real adapter.
	inspiration.NewHandler(inspiration.NewService(insp)).Register(mux)
	query.NewHandler(view).Register(mux)
	suggestion.NewHandler(store).Register(mux)
	joboffer.NewHandler(jobOfferModule.Service()).Register(mux)
	jobmatch.NewHandler(jobMatchModule.Service()).Register(mux)
	jobapplication.NewHandler(jobApplicationModule.Service()).Register(mux)

	return &harness{mux: mux, db: conn, ollama: ollama, insp: insp, fetcher: fetcher, extractor: extractor, matcher: matcher, variants: variants, coverLetter: coverLetter, builder: builder}
}

func (h *harness) do(t *testing.T, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, target, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
}

func TestNewArticleFlow_HappyPath(t *testing.T) {
	h := newHarness(t)

	rec := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/post-a",
		"articleContent": "The body of post A.",
		"platforms":      []string{"linkedin", "x"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create status = %d, body %s", rec.Code, rec.Body.String())
	}

	var created struct {
		ArticleID   int64                  `json:"articleId"`
		Request     map[string]any         `json:"request"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, rec, &created)

	if created.ArticleID == 0 {
		t.Fatal("expected non-zero articleId")
	}
	want := 2 * generation.ExpectedCandidatesPerPlatform
	if len(created.Suggestions) != want {
		t.Fatalf("expected %d suggestions, got %d", want, len(created.Suggestions))
	}
	// Every candidate starts pending.
	for _, s := range created.Suggestions {
		if s.Approval != "pending" {
			t.Errorf("expected pending, got %q", s.Approval)
		}
	}
	// Platform constraints are visible: X candidates are short (stub body), but
	// the grouping by platform must be balanced.
	byPlatform := map[string]int{}
	for _, s := range created.Suggestions {
		byPlatform[s.Platform]++
	}
	if byPlatform["linkedin"] != generation.ExpectedCandidatesPerPlatform ||
		byPlatform["x"] != generation.ExpectedCandidatesPerPlatform {
		t.Fatalf("per-platform counts = %v", byPlatform)
	}

	// GET the article detail — the read model the detail page renders.
	detail := getDetail(t, h, created.ArticleID)
	if detail.Article.URL != "https://blog.example.com/post-a" {
		t.Errorf("detail article url = %q", detail.Article.URL)
	}
	if len(detail.Requests) != 1 {
		t.Fatalf("expected 1 request in detail, got %d", len(detail.Requests))
	}
	if len(detail.Requests[0].Suggestions) != want {
		t.Fatalf("detail suggestions = %d, want %d", len(detail.Requests[0].Suggestions), want)
	}
}

// TestArticleSourceLabelSurfacesInResponses is the wired proof of the
// source-label contract (docs/issues/002-article-source-label.md): an article
// created via the manual generation flow carries source "manual" in every API
// response that returns article data — the generation create response, the
// article detail, the history list, and the Content Inbox. The label is part of
// the article record, so it rides along wherever an article is surfaced.
func TestArticleSourceLabelSurfacesInResponses(t *testing.T) {
	h := newHarness(t)

	rec := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/sourced",
		"articleContent": "The body of a sourced article.",
		"platforms":      []string{"linkedin"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create status = %d, body %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ArticleID int64  `json:"articleId"`
		Source    string `json:"source"`
	}
	decode(t, rec, &created)
	if created.Source != "manual" {
		t.Errorf("generation response source = %q, want %q", created.Source, "manual")
	}

	detail := getDetail(t, h, created.ArticleID)
	if detail.Article.Source != "manual" {
		t.Errorf("detail source = %q, want %q", detail.Article.Source, "manual")
	}

	history := getHistory(t, h)
	if len(history.Articles) != 1 {
		t.Fatalf("history: expected 1 article, got %d", len(history.Articles))
	}
	if history.Articles[0].Source != "manual" {
		t.Errorf("history source = %q, want %q", history.Articles[0].Source, "manual")
	}

	// The freshly created suggestion is pending, so the article is in the inbox.
	inbox := getInbox(t, h)
	if len(inbox.Articles) != 1 {
		t.Fatalf("inbox: expected 1 article, got %d", len(inbox.Articles))
	}
	if inbox.Articles[0].Source != "manual" {
		t.Errorf("inbox source = %q, want %q", inbox.Articles[0].Source, "manual")
	}
}

func TestNewArticleFlow_DedupsURL(t *testing.T) {
	h := newHarness(t)

	first := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl": "https://blog.example.com/same", "articleContent": "v1",
		"platforms": []string{"x"},
	})
	if first.Code != http.StatusOK {
		t.Fatalf("first: %d %s", first.Code, first.Body.String())
	}
	var firstBody struct {
		ArticleID int64 `json:"articleId"`
	}
	decode(t, first, &firstBody)

	// Second request for the SAME url must reuse the article.
	second := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl": "https://blog.example.com/same", "articleContent": "different content",
		"platforms": []string{"linkedin"},
	})
	if second.Code != http.StatusOK {
		t.Fatalf("second: %d %s", second.Code, second.Body.String())
	}
	var secondBody struct {
		ArticleID int64 `json:"articleId"`
	}
	decode(t, second, &secondBody)

	if secondBody.ArticleID != firstBody.ArticleID {
		t.Fatalf("same URL should reuse article id: first=%d second=%d", firstBody.ArticleID, secondBody.ArticleID)
	}

	// Exactly one article row exists.
	var n int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM articles WHERE url = ?`, "https://blog.example.com/same").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected 1 article row, got %d", n)
	}
}

// TestNewArticleFlow_WrongCountIsAtomic proves the headline guarantee at the
// wired-HTTP level: a wrong candidate count fails with a clear error and leaves
// the database untouched (no request, no suggestions for that attempt).
func TestNewArticleFlow_WrongCountIsAtomic(t *testing.T) {
	h := newHarness(t)
	h.ollama.count = generation.ExpectedCandidatesPerPlatform - 1 // too few

	rec := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl": "https://blog.example.com/p", "articleContent": "body",
		"platforms": []string{"x"},
	})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on wrong count, got %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	decode(t, rec, &errBody)
	if errBody.Error == "" {
		t.Fatal("expected a clear error message")
	}

	// Nothing persisted: no requests, no suggestions.
	var reqCount, sugCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM content_generation_requests`).Scan(&reqCount); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM post_suggestions`).Scan(&sugCount); err != nil {
		t.Fatal(err)
	}
	if reqCount != 0 || sugCount != 0 {
		t.Fatalf("expected nothing persisted, got requests=%d suggestions=%d", reqCount, sugCount)
	}
}

func TestNewArticleFlow_ValidationErrors(t *testing.T) {
	h := newHarness(t)

	cases := []struct {
		name string
		body map[string]any
	}{
		{"missing url", map[string]any{"articleContent": "c", "platforms": []string{"x"}}},
		{"missing content", map[string]any{"articleUrl": "u", "platforms": []string{"x"}}},
		{"no platforms", map[string]any{"articleUrl": "u", "articleContent": "c"}},
		{"bad platform", map[string]any{"articleUrl": "u", "articleContent": "c", "platforms": []string{"myspace"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := h.do(t, http.MethodPost, "/api/generation-requests", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestArticleDetail_NotFound(t *testing.T) {
	h := newHarness(t)
	rec := h.do(t, http.MethodGet, "/api/articles/99999", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d %s", rec.Code, rec.Body.String())
	}
}

// TestEditSuggestionText_ResetsApprovalToPending proves the edit contract end to
// end through the wired handler: PUT /api/suggestions/{id}/text overwrites the
// body and forces approval back to pending, even when the suggestion had been
// approved. The read model then reflects the reset.
func TestEditSuggestionText_ResetsApprovalToPending(t *testing.T) {
	h := newHarness(t)

	create := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl": "https://blog.example.com/edit", "articleContent": "body",
		"platforms": []string{"x"},
	})
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		ArticleID   int64                  `json:"articleId"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, create, &created)
	if len(created.Suggestions) == 0 {
		t.Fatal("expected at least one suggestion")
	}
	target := created.Suggestions[0]

	// Force the suggestion into "approved" directly against the row to stand up
	// the pre-condition independently of the handler under test, then prove an
	// edit through the handler resets an already-approved suggestion back to
	// pending. (The approval endpoint now exists in issue 004, but driving the
	// prior state through it here would couple this assertion to the operation
	// whose side effect we are explicitly not testing.)
	if _, err := h.db.Exec(`UPDATE post_suggestions SET approval = 'approved' WHERE id = ?`, target.ID); err != nil {
		t.Fatalf("force approve: %v", err)
	}

	edit := h.do(t, http.MethodPut, fmt.Sprintf("/api/suggestions/%d/text", target.ID), map[string]any{
		"body": "edited through the API",
	})
	if edit.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", edit.Code, edit.Body.String())
	}
	var updated generationSuggestion
	decode(t, edit, &updated)
	if updated.ID != target.ID {
		t.Errorf("id = %d, want %d", updated.ID, target.ID)
	}
	if updated.Body != "edited through the API" {
		t.Errorf("body = %q, want edited", updated.Body)
	}
	if updated.Approval != "pending" {
		t.Errorf("approval = %q, want pending (an edit must reset approval)", updated.Approval)
	}

	// The reset is visible in the read model the detail page renders.
	detail := getDetail(t, h, created.ArticleID)
	var seen bool
	for _, req := range detail.Requests {
		for _, s := range req.Suggestions {
			if s.ID == target.ID {
				seen = true
				if s.Body != "edited through the API" {
					t.Errorf("read model body = %q", s.Body)
				}
				if s.Approval != "pending" {
					t.Errorf("read model approval = %q, want pending", s.Approval)
				}
			}
		}
	}
	if !seen {
		t.Fatal("edited suggestion not found in read model")
	}
}

// TestEditSuggestionText_Validation covers the input-validation and
// not-found branches of the edit endpoint.
func TestEditSuggestionText_Validation(t *testing.T) {
	h := newHarness(t)

	create := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl": "https://blog.example.com/v", "articleContent": "body",
		"platforms": []string{"x"},
	})
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, create, &created)
	target := created.Suggestions[0]

	cases := []struct {
		name       string
		target     string
		body       map[string]any
		wantStatus int
	}{
		{"empty body", fmt.Sprintf("/api/suggestions/%d/text", target.ID), map[string]any{"body": "   "}, http.StatusBadRequest},
		{"whitespace body", fmt.Sprintf("/api/suggestions/%d/text", target.ID), map[string]any{"body": "\n\t "}, http.StatusBadRequest},
		{"unknown suggestion", "/api/suggestions/99999/text", map[string]any{"body": "x"}, http.StatusNotFound},
		{"bad id", "/api/suggestions/notanint/text", map[string]any{"body": "x"}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := h.do(t, http.MethodPut, tc.target, tc.body)
			if rec.Code != tc.wantStatus {
				t.Fatalf("want %d, got %d %s", tc.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestApprovalStatus_IndependentPerSuggestion proves the approval contract end
// to end through the wired handler: approving suggestions via
// PUT /api/suggestions/{id}/approval sets only that suggestion's approval,
// never touches a body, and never interferes with siblings — including when two
// suggestions for the same platform are both approved. The read model the
// detail page renders reflects all of it.
func TestApprovalStatus_IndependentPerSuggestion(t *testing.T) {
	h := newHarness(t)

	create := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl": "https://blog.example.com/approve", "articleContent": "body",
		"platforms": []string{"x"},
	})
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		ArticleID   int64                  `json:"articleId"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, create, &created)
	if len(created.Suggestions) < 3 {
		t.Fatalf("expected at least 3 suggestions, got %d", len(created.Suggestions))
	}
	originalBodies := map[int64]string{}
	for _, s := range created.Suggestions {
		originalBodies[s.ID] = s.Body
	}

	// Approve the first two candidates. Approval is independent per suggestion,
	// so approving two for the same platform on the same article must not error
	// and must not flip either one back to pending.
	for _, i := range []int{0, 1} {
		rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/suggestions/%d/approval", created.Suggestions[i].ID), map[string]any{"approval": "approved"})
		if rec.Code != http.StatusOK {
			t.Fatalf("approve #%d: %d %s", i, rec.Code, rec.Body.String())
		}
		var got generationSuggestion
		decode(t, rec, &got)
		if got.ID != created.Suggestions[i].ID {
			t.Errorf("id = %d, want %d", got.ID, created.Suggestions[i].ID)
		}
		if got.Approval != "approved" {
			t.Errorf("approval = %q, want approved", got.Approval)
		}
		// Approval never modifies the body.
		if got.Body != originalBodies[got.ID] {
			t.Errorf("body changed on approve: want %q, got %q", originalBodies[got.ID], got.Body)
		}
	}

	// The read model reflects both approvals and leaves every other sibling
	// untouched.
	detail := getDetail(t, h, created.ArticleID)
	approved, pending := 0, 0
	for _, req := range detail.Requests {
		for _, s := range req.Suggestions {
			if s.Body != originalBodies[s.ID] {
				t.Errorf("read model body for %d changed: want %q, got %q", s.ID, originalBodies[s.ID], s.Body)
			}
			switch s.Approval {
			case "approved":
				approved++
			case "pending":
				pending++
			default:
				t.Errorf("unexpected approval %q for %d", s.Approval, s.ID)
			}
		}
	}
	if approved != 2 {
		t.Fatalf("expected 2 approved in read model, got %d", approved)
	}
	if wantPending := len(created.Suggestions) - 2; pending != wantPending {
		t.Fatalf("expected %d pending, got %d", wantPending, pending)
	}
}

// TestApprovalStatus_Validation covers the input-validation and not-found
// branches of the approval endpoint.
func TestApprovalStatus_Validation(t *testing.T) {
	h := newHarness(t)

	create := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl": "https://blog.example.com/approve-v", "articleContent": "body",
		"platforms": []string{"x"},
	})
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, create, &created)
	target := created.Suggestions[0]

	cases := []struct {
		name       string
		target     string
		body       map[string]any
		wantStatus int
	}{
		{"unknown suggestion", "/api/suggestions/99999/approval", map[string]any{"approval": "approved"}, http.StatusNotFound},
		{"bad id", "/api/suggestions/notanint/approval", map[string]any{"approval": "approved"}, http.StatusBadRequest},
		{"bad approval", fmt.Sprintf("/api/suggestions/%d/approval", target.ID), map[string]any{"approval": "yolo"}, http.StatusBadRequest},
		{"empty approval", fmt.Sprintf("/api/suggestions/%d/approval", target.ID), map[string]any{"approval": "  "}, http.StatusBadRequest},
		{"malformed body", fmt.Sprintf("/api/suggestions/%d/approval", target.ID), nil, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// nil body exercises the JSON-decode failure path.
			rec := h.do(t, http.MethodPut, tc.target, tc.body)
			if rec.Code != tc.wantStatus {
				t.Fatalf("want %d, got %d %s", tc.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
}

// --- Regeneration flow ----------------------------------------------------

// TestRegenerateFlow_AddsSecondRequestScopedToSubset proves the headline
// regeneration acceptance criteria end to end through the wired handler:
// posting {articleId, platforms} against an existing article creates a NEW
// Content Generation Request scoped to only the requested platforms, while the
// original request's suggestions — including an approval the user recorded on
// one of them — are left exactly as they were. The article detail read model
// then shows both requests as distinct groups, and no second article row was
// created.
func TestRegenerateFlow_AddsSecondRequestScopedToSubset(t *testing.T) {
	h := newHarness(t)

	// 1. Stand up the article with a first request spanning both platforms.
	first := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/regen",
		"articleContent": "The original article body.",
		"platforms":      []string{"linkedin", "x"},
	})
	if first.Code != http.StatusOK {
		t.Fatalf("first create: %d %s", first.Code, first.Body.String())
	}
	var firstBody struct {
		ArticleID int64 `json:"articleId"`
		Request   struct {
			ID int64 `json:"id"`
		} `json:"request"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, first, &firstBody)
	if len(firstBody.Suggestions) != 2*generation.ExpectedCandidatesPerPlatform {
		t.Fatalf("first request: expected %d suggestions, got %d", 2*generation.ExpectedCandidatesPerPlatform, len(firstBody.Suggestions))
	}
	firstRequestID := firstBody.Request.ID

	// Record an approval on one first-request suggestion, so the test can prove
	// regeneration does not disturb prior review decisions.
	approved := firstBody.Suggestions[0]
	approve := h.do(t, http.MethodPut, fmt.Sprintf("/api/suggestions/%d/approval", approved.ID), map[string]any{"approval": "approved"})
	if approve.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", approve.Code, approve.Body.String())
	}

	// 2. Regenerate, scoped to ONLY x — leaving the LinkedIn candidates alone.
	regen := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleId": firstBody.ArticleID,
		"platforms": []string{"x"},
	})
	if regen.Code != http.StatusOK {
		t.Fatalf("regenerate: %d %s", regen.Code, regen.Body.String())
	}
	var regenBody struct {
		ArticleID int64 `json:"articleId"`
		Request   struct {
			ID        int64    `json:"id"`
			ArticleID int64    `json:"articleId"`
			Platforms []string `json:"platforms"`
		} `json:"request"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, regen, &regenBody)

	// The new request references the SAME article, is a distinct request, and
	// targets only the requested platform.
	if regenBody.ArticleID != firstBody.ArticleID {
		t.Fatalf("regeneration article id = %d, want existing %d", regenBody.ArticleID, firstBody.ArticleID)
	}
	if regenBody.Request.ID == firstRequestID {
		t.Fatal("regeneration must create a NEW request, not reuse the first")
	}
	if len(regenBody.Request.Platforms) != 1 || regenBody.Request.Platforms[0] != "x" {
		t.Errorf("regeneration platforms = %v, want [x]", regenBody.Request.Platforms)
	}
	if len(regenBody.Suggestions) != generation.ExpectedCandidatesPerPlatform {
		t.Fatalf("regeneration: expected %d suggestions (one platform), got %d", generation.ExpectedCandidatesPerPlatform, len(regenBody.Suggestions))
	}
	for _, s := range regenBody.Suggestions {
		if s.Platform != "x" {
			t.Errorf("regeneration suggestion platform = %q, want x", s.Platform)
		}
		if s.Approval != "pending" {
			t.Errorf("regeneration suggestion approval = %q, want pending", s.Approval)
		}
	}

	// 3. The read model shows two distinct requests. The first is untouched —
	// still both platforms, and the suggestion that was approved is still
	// approved. The second carries only the new x candidates.
	detail := getDetail(t, h, firstBody.ArticleID)
	if len(detail.Requests) != 2 {
		t.Fatalf("expected 2 requests in detail, got %d", len(detail.Requests))
	}

	// Locate the original and regenerated requests by id (order is oldest-first
	// by id, but key off the ids we captured rather than assuming position).
	var sawOrig, sawNew bool
	for _, r := range detail.Requests {
		switch r.ID {
		case firstRequestID:
			sawOrig = true
			if len(r.Suggestions) != 2*generation.ExpectedCandidatesPerPlatform {
				t.Fatalf("original request suggestions changed: got %d, want %d", len(r.Suggestions), 2*generation.ExpectedCandidatesPerPlatform)
			}
			// The approval recorded before regeneration survives unchanged.
			foundApproved := false
			for _, s := range r.Suggestions {
				if s.ID == approved.ID {
					foundApproved = true
					if s.Approval != "approved" {
						t.Errorf("approved suggestion %d approval = %q after regeneration; earlier review decisions must be preserved", s.ID, s.Approval)
					}
				}
			}
			if !foundApproved {
				t.Fatalf("approved suggestion %d missing from original request in detail", approved.ID)
			}
		case regenBody.Request.ID:
			sawNew = true
			if len(r.Suggestions) != generation.ExpectedCandidatesPerPlatform {
				t.Fatalf("regenerated request suggestions = %d, want %d", len(r.Suggestions), generation.ExpectedCandidatesPerPlatform)
			}
			for _, s := range r.Suggestions {
				if s.Platform != "x" {
					t.Errorf("regenerated suggestion platform = %q, want x", s.Platform)
				}
			}
		}
	}
	if !sawOrig {
		t.Fatalf("original request %d missing from detail", firstRequestID)
	}
	if !sawNew {
		t.Fatalf("regenerated request %d missing from detail", regenBody.Request.ID)
	}

	// 4. Still exactly one article row — regeneration never creates an article.
	var articleCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM articles WHERE id = ?`, firstBody.ArticleID).Scan(&articleCount); err != nil {
		t.Fatal(err)
	}
	if articleCount != 1 {
		t.Fatalf("expected 1 article row, got %d", articleCount)
	}
	var totalArticles int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM articles`).Scan(&totalArticles); err != nil {
		t.Fatal(err)
	}
	if totalArticles != 1 {
		t.Fatalf("regeneration must not create articles; total articles = %d", totalArticles)
	}
}

// TestRegenerateFlow_UnknownArticleID proves the unknown-article-id path at the
// wired level: a regeneration against an id that does not exist returns a clear
// 404 and creates nothing.
func TestRegenerateFlow_UnknownArticleID(t *testing.T) {
	h := newHarness(t)

	rec := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleId": 99999,
		"platforms": []string{"x"},
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown article id, got %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	decode(t, rec, &errBody)
	if errBody.Error == "" {
		t.Fatal("expected a clear error message")
	}

	var reqCount, sugCount, articleCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM content_generation_requests`).Scan(&reqCount); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM post_suggestions`).Scan(&sugCount); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM articles`).Scan(&articleCount); err != nil {
		t.Fatal(err)
	}
	if reqCount != 0 || sugCount != 0 || articleCount != 0 {
		t.Fatalf("unknown article id must create nothing: requests=%d suggestions=%d articles=%d", reqCount, sugCount, articleCount)
	}
}

// TestRegenerateFlow_Validation covers the regeneration input-validation
// branches: a non-positive article id, an empty platform list, and an unknown
// platform each yield 400, before any persistence.
func TestRegenerateFlow_Validation(t *testing.T) {
	h := newHarness(t)

	// Seed one real article to point a valid regeneration at.
	seed := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl": "https://blog.example.com/seed", "articleContent": "body",
		"platforms": []string{"x"},
	})
	if seed.Code != http.StatusOK {
		t.Fatalf("seed: %d %s", seed.Code, seed.Body.String())
	}
	var seedBody struct {
		ArticleID int64 `json:"articleId"`
	}
	decode(t, seed, &seedBody)

	cases := []struct {
		name string
		body map[string]any
	}{
		{"non-positive article id", map[string]any{"articleId": 0, "platforms": []string{"x"}}},
		{"no platforms", map[string]any{"articleId": seedBody.ArticleID}},
		{"bad platform", map[string]any{"articleId": seedBody.ArticleID, "platforms": []string{"myspace"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := h.do(t, http.MethodPost, "/api/generation-requests", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// --- History list --------------------------------------------------------

// TestArticleHistory_EmptyUntilRequest locks in two history-list guarantees
// at the wired level: the list starts empty (no articles have been run through
// Nomi yet), and it reflects a newly created request on the very next read —
// no server restart, no caching. It also confirms an article appears only once
// a request targets it, which is what scopes the list to "articles that have
// ever had a Content Generation Request."
func TestArticleHistory_EmptyUntilRequest(t *testing.T) {
	h := newHarness(t)

	// Fresh database: nothing has been run through Nomi yet.
	first := getHistory(t, h)
	if len(first.Articles) != 0 {
		t.Fatalf("expected empty history, got %d entries", len(first.Articles))
	}

	// Create one article with a request, then re-read — the list must reflect
	// it live, on the same server instance.
	create := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/first",
		"articleContent": "body",
		"platforms":      []string{"x"},
	})
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		ArticleID int64 `json:"articleId"`
	}
	decode(t, create, &created)

	second := getHistory(t, h)
	if len(second.Articles) != 1 {
		t.Fatalf("expected 1 history entry after a request, got %d", len(second.Articles))
	}
	if second.Articles[0].ID != created.ArticleID {
		t.Errorf("history entry id = %d, want %d", second.Articles[0].ID, created.ArticleID)
	}
}

// TestArticleHistory_DedupsAndSummarizes is the headline acceptance criterion
// for this issue, end to end through the wired handler: an article targeted by
// multiple Content Generation Requests (a regeneration) appears exactly once,
// and its summary aggregates across every request — total suggestions, the
// distinct platforms targeted, the request count, and an approval the user
// recorded. The list is ordered most-recent-activity first.
func TestArticleHistory_DedupsAndSummarizes(t *testing.T) {
	h := newHarness(t)

	// Article A: first request across both platforms.
	firstA := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/a",
		"articleContent": "body a",
		"platforms":      []string{"linkedin", "x"},
	})
	if firstA.Code != http.StatusOK {
		t.Fatalf("first a: %d %s", firstA.Code, firstA.Body.String())
	}
	var firstABody struct {
		ArticleID   int64                  `json:"articleId"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, firstA, &firstABody)
	// Approve two of A's first-request suggestions so the summary's approved
	// count is non-zero and provably aggregates across suggestions.
	for i := 0; i < 2 && i < len(firstABody.Suggestions); i++ {
		rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/suggestions/%d/approval", firstABody.Suggestions[i].ID), map[string]any{"approval": "approved"})
		if rec.Code != http.StatusOK {
			t.Fatalf("approve #%d: %d %s", i, rec.Code, rec.Body.String())
		}
	}

	// Article B: a single request for one platform.
	firstB := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/b",
		"articleContent": "body b",
		"platforms":      []string{"x"},
	})
	if firstB.Code != http.StatusOK {
		t.Fatalf("first b: %d %s", firstB.Code, firstB.Body.String())
	}
	var firstBBody struct {
		ArticleID int64 `json:"articleId"`
	}
	decode(t, firstB, &firstBBody)

	// Regenerate A (a SECOND request against the same article). A must still
	// appear exactly once in the history, now summarizing both requests.
	regenA := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleId": firstABody.ArticleID,
		"platforms": []string{"x"},
	})
	if regenA.Code != http.StatusOK {
		t.Fatalf("regen a: %d %s", regenA.Code, regenA.Body.String())
	}

	history := getHistory(t, h)
	if len(history.Articles) != 2 {
		t.Fatalf("expected 2 distinct articles in history, got %d", len(history.Articles))
	}

	byID := map[int64]historyEntry{}
	for _, e := range history.Articles {
		byID[e.ID] = e
	}
	aEntry, aOK := byID[firstABody.ArticleID]
	bEntry, bOK := byID[firstBBody.ArticleID]
	if !aOK {
		t.Fatal("article A missing from history")
	}
	if !bOK {
		t.Fatal("article B missing from history")
	}

	// A aggregates across both its requests: 2 requests, both platforms
	// targeted, and 3*N total suggestions (2*N from the first + N from the
	// regeneration).
	if aEntry.RequestCount != 2 {
		t.Errorf("A requestCount = %d, want 2 (a regeneration must not add a row)", aEntry.RequestCount)
	}
	wantTotal := 3 * generation.ExpectedCandidatesPerPlatform
	if aEntry.SuggestionTotal != wantTotal {
		t.Errorf("A suggestionTotal = %d, want %d", aEntry.SuggestionTotal, wantTotal)
	}
	if aEntry.ApprovedCount != 2 {
		t.Errorf("A approvedCount = %d, want 2", aEntry.ApprovedCount)
	}
	if got, want := platformSet(aEntry.Platforms), (map[string]bool{"linkedin": true, "x": true}); !samePlatforms(got, want) {
		t.Errorf("A platforms = %v, want linkedin+x", aEntry.Platforms)
	}

	// B: 1 request, 1 platform, N suggestions, nothing approved.
	if bEntry.RequestCount != 1 {
		t.Errorf("B requestCount = %d, want 1", bEntry.RequestCount)
	}
	if bEntry.SuggestionTotal != generation.ExpectedCandidatesPerPlatform {
		t.Errorf("B suggestionTotal = %d, want %d", bEntry.SuggestionTotal, generation.ExpectedCandidatesPerPlatform)
	}
	if bEntry.ApprovedCount != 0 {
		t.Errorf("B approvedCount = %d, want 0", bEntry.ApprovedCount)
	}
	if got := platformSet(bEntry.Platforms); !samePlatforms(got, map[string]bool{"x": true}) {
		t.Errorf("B platforms = %v, want x only", bEntry.Platforms)
	}

	// Most-recent-activity first: A's regeneration is the newest request, so A
	// leads the list.
	if history.Articles[0].ID != firstABody.ArticleID {
		t.Errorf("expected article A (most recent activity) first, got id %d; order %v", history.Articles[0].ID, entryIDs(history.Articles))
	}
}

// --- Content Inbox ------------------------------------------------------

// TestContentInbox_EmptyUntilPending locks in the two baseline guarantees for
// the inbox at the wired level: it starts empty (nothing has been generated
// yet), and it reflects a newly created request — whose suggestions all start
// pending — on the very next read, with no server restart. An empty inbox is
// represented as an empty array, never null, so the frontend renders a clear
// empty state rather than a blank page.
func TestContentInbox_EmptyUntilPending(t *testing.T) {
	h := newHarness(t)

	first := getInbox(t, h)
	if first.Articles == nil {
		t.Fatal("expected non-nil empty articles slice, got nil")
	}
	if len(first.Articles) != 0 {
		t.Fatalf("expected empty inbox, got %d entries", len(first.Articles))
	}

	create := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/first",
		"articleContent": "body",
		"platforms":      []string{"x"},
	})
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		ArticleID int64 `json:"articleId"`
	}
	decode(t, create, &created)

	second := getInbox(t, h)
	if len(second.Articles) != 1 {
		t.Fatalf("expected 1 inbox entry after a request, got %d", len(second.Articles))
	}
	if second.Articles[0].ID != created.ArticleID {
		t.Errorf("inbox entry id = %d, want %d", second.Articles[0].ID, created.ArticleID)
	}
	if len(second.Articles[0].Suggestions) != generation.ExpectedCandidatesPerPlatform {
		t.Errorf("inbox entry nested suggestions = %d, want %d", len(second.Articles[0].Suggestions), generation.ExpectedCandidatesPerPlatform)
	}
}

// TestContentInbox_FiltersToPendingAndOrdersByActivity is the headline
// acceptance criterion for this issue, end to end through the wired handler:
// an article appears ONLY if it has at least one pending Post Suggestion, and
// it carries ONLY those pending suggestions (approved/rejected are excluded
// from the nested list). An article whose suggestions were all decided —
// approved OR rejected — never appears. The list is ordered most-recent-activity
// first, sharing the history list's definition of activity.
func TestContentInbox_FiltersToPendingAndOrdersByActivity(t *testing.T) {
	h := newHarness(t)

	// A: both platforms, all pending. Should appear carrying every candidate.
	createA := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/a",
		"articleContent": "body a",
		"platforms":      []string{"linkedin", "x"},
	})
	if createA.Code != http.StatusOK {
		t.Fatalf("create a: %d %s", createA.Code, createA.Body.String())
	}
	var aBody struct {
		ArticleID int64 `json:"articleId"`
	}
	decode(t, createA, &aBody)

	// B: single platform, then APPROVE every suggestion. Must NOT appear.
	createB := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/b",
		"articleContent": "body b",
		"platforms":      []string{"x"},
	})
	if createB.Code != http.StatusOK {
		t.Fatalf("create b: %d %s", createB.Code, createB.Body.String())
	}
	var bBody struct {
		ArticleID   int64                  `json:"articleId"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, createB, &bBody)
	for _, s := range bBody.Suggestions {
		rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/suggestions/%d/approval", s.ID), map[string]any{"approval": "approved"})
		if rec.Code != http.StatusOK {
			t.Fatalf("approve b: %d %s", rec.Code, rec.Body.String())
		}
	}

	// C: single platform, then REJECT every suggestion. Must NOT appear.
	createC := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/c",
		"articleContent": "body c",
		"platforms":      []string{"x"},
	})
	if createC.Code != http.StatusOK {
		t.Fatalf("create c: %d %s", createC.Code, createC.Body.String())
	}
	var cBody struct {
		ArticleID   int64                  `json:"articleId"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, createC, &cBody)
	for _, s := range cBody.Suggestions {
		rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/suggestions/%d/approval", s.ID), map[string]any{"approval": "rejected"})
		if rec.Code != http.StatusOK {
			t.Fatalf("reject c: %d %s", rec.Code, rec.Body.String())
		}
	}

	// D: single platform, approve ONE, leave the rest pending. Must appear with
	// only the pending ones nested (the approved one excluded).
	createD := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/d",
		"articleContent": "body d",
		"platforms":      []string{"x"},
	})
	if createD.Code != http.StatusOK {
		t.Fatalf("create d: %d %s", createD.Code, createD.Body.String())
	}
	var dBody struct {
		ArticleID   int64                  `json:"articleId"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, createD, &dBody)
	dApproved := dBody.Suggestions[0]
	approve := h.do(t, http.MethodPut, fmt.Sprintf("/api/suggestions/%d/approval", dApproved.ID), map[string]any{"approval": "approved"})
	if approve.Code != http.StatusOK {
		t.Fatalf("approve d: %d %s", approve.Code, approve.Body.String())
	}

	// Regenerate A so A's most recent activity is the newest request of the
	// bunch — A must lead the inbox.
	regenA := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleId": aBody.ArticleID,
		"platforms": []string{"x"},
	})
	if regenA.Code != http.StatusOK {
		t.Fatalf("regen a: %d %s", regenA.Code, regenA.Body.String())
	}

	inbox := getInbox(t, h)
	byID := map[int64]inboxArticle{}
	for _, e := range inbox.Articles {
		byID[e.ID] = e
	}

	// Only A and D appear — B (all approved) and C (all rejected) are excluded.
	if len(inbox.Articles) != 2 {
		t.Fatalf("expected exactly A and D in the inbox, got %d entries (ids %v)", len(inbox.Articles), inboxArticleIDs(inbox.Articles))
	}
	if _, ok := byID[aBody.ArticleID]; !ok {
		t.Error("article A (pending) missing from inbox")
	}
	if _, ok := byID[dBody.ArticleID]; !ok {
		t.Error("article D (mixed) missing from inbox")
	}
	if _, ok := byID[bBody.ArticleID]; ok {
		t.Error("article B (all approved) must NOT appear in the inbox")
	}
	if _, ok := byID[cBody.ArticleID]; ok {
		t.Error("article C (all rejected) must NOT appear in the inbox")
	}

	// A nests ALL its pending suggestions across BOTH requests (the regen added
	// N more x candidates), every one pending, none approved/rejected leaking in.
	aEntry := byID[aBody.ArticleID]
	wantAPending := 3 * generation.ExpectedCandidatesPerPlatform
	if aEntry.PendingCount != wantAPending {
		t.Errorf("A pendingCount = %d, want %d", aEntry.PendingCount, wantAPending)
	}
	if len(aEntry.Suggestions) != wantAPending {
		t.Errorf("A nested suggestions = %d, want %d", len(aEntry.Suggestions), wantAPending)
	}
	for _, s := range aEntry.Suggestions {
		if s.Approval != "pending" {
			t.Errorf("A nested suggestion %d approval = %q, want pending (inbox must not nest decided suggestions)", s.ID, s.Approval)
		}
	}

	// D nests ONLY its pending suggestions — the approved one is excluded.
	dEntry := byID[dBody.ArticleID]
	wantDPending := generation.ExpectedCandidatesPerPlatform - 1
	if dEntry.PendingCount != wantDPending {
		t.Errorf("D pendingCount = %d, want %d (the approved suggestion must be excluded)", dEntry.PendingCount, wantDPending)
	}
	if len(dEntry.Suggestions) != wantDPending {
		t.Errorf("D nested suggestions = %d, want %d", len(dEntry.Suggestions), wantDPending)
	}
	for _, s := range dEntry.Suggestions {
		if s.ID == dApproved.ID {
			t.Errorf("approved suggestion %d must not be nested in the inbox", dApproved.ID)
		}
		if s.Approval != "pending" {
			t.Errorf("D nested suggestion %d approval = %q, want pending", s.ID, s.Approval)
		}
	}

	// Most-recent-activity first: A's regeneration is the newest request, so A
	// leads the list.
	if inbox.Articles[0].ID != aBody.ArticleID {
		t.Errorf("expected article A (most recent activity) first, got id %d; order %v", inbox.Articles[0].ID, inboxArticleIDs(inbox.Articles))
	}
}

// TestContentInbox_EditRePendsSurfaces proves the inbox reflects CURRENT
// pending state, not a historical decision: an article whose suggestions were
// all approved (and so absent from the inbox) re-enters the inbox the moment
// one of them is edited, because editing a suggestion resets its approval back
// to pending. That re-pended suggestion is the one nested.
func TestContentInbox_EditRePendsSurfaces(t *testing.T) {
	h := newHarness(t)

	create := h.do(t, http.MethodPost, "/api/generation-requests", map[string]any{
		"articleUrl":     "https://blog.example.com/edit",
		"articleContent": "body",
		"platforms":      []string{"x"},
	})
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		ArticleID   int64                  `json:"articleId"`
		Suggestions []generationSuggestion `json:"suggestions"`
	}
	decode(t, create, &created)

	// Approve everything → the article drops out of the inbox.
	for _, s := range created.Suggestions {
		rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/suggestions/%d/approval", s.ID), map[string]any{"approval": "approved"})
		if rec.Code != http.StatusOK {
			t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
		}
	}
	if inbox := getInbox(t, h); len(inbox.Articles) != 0 {
		t.Fatalf("fully-approved article must be absent from the inbox, got %d entries", len(inbox.Articles))
	}

	// Edit one suggestion → its approval resets to pending → the article
	// re-enters the inbox carrying exactly that one re-pended suggestion.
	target := created.Suggestions[0]
	edit := h.do(t, http.MethodPut, fmt.Sprintf("/api/suggestions/%d/text", target.ID), map[string]any{"body": "edited back into review"})
	if edit.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", edit.Code, edit.Body.String())
	}

	inbox := getInbox(t, h)
	if len(inbox.Articles) != 1 {
		t.Fatalf("expected the article to re-enter the inbox after an edit, got %d entries", len(inbox.Articles))
	}
	entry := inbox.Articles[0]
	if entry.ID != created.ArticleID {
		t.Errorf("inbox entry id = %d, want %d", entry.ID, created.ArticleID)
	}
	if entry.PendingCount != 1 {
		t.Errorf("pendingCount = %d, want 1 (only the edited suggestion re-pends)", entry.PendingCount)
	}
	if len(entry.Suggestions) != 1 || entry.Suggestions[0].ID != target.ID {
		t.Errorf("nested suggestions = %+v, want only the edited suggestion %d", entry.Suggestions, target.ID)
	}
	if entry.Suggestions[0].Approval != "pending" {
		t.Errorf("re-pended suggestion approval = %q, want pending", entry.Suggestions[0].Approval)
	}
}

// --- Content Suggestions -------------------------------------------------

// contentSuggestionResponse mirrors inspiration.generateResponse. Each item
// carries its text and its type discriminant; the wired test asserts the type
// is one of the four known kinds.
type contentSuggestionResponse struct {
	Suggestions []struct {
		Text string `json:"text"`
		Type string `json:"type"`
	} `json:"suggestions"`
}

// TestContentSuggestions_ReturnsBatch is the headline acceptance criterion for
// this issue, end to end through the wired handler: POST /api/content-suggestions
// returns a flat batch of distinct Content Suggestion strings with no Article
// input, and persists nothing — there is no Content Suggestion table to write,
// and the existing Post Suggestion / request tables are likewise untouched by a
// Content Suggestion call.
func TestContentSuggestions_ReturnsBatch(t *testing.T) {
	h := newHarness(t)

	rec := h.do(t, http.MethodPost, "/api/content-suggestions", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var body contentSuggestionResponse
	decode(t, rec, &body)
	if len(body.Suggestions) != inspiration.BatchSize {
		t.Fatalf("expected %d suggestions, got %d (%v)", inspiration.BatchSize, len(body.Suggestions), body.Suggestions)
	}
	validTypes := map[string]bool{}
	for _, ty := range inspiration.AllTypes() {
		validTypes[string(ty)] = true
	}
	seen := map[string]struct{}{}
	for i, s := range body.Suggestions {
		if s.Text == "" {
			t.Errorf("suggestion %d text is empty", i)
		}
		if !validTypes[s.Type] {
			t.Errorf("suggestion %d type = %q, want one of the four known kinds", i, s.Type)
		}
		if _, ok := seen[s.Text]; ok {
			t.Errorf("suggestion %d %q is a duplicate", i, s.Text)
		}
		seen[s.Text] = struct{}{}
	}

	// Nothing is persisted by a Content Suggestion call: no Post Suggestions or
	// Content Generation Requests exist (the two persistence points in the
	// system), proving the "persists nothing" criterion at the wired level.
	var sugCount, reqCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM post_suggestions`).Scan(&sugCount); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM content_generation_requests`).Scan(&reqCount); err != nil {
		t.Fatal(err)
	}
	if sugCount != 0 || reqCount != 0 {
		t.Fatalf("content-suggestion call must persist nothing: suggestions=%d requests=%d", sugCount, reqCount)
	}
}

// TestContentSuggestions_FailureReturns500 proves the error contract at the
// wired level: when generation fails (Ollama down, here), the endpoint answers
// a clear 500 with a non-empty error message, so the frontend can surface it
// and keep the previous batch visible.
func TestContentSuggestions_FailureReturns500(t *testing.T) {
	h := newHarness(t)
	h.insp.err = errors.New("ollama: connection refused")

	rec := h.do(t, http.MethodPost, "/api/content-suggestions", map[string]any{})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on generation failure, got %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	decode(t, rec, &errBody)
	if errBody.Error == "" {
		t.Fatal("expected a clear error message")
	}
}

// TestContentSuggestions_RejectsDuplicateBatch confirms a malformed batch (a
// duplicate) is rejected with a clear 500 through the wired handler, rather
// than silently shipped to the frontend.
func TestContentSuggestions_RejectsDuplicateBatch(t *testing.T) {
	h := newHarness(t)
	dup := make([]inspiration.Suggestion, inspiration.BatchSize)
	for i := range dup {
		dup[i] = inspiration.Suggestion{Text: "the same idea", Type: inspiration.Topic}
	}
	h.insp.override = true
	h.insp.out = dup

	rec := h.do(t, http.MethodPost, "/api/content-suggestions", map[string]any{})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 for a duplicate batch, got %d %s", rec.Code, rec.Body.String())
	}
}

// TestContentSuggestions_RejectsInvalidType confirms a batch carrying an item
// whose type is not one of the four known kinds is rejected with a clear 500
// through the wired handler, rather than shipping an unknown column to the
// frontend. (The Ollama schema's enum should already prevent this; the service
// check is the defense in depth that does not trust the model output.)
func TestContentSuggestions_RejectsInvalidType(t *testing.T) {
	h := newHarness(t)
	out := make([]inspiration.Suggestion, inspiration.BatchSize)
	types := inspiration.AllTypes()
	for i := range out {
		out[i] = inspiration.Suggestion{Text: fmt.Sprintf("idea %d", i), Type: types[i%len(types)]}
	}
	out[0].Type = "diatribe" // not one of topic/hook/angle/question
	h.insp.override = true
	h.insp.out = out

	rec := h.do(t, http.MethodPost, "/api/content-suggestions", map[string]any{})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 for an invalid suggestion type, got %d %s", rec.Code, rec.Body.String())
	}
}

// --- helpers for the read model shape -------------------------------------

type generationSuggestion struct {
	ID        int64  `json:"id"`
	RequestID int64  `json:"requestId"`
	Platform  string `json:"platform"`
	Body      string `json:"body"`
	Approval  string `json:"approval"`
}

type detailResponse struct {
	Article struct {
		ID     int64  `json:"id"`
		URL    string `json:"url"`
		Title  string `json:"title"`
		Source string `json:"source"`
	} `json:"article"`
	Requests []struct {
		ID          int64                  `json:"id"`
		Suggestions []generationSuggestion `json:"suggestions"`
	} `json:"requests"`
}

func getDetail(t *testing.T, h *harness, id int64) detailResponse {
	t.Helper()
	rec := h.do(t, http.MethodGet, fmt.Sprintf("/api/articles/%d", id), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET detail: %d %s", rec.Code, rec.Body.String())
	}
	var d detailResponse
	decode(t, rec, &d)
	return d
}

// historyEntry is one row of GET /api/articles — a summarized article in the
// history list. It mirrors query.articleSummaryJSON.
type historyEntry struct {
	ID              int64    `json:"id"`
	URL             string   `json:"url"`
	Title           string   `json:"title"`
	Source          string   `json:"source"`
	CreatedAt       string   `json:"createdAt"`
	RequestCount    int      `json:"requestCount"`
	SuggestionTotal int      `json:"suggestionTotal"`
	ApprovedCount   int      `json:"approvedCount"`
	RejectedCount   int      `json:"rejectedCount"`
	PendingCount    int      `json:"pendingCount"`
	Platforms       []string `json:"platforms"`
	LastActivityAt  string   `json:"lastActivityAt"`
}

func getHistory(t *testing.T, h *harness) struct {
	Articles []historyEntry `json:"articles"`
} {
	t.Helper()
	rec := h.do(t, http.MethodGet, "/api/articles", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET history: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Articles []historyEntry `json:"articles"`
	}
	decode(t, rec, &out)
	return out
}

func entryIDs(in []historyEntry) []int64 {
	out := make([]int64, len(in))
	for i, e := range in {
		out[i] = e.ID
	}
	return out
}

// inboxArticle is one card of GET /api/inbox — an article plus only its pending
// suggestions. It mirrors query.inboxArticleJSON.
type inboxArticle struct {
	ID           int64                  `json:"id"`
	URL          string                 `json:"url"`
	Title        string                 `json:"title"`
	Source       string                 `json:"source"`
	CreatedAt    string                 `json:"createdAt"`
	PendingCount int                    `json:"pendingCount"`
	Suggestions  []generationSuggestion `json:"suggestions"`
}

func getInbox(t *testing.T, h *harness) struct {
	Articles []inboxArticle `json:"articles"`
} {
	t.Helper()
	rec := h.do(t, http.MethodGet, "/api/inbox", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET inbox: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Articles []inboxArticle `json:"articles"`
	}
	decode(t, rec, &out)
	return out
}

func inboxArticleIDs(in []inboxArticle) []int64 {
	out := make([]int64, len(in))
	for i, e := range in {
		out[i] = e.ID
	}
	return out
}

func platformSet(in []string) map[string]bool {
	out := make(map[string]bool, len(in))
	for _, p := range in {
		out[p] = true
	}
	return out
}

func samePlatforms(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// --- Job Offer Capture ---------------------------------------------------

// jobOfferRecord mirrors joboffer.jobOfferJSON — the wire shape both POST
// /api/job-offers and GET /api/job-offers/{id} return.
type jobOfferRecord struct {
	ID          int64  `json:"id"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Company     string `json:"company"`
	Location    string `json:"location"`
	Description string `json:"description"`
	CreatedAt   string `json:"createdAt"`
}

// TestJobOfferCapture_HappyPath is the headline capture contract end to end
// through the wired handler: POST /api/job-offers {url} runs Capture and returns
// a Job Offer carrying the captured fields, and GET /api/job-offers/{id} returns
// the same record. This is the wired proof of the URL-in, structured-Job-Offer-
// out pipeline that today's stub keeps buildable and tested.
func TestJobOfferCapture_HappyPath(t *testing.T) {
	h := newHarness(t)

	rec := h.do(t, http.MethodPost, "/api/job-offers", map[string]any{
		"url": "https://jobs.example.com/a",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create status = %d, body %s", rec.Code, rec.Body.String())
	}
	var created jobOfferRecord
	decode(t, rec, &created)
	if created.ID == 0 {
		t.Fatal("expected a non-zero id")
	}
	if created.URL != "https://jobs.example.com/a" {
		t.Errorf("url = %q", created.URL)
	}
	if created.Title != "Senior Backend Engineer" || created.Company != "Acme" {
		t.Errorf("captured fields not stored: %+v", created)
	}

	// GET the detail — the read model the detail page renders.
	detail := h.do(t, http.MethodGet, fmt.Sprintf("/api/job-offers/%d", created.ID), nil)
	if detail.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body %s", detail.Code, detail.Body.String())
	}
	var got jobOfferRecord
	decode(t, detail, &got)
	if got.ID != created.ID || got.Title != created.Title || got.Company != created.Company {
		t.Fatalf("detail mismatch: got %+v, want %+v", got, created)
	}
}

// TestJobOfferCapture_DedupsURL proves the upsert-by-URL dedup guarantee at the
// wired level: capturing the same URL twice reuses the same id and never creates
// a second row — mirroring article's behaviour, exactly as CONTEXT.md requires
// for Job Offer Capture.
func TestJobOfferCapture_DedupsURL(t *testing.T) {
	h := newHarness(t)

	first := h.do(t, http.MethodPost, "/api/job-offers", map[string]any{
		"url": "https://jobs.example.com/same",
	})
	if first.Code != http.StatusOK {
		t.Fatalf("first: %d %s", first.Code, first.Body.String())
	}
	var firstBody jobOfferRecord
	decode(t, first, &firstBody)

	second := h.do(t, http.MethodPost, "/api/job-offers", map[string]any{
		"url": "https://jobs.example.com/same",
	})
	if second.Code != http.StatusOK {
		t.Fatalf("second: %d %s", second.Code, second.Body.String())
	}
	var secondBody jobOfferRecord
	decode(t, second, &secondBody)

	if secondBody.ID != firstBody.ID {
		t.Fatalf("same URL should reuse id: first=%d second=%d", firstBody.ID, secondBody.ID)
	}

	// Exactly one job_offers row exists.
	var n int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offers WHERE url = ?`, "https://jobs.example.com/same").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected 1 job_offers row, got %d", n)
	}
}

// TestJobOfferCapture_NotConfiguredPersistsNothing proves the failed-Capture rule
// at the wired level, using the real not-configured sentinel the default client
// produces: the response is a clear, distinguishable 500 carrying the message,
// and nothing is written — no job_offers row.
func TestJobOfferCapture_NotConfiguredPersistsNothing(t *testing.T) {
	h := newHarness(t)
	// Drive the exact failure shape the default (not-configured) client emits
	// today, through the same wired handler main registers.
	h.fetcher.err = joboffer.ErrBrightDataNotConfigured

	rec := h.do(t, http.MethodPost, "/api/job-offers", map[string]any{
		"url": "https://jobs.example.com/x",
	})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when capture fails, got %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	decode(t, rec, &errBody)
	if !strings.Contains(errBody.Error, "BrightData is not configured") {
		t.Fatalf("error = %q, want it to mention BrightData is not configured", errBody.Error)
	}

	// Nothing persisted.
	var n int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offers`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("a failed capture must persist nothing, got %d rows", n)
	}
}

// TestJobOfferCapture_Validation covers the input-validation branches at the
// wired level: a missing URL and a malformed body each yield 400 before any
// capture is attempted.
func TestJobOfferCapture_Validation(t *testing.T) {
	h := newHarness(t)

	cases := []struct {
		name string
		body any
	}{
		{"missing url", map[string]any{}},
		{"whitespace url", map[string]any{"url": "  "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := h.do(t, http.MethodPost, "/api/job-offers", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d %s", rec.Code, rec.Body.String())
			}
		})
	}

	// Malformed JSON body — sent raw, bypassing the harness's marshal helper.
	req := httptest.NewRequest(http.MethodPost, "/api/job-offers", bytes.NewReader([]byte(`{not json`)))
	req.Header.Set("Content-Type", "application/json")
	recMalformed := httptest.NewRecorder()
	h.mux.ServeHTTP(recMalformed, req)
	if recMalformed.Code != http.StatusBadRequest {
		t.Fatalf("malformed: want 400, got %d %s", recMalformed.Code, recMalformed.Body.String())
	}
}

// TestJobOfferDetail_NotFound proves the wired detail endpoint answers a clear
// 404 for an unknown id.
func TestJobOfferDetail_NotFound(t *testing.T) {
	h := newHarness(t)
	rec := h.do(t, http.MethodGet, "/api/job-offers/99999", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d %s", rec.Code, rec.Body.String())
	}
}

// --- Job Offer Match -----------------------------------------------------

// matchCandidate mirrors jobmatch.candidateJSON — one ranked entry in a Match.
type matchCandidate struct {
	ID        int64  `json:"id"`
	Rank      int    `json:"rank"`
	Variant   string `json:"variant"`
	FitLevel  string `json:"fitLevel"`
	Rationale string `json:"rationale"`
}

type matchRecord struct {
	ID         int64            `json:"id"`
	JobOfferID int64            `json:"jobOfferId"`
	Candidates []matchCandidate `json:"candidates"`
	CreatedAt  string           `json:"createdAt"`
}

// captureOfferForMatch is a helper that captures a Job Offer through the wired
// stack and returns its id, so a match test has a real offer to point at. It
// uses the succeeding stubs the harness wires by default.
func captureOfferForMatch(t *testing.T, h *harness, url string) int64 {
	t.Helper()
	rec := h.do(t, http.MethodPost, "/api/job-offers", map[string]any{"url": url})
	if rec.Code != http.StatusOK {
		t.Fatalf("capture offer: %d %s", rec.Code, rec.Body.String())
	}
	var offer jobOfferRecord
	decode(t, rec, &offer)
	return offer.ID
}

// TestJobMatch_HappyPath is the headline match contract end to end through the
// wired handler: POST /api/job-offers/{id}/matches runs one Match and returns
// its ranked candidates, one per eligible Variant, each carrying a qualitative
// fit level. The draft Variant never appears among them.
func TestJobMatch_HappyPath(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/match-a")

	rec := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/matches", offerID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create match: %d %s", rec.Code, rec.Body.String())
	}
	var m matchRecord
	decode(t, rec, &m)
	if m.ID == 0 {
		t.Fatal("expected a non-zero match id")
	}
	if m.JobOfferID != offerID {
		t.Errorf("jobOfferId = %d, want %d", m.JobOfferID, offerID)
	}
	// The eligible set is the two real Variants; the draft is excluded, so the
	// ranking carries exactly two candidates.
	if len(m.Candidates) != 2 {
		t.Fatalf("expected 2 candidates (draft excluded), got %d", len(m.Candidates))
	}
	for i, c := range m.Candidates {
		if c.Rank != i+1 {
			t.Errorf("candidate %d rank = %d, want %d", i, c.Rank, i+1)
		}
		switch c.FitLevel {
		case "strong", "moderate", "weak":
		default:
			t.Errorf("candidate %d fitLevel = %q, want one of strong/moderate/weak (never a score)", i, c.FitLevel)
		}
		if c.Variant == "not_yet_real" {
			t.Errorf("candidate %d is the draft Variant, which must never be ranked", i)
		}
		if c.Rationale == "" {
			t.Errorf("candidate %d has an empty rationale", i)
		}
	}

	// Exactly one match row and two candidate rows on disk.
	var matchCount, candCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offer_matches WHERE job_offer_id = ?`, offerID).Scan(&matchCount); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offer_match_candidates WHERE match_id = ?`, m.ID).Scan(&candCount); err != nil {
		t.Fatal(err)
	}
	if matchCount != 1 || candCount != 2 {
		t.Fatalf("on disk: matches=%d candidates=%d, want 1 and 2", matchCount, candCount)
	}
}

// TestJobMatch_RerunKeepsOldMatches proves the headline "re-Match coexists"
// acceptance criterion at the wired level: running Match twice on the same Job
// Offer creates two distinct Match records, and the earlier one's candidates are
// untouched and still retrievable via GET /api/job-offers/{id}/matches — most
// recent first.
func TestJobMatch_RerunKeepsOldMatches(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/match-rerun")

	firstRec := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/matches", offerID), nil)
	if firstRec.Code != http.StatusOK {
		t.Fatalf("first match: %d %s", firstRec.Code, firstRec.Body.String())
	}
	var first matchRecord
	decode(t, firstRec, &first)

	// Change the model's mind for the second run so the two Matches are visibly
	// different (proving the first was not overwritten).
	h.matcher.override = true
	h.matcher.out = []jobmatch.Candidate{
		{Variant: "backend_engineer", FitLevel: jobmatch.FitWeak, Rationale: "changed mind"},
		{Variant: "platform_engineer", FitLevel: jobmatch.FitStrong, Rationale: "now strong"},
	}
	secondRec := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/matches", offerID), nil)
	if secondRec.Code != http.StatusOK {
		t.Fatalf("second match: %d %s", secondRec.Code, secondRec.Body.String())
	}
	var second matchRecord
	decode(t, secondRec, &second)
	if first.ID == second.ID {
		t.Fatal("re-match must create a NEW match record, not reuse the first")
	}

	// GET lists both, newest first, the older one's candidates intact.
	listRec := h.do(t, http.MethodGet, fmt.Sprintf("/api/job-offers/%d/matches", offerID), nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list matches: %d %s", listRec.Code, listRec.Body.String())
	}
	var list struct {
		Matches []matchRecord `json:"matches"`
	}
	decode(t, listRec, &list)
	if len(list.Matches) != 2 {
		t.Fatalf("expected 2 matches listed, got %d", len(list.Matches))
	}
	if list.Matches[0].ID != second.ID {
		t.Errorf("expected newest match (id %d) first, got id %d", second.ID, list.Matches[0].ID)
	}
	if list.Matches[1].ID != first.ID {
		t.Errorf("expected older match (id %d) second, got id %d", first.ID, list.Matches[1].ID)
	}
	if len(list.Matches[1].Candidates) != len(first.Candidates) {
		t.Errorf("older match candidates changed: got %d, want %d", len(list.Matches[1].Candidates), len(first.Candidates))
	}

	// Still exactly one job_offers row and two match rows on disk.
	var offerCount, matchCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offers WHERE id = ?`, offerID).Scan(&offerCount); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offer_matches WHERE job_offer_id = ?`, offerID).Scan(&matchCount); err != nil {
		t.Fatal(err)
	}
	if offerCount != 1 {
		t.Fatalf("re-match must not create job offers; total = %d", offerCount)
	}
	if matchCount != 2 {
		t.Fatalf("expected 2 match rows, got %d", matchCount)
	}
}

// TestJobMatch_UnknownOfferIs404 proves the unknown-offer path at the wired
// level: a match against an id that does not exist returns a clear 404 and
// creates nothing.
func TestJobMatch_UnknownOfferIs404(t *testing.T) {
	h := newHarness(t)

	rec := h.do(t, http.MethodPost, "/api/job-offers/99999/matches", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	decode(t, rec, &errBody)
	if errBody.Error == "" {
		t.Fatal("expected a clear error message")
	}

	var matchCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offer_matches`).Scan(&matchCount); err != nil {
		t.Fatal(err)
	}
	if matchCount != 0 {
		t.Fatalf("unknown offer must create nothing, got %d match rows", matchCount)
	}
}

// TestJobMatch_ModelFailureIs500AndPersistsNothing proves the failure contract
// at the wired level: when the model fails, the endpoint answers a clear 500 and
// nothing is written — no match row, no candidate rows.
func TestJobMatch_ModelFailureIs500AndPersistsNothing(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/match-fail")
	h.matcher.err = errors.New("ollama: connection refused")

	rec := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/matches", offerID), nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on model failure, got %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	decode(t, rec, &errBody)
	if errBody.Error == "" {
		t.Fatal("expected a clear error message")
	}

	var matchCount, candCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offer_matches`).Scan(&matchCount); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offer_match_candidates`).Scan(&candCount); err != nil {
		t.Fatal(err)
	}
	if matchCount != 0 || candCount != 0 {
		t.Fatalf("model failure must persist nothing: matches=%d candidates=%d", matchCount, candCount)
	}
}

// TestJobMatch_ListEmptyReturnsArray confirms a Job Offer with no Matches yet
// yields a 200 with an empty array (not null), so the frontend renders a clean
// empty state.
func TestJobMatch_ListEmptyReturnsArray(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/match-empty")

	rec := h.do(t, http.MethodGet, fmt.Sprintf("/api/job-offers/%d/matches", offerID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	// The body must be {"matches": []}, not {"matches": null}.
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"matches":[]`)) {
		t.Fatalf("expected an empty matches array, got %s", rec.Body.String())
	}
}

// --- Job Offer browse list (issue 007) ----------------------------------

// jobOfferSummaryRecord mirrors query.jobOfferSummaryJSON — one row of the
// /jobs browse list: a captured Job Offer plus a glance at its most recent
// Match (the top-fit Variant), when one has been run. The match-glance fields
// are omitted by the handler when no Match exists, so they decode as zero here.
type jobOfferSummaryRecord struct {
	ID          int64  `json:"id"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Company     string `json:"company"`
	Location    string `json:"location"`
	CreatedAt   string `json:"createdAt"`
	Matched     bool   `json:"matched"`
	TopVariant  string `json:"topVariant"`
	TopFitLevel string `json:"topFitLevel"`
	MatchedAt   string `json:"matchedAt"`
}

// TestJobOfferList_NewestFirstWithMatchGlance is the headline browse contract
// (issue 007) through the wired stack: GET /api/job-offers returns every
// captured Job Offer, most recently captured first, each carrying a glance at
// its most recent Match — and offers with no Match yet still appear, clearly
// unmatched, rather than being dropped.
func TestJobOfferList_NewestFirstWithMatchGlance(t *testing.T) {
	h := newHarness(t)
	// Capture two distinct offers; the first gets Matched, the second stays bare.
	matchedID := captureOfferForMatch(t, h, "https://jobs.example.com/browse-matched")
	bareID := captureOfferForMatch(t, h, "https://jobs.example.com/browse-bare")

	// Run one Match on the first offer. The default matcher stub ranks the two
	// real Variants cycling strong/moderate, so rank 1 (the top fit) is
	// backend_engineer / strong.
	if rec := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/matches", matchedID), nil); rec.Code != http.StatusOK {
		t.Fatalf("create match: %d %s", rec.Code, rec.Body.String())
	}

	rec := h.do(t, http.MethodGet, "/api/job-offers", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/job-offers: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		JobOffers []jobOfferSummaryRecord `json:"jobOffers"`
	}
	decode(t, rec, &body)
	if len(body.JobOffers) != 2 {
		t.Fatalf("expected both offers (matched + bare), got %d", len(body.JobOffers))
	}

	// Newest captured first: the bare offer was captured second (higher id), so
	// it leads the list.
	if body.JobOffers[0].ID != bareID {
		t.Errorf("expected newest-captured (id %d) first, got id %d", bareID, body.JobOffers[0].ID)
	}

	byID := map[int64]jobOfferSummaryRecord{}
	for _, o := range body.JobOffers {
		byID[o.ID] = o
	}

	bare := byID[bareID]
	if bare.Matched {
		t.Errorf("bare offer should be unmatched, got matched with topFit %q", bare.TopFitLevel)
	}
	if bare.TopVariant != "" || bare.TopFitLevel != "" {
		t.Errorf("bare offer should carry no match glance, got variant %q fit %q", bare.TopVariant, bare.TopFitLevel)
	}

	m := byID[matchedID]
	if !m.Matched {
		t.Fatal("matched offer should report matched=true")
	}
	if m.TopVariant != "backend_engineer" {
		t.Errorf("topVariant = %q, want backend_engineer", m.TopVariant)
	}
	if m.TopFitLevel != "strong" {
		t.Errorf("topFitLevel = %q, want strong", m.TopFitLevel)
	}
	if m.MatchedAt == "" {
		t.Error("matched offer should carry a matchedAt timestamp")
	}
}

// TestJobOfferList_EmptyReturnsArray confirms a fresh store yields
// {"jobOffers": []} (an array, not null) so the frontend renders the empty
// state rather than a null deref.
func TestJobOfferList_EmptyReturnsArray(t *testing.T) {
	h := newHarness(t)
	rec := h.do(t, http.MethodGet, "/api/job-offers", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"jobOffers":[]`)) {
		t.Fatalf("expected an empty jobOffers array, got %s", rec.Body.String())
	}
}

// --- Job Application -----------------------------------------------------

// applicationRecord mirrors jobapplication.applicationJSON — the wire shape
// POST /api/job-offers/{id}/applications, GET /api/job-applications/{id}, and
// PUT /api/job-applications/{id}/cover-letter all return.
type applicationRecord struct {
	ID            int64  `json:"id"`
	JobOfferID    int64  `json:"jobOfferId"`
	Variant       string `json:"variant"`
	CoverLetter   string `json:"coverLetter"`
	ResumePDFPath string `json:"resumePdfPath"`
	Status        string `json:"status"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

// applicationSummaryRecord mirrors query.jobApplicationSummaryJSON — one row
// of the Job Application tracker (GET /api/job-applications): a Job Application
// paired with its parent Job Offer's identity (title/company), the chosen
// Variant, and the current Status.
type applicationSummaryRecord struct {
	ID         int64  `json:"id"`
	JobOfferID int64  `json:"jobOfferId"`
	Variant    string `json:"variant"`
	Status     string `json:"status"`
	Title      string `json:"title"`
	Company    string `json:"company"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

// TestJobApplication_HappyPath is the headline commitment contract end to end
// through the wired handler: POST /api/job-offers/{id}/applications
// {variantName} creates a separate Job Application record at the drafted
// status, drafts a cover letter, builds the resume PDF, and GET returns the
// record with the letter text and the PDF path. The chosen Variant (a real one)
// is usable regardless of how it would have scored in a Match.
func TestJobApplication_HappyPath(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/apply-a")

	create := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/applications", offerID), map[string]any{
		"variantName": "backend_engineer",
	})
	if create.Code != http.StatusOK {
		t.Fatalf("create application: %d %s", create.Code, create.Body.String())
	}
	var created applicationRecord
	decode(t, create, &created)
	if created.ID == 0 {
		t.Fatal("expected a non-zero id")
	}
	if created.JobOfferID != offerID {
		t.Errorf("jobOfferId = %d, want %d", created.JobOfferID, offerID)
	}
	if created.Variant != "backend_engineer" {
		t.Errorf("variant = %q", created.Variant)
	}
	if created.Status != "drafted" {
		t.Errorf("status = %q, want drafted", created.Status)
	}
	if created.CoverLetter == "" {
		t.Error("expected a drafted cover letter")
	}
	if created.ResumePDFPath != "/fake/resume/backend_engineer.pdf" {
		t.Errorf("resumePdfPath = %q", created.ResumePDFPath)
	}
	// The cover letter was drafted against the chosen Variant, and the PDF
	// built for it.
	if h.coverLetter.lastVar != "backend_engineer" {
		t.Errorf("cover letter drafted for %q, want backend_engineer", h.coverLetter.lastVar)
	}
	if h.builder.lastVar != "backend_engineer" {
		t.Errorf("resume built for %q, want backend_engineer", h.builder.lastVar)
	}

	// Exactly one application row on disk; the Job Offer is untouched (the
	// application is a separate record, ADR 0003) and no second Job Offer was
	// created.
	var appCount, offerCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_applications WHERE job_offer_id = ?`, offerID).Scan(&appCount); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_offers WHERE id = ?`, offerID).Scan(&offerCount); err != nil {
		t.Fatal(err)
	}
	if appCount != 1 || offerCount != 1 {
		t.Fatalf("on disk: applications=%d job_offers=%d, want 1 and 1", appCount, offerCount)
	}

	// GET returns the same record, cover letter text and PDF path included.
	get := h.do(t, http.MethodGet, fmt.Sprintf("/api/job-applications/%d", created.ID), nil)
	if get.Code != http.StatusOK {
		t.Fatalf("get application: %d %s", get.Code, get.Body.String())
	}
	var got applicationRecord
	decode(t, get, &got)
	if got.ID != created.ID || got.CoverLetter != created.CoverLetter || got.ResumePDFPath != created.ResumePDFPath {
		t.Fatalf("get mismatch: got %+v, want %+v", got, created)
	}
}

// TestJobApplication_RejectsDraftVariant is issue 009's independent re-check at
// the wired level: naming a draft Variant directly (bypassing Match's own
// filtering) is rejected with a 400, drafts nothing, builds nothing, and
// creates no record.
func TestJobApplication_RejectsDraftVariant(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/apply-draft")

	rec := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/applications", offerID), map[string]any{
		"variantName": "not_yet_real", // the draft Variant the stub reader exposes
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a draft variant, got %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	decode(t, rec, &errBody)
	if errBody.Error == "" {
		t.Fatal("expected a clear error message")
	}

	var appCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_applications`).Scan(&appCount); err != nil {
		t.Fatal(err)
	}
	if appCount != 0 {
		t.Fatalf("a draft variant must create nothing, got %d rows", appCount)
	}
	if h.builder.built {
		t.Fatal("a draft variant must not build a resume PDF")
	}
}

// TestJobApplication_UnknownOfferIs404 confirms an unknown Job Offer id yields a
// clear 404 and creates nothing.
func TestJobApplication_UnknownOfferIs404(t *testing.T) {
	h := newHarness(t)
	rec := h.do(t, http.MethodPost, "/api/job-offers/99999/applications", map[string]any{"variantName": "backend_engineer"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d %s", rec.Code, rec.Body.String())
	}
	var appCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_applications`).Scan(&appCount); err != nil {
		t.Fatal(err)
	}
	if appCount != 0 {
		t.Fatalf("unknown offer must create nothing, got %d rows", appCount)
	}
}

// TestJobApplication_DraftFailureIs500AndPersistsNothing confirms a cover-letter
// drafting failure surfaces as a clear 500 and creates nothing (no half
// application).
func TestJobApplication_DraftFailureIs500AndPersistsNothing(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/apply-fail")
	h.coverLetter.err = errors.New("ollama: connection refused")

	rec := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/applications", offerID), map[string]any{"variantName": "backend_engineer"})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d %s", rec.Code, rec.Body.String())
	}
	var appCount int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_applications`).Scan(&appCount); err != nil {
		t.Fatal(err)
	}
	if appCount != 0 {
		t.Fatalf("a draft failure must create nothing, got %d rows", appCount)
	}
	if h.builder.built {
		t.Fatal("a draft failure must not reach the resume build")
	}
}

// TestJobApplication_EditCoverLetterOverwritesInPlace proves the cover-letter
// edit contract end to end through the wired handler: while the Job Application
// is Drafted, PUT /api/job-applications/{id}/cover-letter overwrites the text in
// place, and GET reflects the new wording.
func TestJobApplication_EditCoverLetterOverwritesInPlace(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/apply-edit")

	create := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/applications", offerID), map[string]any{"variantName": "backend_engineer"})
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created applicationRecord
	decode(t, create, &created)

	edit := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/cover-letter", created.ID), map[string]any{
		"coverLetter": "Edited cover letter through the API.",
	})
	if edit.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", edit.Code, edit.Body.String())
	}
	var updated applicationRecord
	decode(t, edit, &updated)
	if updated.CoverLetter != "Edited cover letter through the API." {
		t.Errorf("cover letter = %q, want the edited text", updated.CoverLetter)
	}
	if updated.Status != "drafted" {
		t.Errorf("an edit must not change status, got %q", updated.Status)
	}

	// GET reflects the new wording.
	get := h.do(t, http.MethodGet, fmt.Sprintf("/api/job-applications/%d", created.ID), nil)
	var got applicationRecord
	decode(t, get, &got)
	if got.CoverLetter != "Edited cover letter through the API." {
		t.Errorf("read model cover letter = %q", got.CoverLetter)
	}
}

// TestJobApplication_EditCoverLetterLockedWhenNotDrafted proves the lock at the
// wired level: once the Job Application's status has moved past Drafted (here
// forced directly on the row, since the status transition is a later issue),
// editing the cover letter is refused with a 409 and the wording is untouched.
func TestJobApplication_EditCoverLetterLockedWhenNotDrafted(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/apply-lock")

	create := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/applications", offerID), map[string]any{"variantName": "backend_engineer"})
	var created applicationRecord
	decode(t, create, &created)

	// Advance the record past Drafted directly on the row to stand up the
	// locked state independently of the status-transition endpoint (out of
	// scope for this issue).
	if _, err := h.db.Exec(`UPDATE job_applications SET status = 'applied' WHERE id = ?`, created.ID); err != nil {
		t.Fatalf("force applied: %v", err)
	}

	edit := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/cover-letter", created.ID), map[string]any{
		"coverLetter": "trying to edit after sending",
	})
	if edit.Code != http.StatusConflict {
		t.Fatalf("expected 409 (locked), got %d %s", edit.Code, edit.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	decode(t, edit, &errBody)
	if errBody.Error == "" {
		t.Fatal("expected a clear error message")
	}

	// The wording is untouched on disk.
	var body string
	if err := h.db.QueryRow(`SELECT cover_letter FROM job_applications WHERE id = ?`, created.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if body != created.CoverLetter {
		t.Errorf("locked cover letter changed: got %q, want %q", body, created.CoverLetter)
	}
}

// TestJobApplication_Validation covers the input-validation branches at the
// wired level: a non-positive/non-integer offer id, a missing variant name, an
// unknown variant, and a malformed body each yield 400 before anything is
// drafted or built.
func TestJobApplication_Validation(t *testing.T) {
	h := newHarness(t)
	offerID := captureOfferForMatch(t, h, "https://jobs.example.com/apply-v")

	cases := []struct {
		name   string
		target string
		body   any
	}{
		{"bad offer id", "/api/job-offers/notanint/applications", map[string]any{"variantName": "backend_engineer"}},
		{"missing variant", fmt.Sprintf("/api/job-offers/%d/applications", offerID), map[string]any{}},
		{"unknown variant", fmt.Sprintf("/api/job-offers/%d/applications", offerID), map[string]any{"variantName": "no_such"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := h.do(t, http.MethodPost, tc.target, tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestJobApplication_GetNotFound confirms GET on an unknown application id
// yields a 404.
func TestJobApplication_GetNotFound(t *testing.T) {
	h := newHarness(t)
	rec := h.do(t, http.MethodGet, "/api/job-applications/99999", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d %s", rec.Code, rec.Body.String())
	}
}

// --- Job Application status transitions (issue 006) ----------------------

// createApplicationForStatusTest is a small helper: captures a fresh Job Offer
// and creates a Job Application for backend_engineer, returning its id. It is
// the shared precondition for the status-transition tests.
func createApplicationForStatusTest(t *testing.T, h *harness, url string) int64 {
	t.Helper()
	offerID := captureOfferForMatch(t, h, url)
	rec := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/applications", offerID), map[string]any{"variantName": "backend_engineer"})
	if rec.Code != http.StatusOK {
		t.Fatalf("create application: %d %s", rec.Code, rec.Body.String())
	}
	var created applicationRecord
	decode(t, rec, &created)
	return created.ID
}

// TestJobApplication_StatusHappyChain is the headline status-transition
// contract end to end through the wired handler: the full legal forward chain
// Drafted -> Applied -> Interviewing -> Hired succeeds and persists at every
// step, the cover letter wording is never altered, and GET reflects each new
// status.
func TestJobApplication_StatusHappyChain(t *testing.T) {
	h := newHarness(t)
	appID := createApplicationForStatusTest(t, h, "https://jobs.example.com/status-chain")

	// Capture the original cover letter to assert it never changes.
	before := h.do(t, http.MethodGet, fmt.Sprintf("/api/job-applications/%d", appID), nil)
	var original applicationRecord
	decode(t, before, &original)
	if original.Status != "drafted" {
		t.Fatalf("starting status = %q, want drafted", original.Status)
	}

	for _, next := range []string{"applied", "interviewing", "hired"} {
		rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/status", appID), map[string]any{"status": next})
		if rec.Code != http.StatusOK {
			t.Fatalf("-> %s: want 200, got %d %s", next, rec.Code, rec.Body.String())
		}
		var updated applicationRecord
		decode(t, rec, &updated)
		if updated.Status != next {
			t.Errorf("-> %s: status = %q", next, updated.Status)
		}
		if updated.CoverLetter != original.CoverLetter {
			t.Errorf("-> %s: status change altered cover letter", next)
		}
	}

	// Persisted: a single row now at hired.
	var status string
	if err := h.db.QueryRow(`SELECT status FROM job_applications WHERE id = ?`, appID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "hired" {
		t.Errorf("on disk status = %q, want hired", status)
	}
	var n int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM job_applications WHERE id = ?`, appID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("expected exactly 1 row, got %d", n)
	}
}

// TestJobApplication_StatusTerminalDirectlyFromApplied confirms the acceptance
// criterion that Hired/Rejected/Withdrawn are each reachable directly from
// Applied (not every hire involves a tracked Interviewing step) end to end.
func TestJobApplication_StatusTerminalDirectlyFromApplied(t *testing.T) {
	for _, terminal := range []string{"hired", "rejected", "withdrawn"} {
		t.Run(terminal, func(t *testing.T) {
			h := newHarness(t)
			appID := createApplicationForStatusTest(t, h, "https://jobs.example.com/direct-"+terminal)
			// Drafted -> Applied.
			if rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/status", appID), map[string]any{"status": "applied"}); rec.Code != http.StatusOK {
				t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
			}
			// Applied -> terminal directly.
			rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/status", appID), map[string]any{"status": terminal})
			if rec.Code != http.StatusOK {
				t.Fatalf("Applied -> %s: want 200, got %d %s", terminal, rec.Code, rec.Body.String())
			}
			var got applicationRecord
			decode(t, rec, &got)
			if got.Status != terminal {
				t.Errorf("status = %q, want %s", got.Status, terminal)
			}
		})
	}
}

// TestJobApplication_StatusRejectsInvalidTransition confirms an illegal
// transition end to end: Drafted -> Interviewing (skipping Applied) is rejected
// with a 409 and changes nothing on disk.
func TestJobApplication_StatusRejectsInvalidTransition(t *testing.T) {
	h := newHarness(t)
	appID := createApplicationForStatusTest(t, h, "https://jobs.example.com/invalid")

	rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/status", appID), map[string]any{"status": "interviewing"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for an invalid transition, got %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	decode(t, rec, &errBody)
	if errBody.Error == "" {
		t.Fatal("expected a clear error message")
	}

	// Status unchanged on disk.
	var status string
	if err := h.db.QueryRow(`SELECT status FROM job_applications WHERE id = ?`, appID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "drafted" {
		t.Errorf("invalid transition changed status to %q, want drafted", status)
	}
}

// TestJobApplication_StatusTerminalIsLocked confirms a terminal status is
// locked end to end: once Hired is reached, any move out of it is rejected with
// a 409 and changes nothing.
func TestJobApplication_StatusTerminalIsLocked(t *testing.T) {
	h := newHarness(t)
	appID := createApplicationForStatusTest(t, h, "https://jobs.example.com/terminal-lock")
	// Reach Hired.
	for _, next := range []string{"applied", "hired"} {
		if rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/status", appID), map[string]any{"status": next}); rec.Code != http.StatusOK {
			t.Fatalf("-> %s: %d %s", next, rec.Code, rec.Body.String())
		}
	}

	rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/status", appID), map[string]any{"status": "interviewing"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 leaving a terminal status, got %d %s", rec.Code, rec.Body.String())
	}
	var status string
	if err := h.db.QueryRow(`SELECT status FROM job_applications WHERE id = ?`, appID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "hired" {
		t.Errorf("terminal status changed to %q, want hired", status)
	}
}

// TestJobApplication_StatusValidation covers the wired input-validation and
// not-found branches of the status endpoint.
func TestJobApplication_StatusValidation(t *testing.T) {
	h := newHarness(t)
	appID := createApplicationForStatusTest(t, h, "https://jobs.example.com/status-v")

	cases := []struct {
		name       string
		target     string
		body       map[string]any
		wantStatus int
	}{
		{"bad id", "/api/job-applications/notanint/status", map[string]any{"status": "applied"}, http.StatusBadRequest},
		{"empty status", fmt.Sprintf("/api/job-applications/%d/status", appID), map[string]any{"status": "  "}, http.StatusBadRequest},
		{"unknown status", fmt.Sprintf("/api/job-applications/%d/status", appID), map[string]any{"status": "sent"}, http.StatusBadRequest},
		{"unknown application", "/api/job-applications/99999/status", map[string]any{"status": "applied"}, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := h.do(t, http.MethodPut, tc.target, tc.body)
			if rec.Code != tc.wantStatus {
				t.Fatalf("want %d, got %d %s", tc.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestJobApplication_StatusLocksCoverLetter proves the cover-letter lock
// boundary end to end through the wired handler: while Drafted, a cover-letter
// edit succeeds; after the status endpoint advances the record to Applied, a
// cover-letter edit is rejected with a 409 and the wording is untouched.
func TestJobApplication_StatusLocksCoverLetter(t *testing.T) {
	h := newHarness(t)
	appID := createApplicationForStatusTest(t, h, "https://jobs.example.com/lock")

	// Editable while Drafted.
	edit := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/cover-letter", appID), map[string]any{"coverLetter": "tweak before sending"})
	if edit.Code != http.StatusOK {
		t.Fatalf("edit while drafted: %d %s", edit.Code, edit.Body.String())
	}

	// Advance through the status endpoint.
	apply := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/status", appID), map[string]any{"status": "applied"})
	if apply.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", apply.Code, apply.Body.String())
	}
	var applied applicationRecord
	decode(t, apply, &applied)

	// Now the cover letter is locked.
	locked := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/cover-letter", appID), map[string]any{"coverLetter": "tweak after sending"})
	if locked.Code != http.StatusConflict {
		t.Fatalf("want 409 (locked) after Applied, got %d %s", locked.Code, locked.Body.String())
	}

	// The wording is untouched on disk.
	var body string
	if err := h.db.QueryRow(`SELECT cover_letter FROM job_applications WHERE id = ?`, appID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if body != applied.CoverLetter {
		t.Errorf("locked cover letter changed: got %q, want %q", body, applied.CoverLetter)
	}
}

// --- Job Application tracker list (issue 008) ---------------------------

// captureOfferAndApply is a helper that captures a fresh Job Offer through the
// wired stack and creates a Job Application for backend_engineer, returning both
// ids. It is the shared precondition for the tracker-list tests.
func captureOfferAndApply(t *testing.T, h *harness, url string) (appID, offerID int64) {
	t.Helper()
	offerID = captureOfferForMatch(t, h, url)
	rec := h.do(t, http.MethodPost, fmt.Sprintf("/api/job-offers/%d/applications", offerID), map[string]any{"variantName": "backend_engineer"})
	if rec.Code != http.StatusOK {
		t.Fatalf("create application: %d %s", rec.Code, rec.Body.String())
	}
	var created applicationRecord
	decode(t, rec, &created)
	return created.ID, offerID
}

// TestJobApplicationList_NewestActivityFirstJoinsOffer is the headline tracker
// contract (issue 008) through the wired stack: GET /api/job-applications
// returns every Job Application, most recently active first, each paired with
// its parent Job Offer's identity (title/company), the chosen Variant, and the
// current Status — including applications still at Drafted. Advancing an older
// application's status through the status endpoint moves it to the front,
// proving the recency-of-progress ordering the worklist is built over.
func TestJobApplicationList_NewestActivityFirstJoinsOffer(t *testing.T) {
	h := newHarness(t)

	// Empty store first: an empty array (not null), so the frontend renders the
	// empty state rather than a null deref.
	firstRec := h.do(t, http.MethodGet, "/api/job-applications", nil)
	if firstRec.Code != http.StatusOK {
		t.Fatalf("GET empty: %d %s", firstRec.Code, firstRec.Body.String())
	}
	if !bytes.Contains(firstRec.Body.Bytes(), []byte(`"applications":[]`)) {
		t.Fatalf("expected an empty applications array, got %s", firstRec.Body.String())
	}

	// Create two applications. The stub extractor captures every offer as
	// "Senior Backend Engineer" @ "Acme", so both rows join that identity.
	appA, offerA := captureOfferAndApply(t, h, "https://jobs.example.com/tracker-a")
	appB, offerB := captureOfferAndApply(t, h, "https://jobs.example.com/tracker-b")
	if offerA == offerB {
		t.Fatal("the two applications should attach to distinct job offers")
	}

	// Advance the OLDER application (appA) through the status endpoint so its
	// updated_at moves past appB's, making it the most recently active.
	if rec := h.do(t, http.MethodPut, fmt.Sprintf("/api/job-applications/%d/status", appA), map[string]any{"status": "applied"}); rec.Code != http.StatusOK {
		t.Fatalf("advance appA: %d %s", rec.Code, rec.Body.String())
	}
	// CURRENT_TIMESTAMP has second granularity — force a strictly-later timestamp
	// so the ordering is unambiguous regardless of sub-second test timing.
	if _, err := h.db.Exec(`UPDATE job_applications SET updated_at = datetime('now', '+2 seconds') WHERE id = ?`, appA); err != nil {
		t.Fatalf("bump appA timestamp: %v", err)
	}

	rec := h.do(t, http.MethodGet, "/api/job-applications", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/job-applications: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Applications []applicationSummaryRecord `json:"applications"`
	}
	decode(t, rec, &body)
	if len(body.Applications) != 2 {
		t.Fatalf("expected both applications, got %d", len(body.Applications))
	}

	// Most recently active first: appA was advanced, so it leads.
	if body.Applications[0].ID != appA {
		t.Errorf("expected the advanced application (id %d) first, got id %d", appA, body.Applications[0].ID)
	}

	byID := map[int64]applicationSummaryRecord{}
	for _, a := range body.Applications {
		byID[a.ID] = a
	}

	// appA was advanced to applied; its row carries the new status.
	aRow := byID[appA]
	if aRow.Status != "applied" {
		t.Errorf("appA status = %q, want applied", aRow.Status)
	}
	if aRow.Variant != "backend_engineer" {
		t.Errorf("appA variant = %q, want backend_engineer", aRow.Variant)
	}
	// The parent offer identity is joined in.
	if aRow.Title != "Senior Backend Engineer" {
		t.Errorf("appA title = %q, want Senior Backend Engineer", aRow.Title)
	}
	if aRow.Company != "Acme" {
		t.Errorf("appA company = %q, want Acme", aRow.Company)
	}
	if aRow.JobOfferID != offerA {
		t.Errorf("appA jobOfferId = %d, want %d (the join must wire the right offer)", aRow.JobOfferID, offerA)
	}

	// appB is still Drafted and still appears — Drafted applications are tracked,
	// not filtered out.
	bRow := byID[appB]
	if bRow.Status != "drafted" {
		t.Errorf("appB status = %q, want drafted (Drafted applications must appear)", bRow.Status)
	}
	if bRow.JobOfferID != offerB {
		t.Errorf("appB jobOfferId = %d, want %d", bRow.JobOfferID, offerB)
	}
}
