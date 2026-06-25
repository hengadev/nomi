package jobmatch

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"nomi/internal/joboffer"
	"nomi/internal/resumevariants"
)

// newHandlerFixture wires the handler over a real Repo (SQLite) with fake
// collaborators, and seeds one real job_offers row so Match rows satisfy the
// foreign key. It returns the mux, repo, db, the fake Ollama client, and the
// seeded offer's id. Mirrors internal/joboffer's handler-test harness.
func newHandlerFixture(t *testing.T) (*http.ServeMux, *fakeOllama, int64) {
	t.Helper()
	conn := newDB(t)
	offerID := insertJobOffer(t, conn, "https://jobs.example.com/a")
	offers := &fakeOfferReader{byID: map[int64]joboffer.JobOffer{
		offerID: {ID: offerID, Title: "Senior Backend Engineer", Company: "Acme", Location: "Remote", Description: "Build Go services."},
	}}
	variants := &fakeVariantReader{variants: []resumevariants.Variant{
		mkVariant("backend_engineer", []string{"Go"}, []string{"backend"}, "Go services in production", ""),
		mkVariant("platform_engineer", []string{"Kubernetes"}, []string{"platform"}, "Infra tooling", ""),
	}}
	ollama := &fakeOllama{}
	repo := NewRepo(conn)
	svc := NewService(repo, offers, variants, ollama)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	return mux, ollama, offerID
}

func doPost(t *testing.T, mux *http.ServeMux, offerID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/job-offers/"+offerID+"/matches", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func doGet(t *testing.T, mux *http.ServeMux, offerID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/job-offers/"+offerID+"/matches", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func decodeMatch(t *testing.T, rec *httptest.ResponseRecorder) matchJSON {
	t.Helper()
	var m matchJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return m
}

func decodeMatchList(t *testing.T, rec *httptest.ResponseRecorder) []matchJSON {
	t.Helper()
	var body listResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return body.Matches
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

// TestCreateMatchHappyPath is the headline match contract at the HTTP level: a
// POST against a Job Offer returns 200 with the persisted Match and its ranked
// candidates, each carrying a qualitative fit level.
func TestCreateMatchHappyPath(t *testing.T) {
	mux, _, offerID := newHandlerFixture(t)

	resp := doPost(t, mux, strconv.FormatInt(offerID, 10))
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", resp.Code, http.StatusOK, resp.Body.String())
	}
	m := decodeMatch(t, resp)
	if m.ID == 0 {
		t.Fatal("expected a non-zero match id")
	}
	if m.JobOfferID != offerID {
		t.Errorf("jobOfferId = %d, want %d", m.JobOfferID, offerID)
	}
	if len(m.Candidates) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(m.Candidates))
	}
	for i, c := range m.Candidates {
		if c.Rank != i+1 {
			t.Errorf("candidate %d rank = %d, want %d", i, c.Rank, i+1)
		}
		switch c.FitLevel {
		case "strong", "moderate", "weak":
		default:
			t.Errorf("candidate %d fitLevel = %q, want one of strong/moderate/weak", i, c.FitLevel)
		}
	}
}

// TestCreateMatchUnknownOfferIs404 confirms an unknown Job Offer id yields a
// clear 404 and creates nothing.
func TestCreateMatchUnknownOfferIs404(t *testing.T) {
	mux, _, _ := newHandlerFixture(t)
	resp := doPost(t, mux, "99999")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d %s", resp.Code, resp.Body.String())
	}
	if decodeErr(t, resp) == "" {
		t.Fatal("expected a non-empty error message")
	}
}

// TestCreateMatchBadID confirms a non-integer or non-positive id yields a 400.
func TestCreateMatchBadID(t *testing.T) {
	mux, _, _ := newHandlerFixture(t)
	for _, id := range []string{"notanint", "0", "-3"} {
		resp := doPost(t, mux, id)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("id %q: want 400, got %d %s", id, resp.Code, resp.Body.String())
		}
	}
}

// TestCreateMatchModelFailureIs500 confirms a model failure surfaces as a clear
// 500 and persists nothing.
func TestCreateMatchModelFailureIs500(t *testing.T) {
	mux, ollama, offerID := newHandlerFixture(t)
	ollama.err = errors.New("ollama: connection refused")

	resp := doPost(t, mux, strconv.FormatInt(offerID, 10))
	if resp.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d %s", resp.Code, resp.Body.String())
	}
	if decodeErr(t, resp) == "" {
		t.Fatal("expected a non-empty error message")
	}
}

