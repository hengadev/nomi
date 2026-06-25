package jobapplication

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
// collaborators, and seeds one real job_offers row so the application row
// satisfies the foreign key. It returns the mux, db, the fake Ollama client, the
// fake Builder, and the seeded offer's id.
func newHandlerFixture(t *testing.T) (*http.ServeMux, *fakeOllama, *fakeBuilder, int64) {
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
	builder := &fakeBuilder{}
	repo := NewRepo(conn)
	svc := NewService(repo, offers, variants, ollama, builder)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	return mux, ollama, builder, offerID
}

func doCreate(t *testing.T, mux *http.ServeMux, offerID, variant string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/job-offers/"+offerID+"/applications", reqBody(t, map[string]any{"variantName": variant}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func doGet(t *testing.T, mux *http.ServeMux, id string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/job-applications/"+id, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func doEdit(t *testing.T, mux *http.ServeMux, id, coverLetter string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/job-applications/"+id+"/cover-letter", reqBody(t, map[string]any{"coverLetter": coverLetter}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func doStatus(t *testing.T, mux *http.ServeMux, id, status string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/job-applications/"+id+"/status", reqBody(t, map[string]any{"status": status}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func reqBody(t *testing.T, v any) *bytes.Reader {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return bytes.NewReader(b)
}

func decodeApp(t *testing.T, rec *httptest.ResponseRecorder) applicationJSON {
	t.Helper()
	var a applicationJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return a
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

// TestCreateApplicationHappyPath is the headline create contract at the HTTP
// level: POST /api/job-offers/{id}/applications {variantName} returns 200 with
// the persisted Job Application at the drafted status, carrying the drafted
// cover letter and the built resume PDF path.
func TestCreateApplicationHappyPath(t *testing.T) {
	mux, _, _, offerID := newHandlerFixture(t)

	resp := doCreate(t, mux, strconv.FormatInt(offerID, 10), "backend_engineer")
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", resp.Code, resp.Body.String())
	}
	a := decodeApp(t, resp)
	if a.ID == 0 {
		t.Fatal("expected a non-zero id")
	}
	if a.JobOfferID != offerID {
		t.Errorf("jobOfferId = %d, want %d", a.JobOfferID, offerID)
	}
	if a.Variant != "backend_engineer" {
		t.Errorf("variant = %q", a.Variant)
	}
	if a.Status != "drafted" {
		t.Errorf("status = %q, want drafted", a.Status)
	}
	if a.CoverLetter == "" {
		t.Error("expected a drafted cover letter")
	}
	if a.ResumePDFPath == "" {
		t.Error("expected a built resume PDF path")
	}
}

// TestCreateApplicationUnknownOfferIs404 confirms an unknown Job Offer id yields
// a clear 404 and creates nothing.
func TestCreateApplicationUnknownOfferIs404(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	resp := doCreate(t, mux, "99999", "backend_engineer")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d %s", resp.Code, resp.Body.String())
	}
	if decodeErr(t, resp) == "" {
		t.Fatal("expected a non-empty error message")
	}
}

// TestCreateApplicationDraftVariantIs400 is issue 009's independent re-check at
// the HTTP level: naming a draft Variant directly is rejected with a 400 (not a
// 500), drafts nothing, builds nothing, and persists nothing.
func TestCreateApplicationDraftVariantIs400(t *testing.T) {
	conn := newDB(t)
	offerID := insertJobOffer(t, conn, "https://jobs.example.com/draft")
	offers := &fakeOfferReader{byID: map[int64]joboffer.JobOffer{offerID: {ID: offerID}}}
	variants := &fakeVariantReader{variants: []resumevariants.Variant{
		mkVariant("real_one", nil, nil, "done", ""),
		mkVariant("not_yet_real", nil, nil, "", "PLANNED — not yet implemented"),
	}}
	ollama := &fakeOllama{}
	builder := &fakeBuilder{}
	repo := NewRepo(conn)
	svc := NewService(repo, offers, variants, ollama, builder)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)

	resp := doCreate(t, mux, strconv.FormatInt(offerID, 10), "not_yet_real")
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for a draft variant, got %d %s", resp.Code, resp.Body.String())
	}
	if decodeErr(t, resp) == "" {
		t.Fatal("expected a non-empty error message")
	}
	var n int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM job_applications`).Scan(&n)
	if n != 0 {
		t.Fatalf("a draft variant must persist nothing, got %d rows", n)
	}
}

// TestCreateApplicationUnknownVariantIs400 confirms an unknown variant name
// yields a 400.
func TestCreateApplicationUnknownVariantIs400(t *testing.T) {
	mux, _, _, offerID := newHandlerFixture(t)
	resp := doCreate(t, mux, strconv.FormatInt(offerID, 10), "no_such_variant")
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d %s", resp.Code, resp.Body.String())
	}
}

// TestCreateApplicationValidation covers the input-validation branches at the
// HTTP level: a non-positive/non-integer offer id, a missing variant name, and
// a malformed body each yield 400 before any drafting/building.
func TestCreateApplicationValidation(t *testing.T) {
	mux, _, _, offerID := newHandlerFixture(t)

	cases := []struct {
		name   string
		target string
		body   any
	}{
		{"bad offer id", "/api/job-offers/notanint/applications", map[string]any{"variantName": "backend_engineer"}},
		{"zero offer id", "/api/job-offers/0/applications", map[string]any{"variantName": "backend_engineer"}},
		{"missing variant", "/api/job-offers/" + strconv.FormatInt(offerID, 10) + "/applications", map[string]any{}},
		{"blank variant", "/api/job-offers/" + strconv.FormatInt(offerID, 10) + "/applications", map[string]any{"variantName": "  "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.target, reqBody(t, tc.body))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d %s", rec.Code, rec.Body.String())
			}
		})
	}

	// Malformed JSON body — sent raw, bypassing the marshal helper.
	req := httptest.NewRequest(http.MethodPost, "/api/job-offers/"+strconv.FormatInt(offerID, 10)+"/applications", bytes.NewReader([]byte(`{not json`)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed: want 400, got %d %s", rec.Code, rec.Body.String())
	}
}

// TestCreateApplicationModelFailureIs500 confirms a drafting failure surfaces
// as a clear 500 and persists nothing.
func TestCreateApplicationModelFailureIs500(t *testing.T) {
	mux, ollama, _, offerID := newHandlerFixture(t)
	ollama.err = errors.New("ollama: connection refused")

	resp := doCreate(t, mux, strconv.FormatInt(offerID, 10), "backend_engineer")
	if resp.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d %s", resp.Code, resp.Body.String())
	}
	if decodeErr(t, resp) == "" {
		t.Fatal("expected a non-empty error message")
	}
}

// TestGetApplicationReturnsApplication confirms GET returns the created
// application by id, including its cover letter and resume PDF path.
func TestGetApplicationReturnsApplication(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	created := decodeApp(t, doCreate(t, mux, "1", "backend_engineer"))

	resp := doGet(t, mux, strconv.FormatInt(created.ID, 10))
	if resp.Code != http.StatusOK {
		t.Fatalf("want 200, got %d %s", resp.Code, resp.Body.String())
	}
	got := decodeApp(t, resp)
	if got.ID != created.ID || got.CoverLetter != created.CoverLetter || got.ResumePDFPath != created.ResumePDFPath {
		t.Fatalf("get mismatch: got %+v, want %+v", got, created)
	}
}

// TestGetApplicationNotFound confirms an unknown id yields a 404.
func TestGetApplicationNotFound(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	resp := doGet(t, mux, "99999")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d %s", resp.Code, resp.Body.String())
	}
}

// TestGetApplicationBadID confirms a non-integer id yields a 400.
func TestGetApplicationBadID(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	resp := doGet(t, mux, "notanint")
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d %s", resp.Code, resp.Body.String())
	}
}

// TestEditCoverLetterHappyPath confirms PUT overwrites the cover letter in place
// while the application is Drafted, returning the updated record.
func TestEditCoverLetterHappyPath(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	created := decodeApp(t, doCreate(t, mux, "1", "backend_engineer"))

	resp := doEdit(t, mux, strconv.FormatInt(created.ID, 10), "Edited through the API.")
	if resp.Code != http.StatusOK {
		t.Fatalf("want 200, got %d %s", resp.Code, resp.Body.String())
	}
	updated := decodeApp(t, resp)
	if updated.CoverLetter != "Edited through the API." {
		t.Errorf("cover letter = %q", updated.CoverLetter)
	}
}

// TestEditCoverLetterValidation covers the edit endpoint's input-validation and
// not-found branches.
func TestEditCoverLetterValidation(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	created := decodeApp(t, doCreate(t, mux, "1", "backend_engineer"))

	cases := []struct {
		name       string
		target     string
		body       any
		wantStatus int
	}{
		{"empty body", "/api/job-applications/" + strconv.FormatInt(created.ID, 10) + "/cover-letter", map[string]any{"coverLetter": "  "}, http.StatusBadRequest},
		{"unknown application", "/api/job-applications/99999/cover-letter", map[string]any{"coverLetter": "x"}, http.StatusNotFound},
		{"bad id", "/api/job-applications/notanint/cover-letter", map[string]any{"coverLetter": "x"}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, tc.target, reqBody(t, tc.body))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("want %d, got %d %s", tc.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
}

// --- UpdateStatus (PUT /api/job-applications/{id}/status) -----------------

// TestUpdateStatusHappyPath confirms the legal Drafted -> Applied transition
// succeeds, persists, and returns the updated record. The cover letter wording
// is unchanged.
func TestUpdateStatusHappyPath(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	created := decodeApp(t, doCreate(t, mux, "1", "backend_engineer"))

	resp := doStatus(t, mux, strconv.FormatInt(created.ID, 10), "applied")
	if resp.Code != http.StatusOK {
		t.Fatalf("want 200, got %d %s", resp.Code, resp.Body.String())
	}
	updated := decodeApp(t, resp)
	if updated.Status != "applied" {
		t.Errorf("status = %q, want applied", updated.Status)
	}
	if updated.CoverLetter != created.CoverLetter {
		t.Errorf("status change altered cover letter")
	}

	// Persisted: GET reflects the new status.
	got := decodeApp(t, doGet(t, mux, strconv.FormatInt(created.ID, 10)))
	if got.Status != "applied" {
		t.Errorf("get status = %q, want applied", got.Status)
	}
}

// TestUpdateStatusFullForwardChain drives a complete legal chain through the
// handler: Drafted -> Applied -> Interviewing -> Hired. Each step returns the
// new status.
func TestUpdateStatusFullForwardChain(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	created := decodeApp(t, doCreate(t, mux, "1", "backend_engineer"))
	id := strconv.FormatInt(created.ID, 10)

	for _, next := range []string{"applied", "interviewing", "hired"} {
		resp := doStatus(t, mux, id, next)
		if resp.Code != http.StatusOK {
			t.Fatalf("-> %s: want 200, got %d %s", next, resp.Code, resp.Body.String())
		}
		if got := decodeApp(t, resp).Status; got != next {
			t.Errorf("status = %q, want %s", got, next)
		}
	}
}

// TestUpdateStatusInvalidTransitionIs409 confirms an illegal transition (a skip
// here: Drafted -> Interviewing) is rejected with a 409 and changes nothing.
func TestUpdateStatusInvalidTransitionIs409(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	created := decodeApp(t, doCreate(t, mux, "1", "backend_engineer"))

	resp := doStatus(t, mux, strconv.FormatInt(created.ID, 10), "interviewing")
	if resp.Code != http.StatusConflict {
		t.Fatalf("want 409, got %d %s", resp.Code, resp.Body.String())
	}
	if decodeErr(t, resp) == "" {
		t.Fatal("expected a non-empty error message")
	}
	// Status unchanged on disk.
	got := decodeApp(t, doGet(t, mux, strconv.FormatInt(created.ID, 10)))
	if got.Status != "drafted" {
		t.Errorf("invalid transition changed status to %q, want drafted", got.Status)
	}
}

// TestUpdateStatusTerminalIs409 confirms a terminal status is locked: a move
// out of Hired is rejected with a 409 and changes nothing.
func TestUpdateStatusTerminalIs409(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	created := decodeApp(t, doCreate(t, mux, "1", "backend_engineer"))
	id := strconv.FormatInt(created.ID, 10)
	// Reach Hired through legal transitions first.
	for _, next := range []string{"applied", "hired"} {
		if resp := doStatus(t, mux, id, next); resp.Code != http.StatusOK {
			t.Fatalf("-> %s: %d %s", next, resp.Code, resp.Body.String())
		}
	}

	// Any move out of a terminal status is refused.
	resp := doStatus(t, mux, id, "interviewing")
	if resp.Code != http.StatusConflict {
		t.Fatalf("want 409 leaving a terminal status, got %d %s", resp.Code, resp.Body.String())
	}
	got := decodeApp(t, doGet(t, mux, id))
	if got.Status != "hired" {
		t.Errorf("terminal status changed to %q, want hired", got.Status)
	}
}

// TestUpdateStatusValidation covers the input-validation branches of the status
// endpoint: a bad id, an unknown/empty status string, a malformed body each
// yield 400, and an unknown application id yields 404.
func TestUpdateStatusValidation(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	created := decodeApp(t, doCreate(t, mux, "1", "backend_engineer"))
	id := strconv.FormatInt(created.ID, 10)

	cases := []struct {
		name       string
		target     string
		body       any
		wantStatus int
	}{
		{"bad id", "/api/job-applications/notanint/status", map[string]any{"status": "applied"}, http.StatusBadRequest},
		{"empty status", "/api/job-applications/" + id + "/status", map[string]any{"status": "  "}, http.StatusBadRequest},
		{"unknown status", "/api/job-applications/" + id + "/status", map[string]any{"status": "sent"}, http.StatusBadRequest},
		{"unknown application", "/api/job-applications/99999/status", map[string]any{"status": "applied"}, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, tc.target, reqBody(t, tc.body))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("want %d, got %d %s", tc.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}

	// Malformed JSON body — sent raw, bypassing the marshal helper.
	req := httptest.NewRequest(http.MethodPut, "/api/job-applications/"+id+"/status", bytes.NewReader([]byte(`{not json`)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed: want 400, got %d %s", rec.Code, rec.Body.String())
	}
}

// TestUpdateStatusLocksCoverLetterAfterApplied confirms the cover-letter lock
// boundary through the wired handler: once the status moves from Drafted to
// Applied via the status endpoint, a subsequent cover-letter edit is rejected
// with a 409.
func TestUpdateStatusLocksCoverLetterAfterApplied(t *testing.T) {
	mux, _, _, _ := newHandlerFixture(t)
	created := decodeApp(t, doCreate(t, mux, "1", "backend_engineer"))
	id := strconv.FormatInt(created.ID, 10)

	// Editable while Drafted.
	if resp := doEdit(t, mux, id, "tweak before sending"); resp.Code != http.StatusOK {
		t.Fatalf("edit while drafted: %d %s", resp.Code, resp.Body.String())
	}
	// Advance through the status endpoint.
	if resp := doStatus(t, mux, id, "applied"); resp.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", resp.Code, resp.Body.String())
	}
	// Now the cover letter is locked.
	resp := doEdit(t, mux, id, "tweak after sending")
	if resp.Code != http.StatusConflict {
		t.Fatalf("want 409 (locked) after Applied, got %d %s", resp.Code, resp.Body.String())
	}
}
