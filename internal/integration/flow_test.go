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
	"testing"

	"nomi/internal/article"
	"nomi/internal/generation"
	"nomi/internal/inspiration"
	"nomi/internal/query"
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

type harness struct {
	mux    *http.ServeMux
	db     *sql.DB
	ollama *stubOllama
	insp   *inspirationStub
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
	// The article repo implements both Reader and Writer; the same value is
	// wired into both roles, exactly as the composition root does.
	svc := generation.NewService(requests, articles, articles, store, ollama)
	view := query.New(articles, requests, store)

	mux := http.NewServeMux()
	generation.NewHandler(svc).Register(mux)
	// Content Suggestions share the mux but are their own module: no Article,
	// no persistence. The same stub value backs the service, exactly as the
	// composition root wires the real adapter.
	inspiration.NewHandler(inspiration.NewService(insp)).Register(mux)
	query.NewHandler(view).Register(mux)
	suggestion.NewHandler(store).Register(mux)

	return &harness{mux: mux, db: conn, ollama: ollama, insp: insp}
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
		ArticleID   int64                  `json:"articleId"`
		Request     struct {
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
		"articleId":  firstBody.ArticleID,
		"platforms":  []string{"x"},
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
		ID    int64  `json:"id"`
		URL   string `json:"url"`
		Title string `json:"title"`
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