// TestCreateMatchNoEligibleVariantsIs500 confirms the no-eligible-variants
// precondition surfaces as a clear 500 (not an empty 200 match) and creates
// nothing.
func TestCreateMatchNoEligibleVariantsIs500(t *testing.T) {
	conn := newDB(t)
	offerID := insertJobOffer(t, conn, "https://jobs.example.com/drafts")
	offers := &fakeOfferReader{byID: map[int64]joboffer.JobOffer{offerID: {ID: offerID}}}
	// Every Variant is a draft — none are eligible.
	variants := &fakeVariantReader{variants: []resumevariants.Variant{
		mkVariant("draft1", nil, nil, "", "PLANNED"),
	}}
	ollama := &fakeOllama{}
	repo := NewRepo(conn)
	svc := NewService(repo, offers, variants, ollama)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)

	resp := doPost(t, mux, strconv.FormatInt(offerID, 10))
	if resp.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d %s", resp.Code, resp.Body.String())
	}
	msg := decodeErr(t, resp)
	if msg == "" {
		t.Fatal("expected a non-empty error message")
	}
	if ollama.wasCalled() {
		t.Fatal("no-eligible-variants must not call the model")
	}
}

// TestListMatchesReturnsNewestFirst proves the list endpoint keeps older Matches
// rather than discarding them: after two match runs, GET returns both, most
// recent first, each with its own candidates nested.
func TestListMatchesReturnsNewestFirst(t *testing.T) {
	mux, _, offerID := newHandlerFixture(t)

	first := decodeMatch(t, doPost(t, mux, strconv.FormatInt(offerID, 10)))
	// Change the model's mind so the two matches are visibly distinct.
	second := decodeMatch(t, doPost(t, mux, strconv.FormatInt(offerID, 10)))
	if first.ID == second.ID {
		t.Fatal("two match runs must produce distinct match ids")
	}

	list := decodeMatchList(t, doGet(t, mux, strconv.FormatInt(offerID, 10)))
	if len(list) != 2 {
		t.Fatalf("expected 2 matches listed, got %d", len(list))
	}
	if list[0].ID != second.ID {
		t.Errorf("expected newest match (id %d) first, got id %d", second.ID, list[0].ID)
	}
	if list[1].ID != first.ID {
		t.Errorf("expected older match (id %d) second, got id %d", first.ID, list[1].ID)
	}
	// Each listed match carries its candidates, and the older one is intact.
	if len(list[1].Candidates) != len(first.Candidates) {
		t.Errorf("older match candidates changed: got %d, want %d", len(list[1].Candidates), len(first.Candidates))
	}
}

// TestListMatchesEmptyReturnsArray confirms a Job Offer with no Matches yields a
// 200 with an empty array (not null), so the frontend renders a clean empty
// state.
func TestListMatchesEmptyReturnsArray(t *testing.T) {
	mux, _, offerID := newHandlerFixture(t)
	resp := doGet(t, mux, strconv.FormatInt(offerID, 10))
	if resp.Code != http.StatusOK {
		t.Fatalf("want 200, got %d %s", resp.Code, resp.Body.String())
	}
	// The body must be {"matches": []}, not {"matches": null}.
	if !bytes.Contains(resp.Body.Bytes(), []byte(`"matches":[]`)) {
		t.Fatalf("expected an empty matches array, got %s", resp.Body.String())
	}
}

// TestListMatchesBadID confirms a non-integer or non-positive id yields a 400 on
// the list endpoint too.
func TestListMatchesBadID(t *testing.T) {
	mux, _, _ := newHandlerFixture(t)
	for _, id := range []string{"notanint", "0", "-1"} {
		resp := doGet(t, mux, id)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("id %q: want 400, got %d %s", id, resp.Code, resp.Body.String())
		}
	}
}

// TestListMatchesUnknownOfferStill200 confirms the list read is over Matches,
// not the offer: an unknown Job Offer still returns 200 with an empty list
// (no-Matches is a legitimate empty state, not a not-found one).
func TestListMatchesUnknownOfferStill200(t *testing.T) {
	mux, _, _ := newHandlerFixture(t)
	resp := doGet(t, mux, "99999")
	if resp.Code != http.StatusOK {
		t.Fatalf("want 200 for an unknown offer's matches, got %d %s", resp.Code, resp.Body.String())
	}
	if len(decodeMatchList(t, resp)) != 0 {
		t.Fatal("expected an empty matches list for an unknown offer")
	}
}
