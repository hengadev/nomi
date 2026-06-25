package resumevariants

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// doList mounts the handler on a fresh mux and issues GET /api/resume-variants,
// returning the response and recorder so a test can assert status and body.
func doList(t *testing.T, svc *Service) (*httptest.ResponseRecorder, listResponse) {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/resume-variants", nil)
	req = req.WithContext(context.Background())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	var resp listResponse
	if rec.Code == http.StatusOK {
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
	}
	return rec, resp
}

// TestHandlerListHappyPath confirms GET /api/resume-variants returns 200 and the
// parsed variants as the {"variants": [...]} contract the endpoint exists to
// lock in — one entry per ROLES role, each carrying its projects.
func TestHandlerListHappyPath(t *testing.T) {
	svc := NewService(buildCheckout(t))
	rec, resp := doList(t, svc)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(resp.Variants) != 2 {
		t.Fatalf("expected 2 variants, got %d (%+v)", len(resp.Variants), resp.Variants)
	}
	names := map[string]bool{}
	for _, v := range resp.Variants {
		names[v.Name] = true
	}
	if !names["backend_engineer"] || !names["systems_engineer"] {
		t.Fatalf("expected backend_engineer + systems_engineer, got %v", names)
	}
}

// TestHandlerListExcludesFlagSerialized confirms the JSON each Variant carries
// the computed excluded flag and its projects, the shape GET /api/resume-variants
// exposes for verifying a checkout (a draft variant reads excluded:true). It
// issues the request directly rather than via doList, because doList's decode
// drains the recorder buffer and a subsequent Body.String() would read empty.
func TestHandlerListExcludesFlagSerialized(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "resume", "Makefile"), makefile("backend_engineer"))
	writeFile(t, filepath.Join(root, "resume", "en", "gary_henry_backend_engineer_resume.tex"),
		roleFile("projects/systems/en/redis_clone_python"))
	writeFile(t, filepath.Join(root, "resume", "projects", "systems", "en", "redis_clone_python.tex"),
		projectHeader("redis_clone_python", "Python, Redis", "systems", "A Redis server",
			"PLANNED — not yet implemented"))

	mux := http.NewServeMux()
	NewHandler(NewService(root)).Register(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/resume-variants", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"excluded":true`) {
		t.Fatalf("expected the draft variant to serialize excluded:true, got %s", body)
	}
	if !strings.Contains(body, `"status":"PLANNED — not yet implemented"`) {
		t.Fatalf("expected the draft project status to be serialized, got %s", body)
	}
}

// TestHandlerListMissingCheckoutIs500 confirms a missing checkout surfaces as a
// 500 with a clear error message in the JSON body — never as an empty 200 list
// (which would silently hide a misconfigured path).
func TestHandlerListMissingCheckoutIs500(t *testing.T) {
	svc := NewService(filepath.Join(t.TempDir(), "nope"))
	rec, _ := doList(t, svc)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if body.Error == "" {
		t.Fatal("expected a non-empty error message in the body")
	}
}
