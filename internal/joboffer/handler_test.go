package joboffer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// newMux mounts the handler on a fresh mux and returns it. It takes the
// fetcher and extractor to wire so a test can drive the succeeding path (fakes)
// and the not-configured path (the real DefaultClient, with a fake extractor
// that is never reached).
func newMux(t *testing.T, brightData BrightDataClient, extract Extractor) (*http.ServeMux, *Repo) {
	t.Helper()
	repo := NewRepo(newDB(t))
	svc := NewService(brightData, extract, repo, repo)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	return mux, repo
}

func doPost(t *testing.T, mux *http.ServeMux, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/job-offers", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func doGet(t *testing.T, mux *http.ServeMux, id string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/job-offers/"+id, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func decodeOffer(t *testing.T, rec *httptest.ResponseRecorder) jobOfferJSON {
	t.Helper()
	var o jobOfferJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return o
}

func decodeErr(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return body.Error
}

// TestCreateHappyPath is the headline capture contract at the HTTP level: a URL
// in, a captured Job Offer back, with the captured fields populated.
func TestCreateHappyPath(t *testing.T) {
	mux, _ := newMux(t, &fakeFetcher{}, &fakeExtractor{})

	resp := doPost(t, mux, map[string]any{"url": "https://jobs.example.com/a"})
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", resp.Code, http.StatusOK, resp.Body.String())
	}
	offer := decodeOffer(t, resp)
	if offer.ID == 0 {
		t.Fatal("expected a non-zero id")
	}
	if offer.URL != "https://jobs.example.com/a" {
		t.Errorf("url = %q", offer.URL)
	}
	if offer.Title == "" || offer.Company == "" {
		t.Errorf("expected captured title/company, got %+v", offer)
	}
	if offer.CreatedAt == "" {
		t.Error("expected a non-empty createdAt")
	}
}

// TestCreateNotConfiguredReturns500 proves the not-configured path through the
// real DefaultClient wired exactly as main wires it: a 500 carrying the clear,
// distinguishable "BrightData is not configured" message, and nothing written.
func TestCreateNotConfiguredReturns500(t *testing.T) {
	mux, repo := newMux(t, NewDefaultClient(), &fakeExtractor{})

	resp := doPost(t, mux, map[string]any{"url": "https://jobs.example.com/a"})
	if resp.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", resp.Code, http.StatusInternalServerError)
	}
	msg := decodeErr(t, resp)
	if msg == "" {
		t.Fatal("expected a non-empty error message")
	}
	// The service wraps the sentinel ("job offer: capture <url>: …"), so assert
	// the distinguishing phrase is surfaced verbatim — that is what the frontend
	// renders, and what tells today's stub apart from any other capture error.
	if !strings.Contains(msg, "BrightData is not configured") {
		t.Fatalf("error = %q, want it to mention BrightData is not configured", msg)
	}
	// Nothing persisted.
	if got, err := repo.GetByURL(context.Background(), "https://jobs.example.com/a"); err == nil {
		t.Fatalf("expected no row, got %+v", got)
	}
}

// TestCreateAdapterFailureReturns500 proves a generic capture failure (not the
// not-configured sentinel) also surfaces as a clear 500 and persists nothing.
func TestCreateAdapterFailureReturns500(t *testing.T) {
	bd := &fakeFetcher{}
	bd.err = errFakeUnlock
	mux, repo := newMux(t, bd, &fakeExtractor{})

	resp := doPost(t, mux, map[string]any{"url": "https://jobs.example.com/a"})
	if resp.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", resp.Code, http.StatusInternalServerError)
	}
	if decodeErr(t, resp) == "" {
		t.Fatal("expected a non-empty error message")
	}
	if got, err := repo.GetByURL(context.Background(), "https://jobs.example.com/a"); err == nil {
		t.Fatalf("expected no row on failure, got %+v", got)
	}
}

// TestCreateValidation covers the input-validation branches: an empty url, and a
// malformed JSON body, each yield 400. Validation short-circuits before capture —
// with the always-failing DefaultClient wired, reaching capture would yield 500,
// so a 400 proves nothing was attempted, let alone persisted.
func TestCreateValidation(t *testing.T) {
	cases := []struct {
		name string
		body any
		raw  string // when set, sent verbatim (for malformed JSON)
	}{
		{"missing url", map[string]any{}, ""},
		{"whitespace url", map[string]any{"url": "   "}, ""},
		{"malformed json", nil, "{not json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux, _ := newMux(t, NewDefaultClient(), &fakeExtractor{})
			var resp *httptest.ResponseRecorder
			if tc.raw != "" {
				req := httptest.NewRequest(http.MethodPost, "/api/job-offers", bytes.NewReader([]byte(tc.raw)))
				resp = httptest.NewRecorder()
				mux.ServeHTTP(resp, req)
			} else {
				resp = doPost(t, mux, tc.body)
			}
			if resp.Code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d %s", resp.Code, resp.Body.String())
			}
		})
	}
}

// TestGetHappyPath proves the detail round-trip: a job offer created via POST is
// fetchable by id with the same fields.
func TestGetHappyPath(t *testing.T) {
	mux, _ := newMux(t, &fakeFetcher{}, &fakeExtractor{})

	created := decodeOffer(t, doPost(t, mux, map[string]any{"url": "https://jobs.example.com/a"}))
	got := decodeOffer(t, doGet(t, mux, strconv.FormatInt(created.ID, 10)))
	if got.ID != created.ID {
		t.Errorf("id = %d, want %d", got.ID, created.ID)
	}
	if got.URL != "https://jobs.example.com/a" {
		t.Errorf("url = %q", got.URL)
	}
}

// TestGetNotFound confirms an unknown id yields a clear 404.
func TestGetNotFound(t *testing.T) {
	mux, _ := newMux(t, NewDefaultClient(), &fakeExtractor{})
	resp := doGet(t, mux, "99999")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d %s", resp.Code, resp.Body.String())
	}
	if decodeErr(t, resp) == "" {
		t.Fatal("expected a non-empty error message")
	}
}

// TestGetBadID confirms a non-integer or non-positive id yields a 400.
func TestGetBadID(t *testing.T) {
	mux, _ := newMux(t, NewDefaultClient(), &fakeExtractor{})
	for _, id := range []string{"notanint", "0", "-3"} {
		resp := doGet(t, mux, id)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("id %q: want 400, got %d %s", id, resp.Code, resp.Body.String())
		}
	}
}

// errFakeUnlock is a reusable fake adapter error.
var errFakeUnlock = errors.New("brightdata: could not unlock page")
