package jobapplication

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestHTTPClientDraftsCoverLetter drives the real adapter against a fake Ollama
// server (no network) and confirms it parses the structured {coverLetter}
// output, and that the request it sent carried stream=false, the schema
// constraining the single coverLetter field, and both the Job Offer text and
// the chosen Variant's metadata in the prompt.
func TestHTTPClientDraftsCoverLetter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Stream {
			t.Error("expected stream=false")
		}
		// The schema must be a single coverLetter string.
		if !decodeIsCoverLetterOnly(req.Format) {
			t.Errorf("expected schema to constrain a single coverLetter string, got %s", req.Format)
		}

		// The user prompt must carry the offer's text and the chosen Variant's
		// metadata (not the other Variant's, not a fit level).
		var userMsg string
		for _, m := range req.Messages {
			if m.Role == "user" {
				userMsg = m.Content
			}
		}
		for _, needle := range []string{"Senior Backend Engineer", "Acme", "backend_engineer", "Go", "backend", "Go services in production"} {
			if !strings.Contains(userMsg, needle) {
				t.Errorf("user prompt missing %q", needle)
			}
		}
		if strings.Contains(userMsg, "platform_engineer") {
			t.Error("the prompt must not mention the other variant")
		}

		// Ollama returns the model output as a JSON string inside message.content.
		content, _ := json.Marshal(letterOutput{CoverLetter: "Dear Acme team,\n\nI am writing to apply.\n\n— Gary"})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": string(content)},
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, "qwen2.5:3b")
	got, err := c.DraftCoverLetter(context.Background(),
		JobOfferInput{Title: "Senior Backend Engineer", Company: "Acme", Location: "Remote", Description: "Build Go services."},
		VariantInput{Name: "backend_engineer", Stack: []string{"Go"}, Signals: []string{"backend"}, Summary: "Go services in production"},
	)
	if err != nil {
		t.Fatalf("DraftCoverLetter: %v", err)
	}
	if !strings.Contains(got, "Dear Acme team") {
		t.Errorf("cover letter = %q, want the drafted body", got)
	}
}

// TestHTTPClientSurfacesOllamaError confirms an error reported by Ollama in the
// response body is surfaced (not silently swallowed).
func TestHTTPClientSurfacesOllamaError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "model not found"})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, "nope")
	_, err := c.DraftCoverLetter(context.Background(), JobOfferInput{Title: "T"}, VariantInput{Name: "v"})
	if err == nil {
		t.Fatal("expected an error for ollama's error response, got nil")
	}
}

// TestHTTPClientRejectsNon200 confirms a non-200 status surfaces as an error.
func TestHTTPClientRejectsNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, "qwen2.5:3b")
	_, err := c.DraftCoverLetter(context.Background(), JobOfferInput{Title: "T"}, VariantInput{Name: "v"})
	if err == nil {
		t.Fatal("expected an error for a non-200 ollama response, got nil")
	}
}

// TestHTTPClientRejectsMalformedOutput confirms a model reply that is not the
// constrained JSON shape surfaces as a parse error rather than a panic.
func TestHTTPClientRejectsMalformedOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": "Sure, here is your letter: ..."}, // not JSON
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, "qwen2.5:3b")
	_, err := c.DraftCoverLetter(context.Background(), JobOfferInput{Title: "T"}, VariantInput{Name: "v"})
	if err == nil {
		t.Fatal("expected a parse error for malformed model output, got nil")
	}
}

// decodeIsCoverLetterOnly checks the schema describes a single required
// coverLetter string with no extra properties, so the model can only emit that
// one object.
func decodeIsCoverLetterOnly(raw json.RawMessage) bool {
	var s struct {
		Type       string `json:"type"`
		Properties struct {
			CoverLetter struct {
				Type string `json:"type"`
			} `json:"coverLetter"`
		} `json:"properties"`
		Required             []string `json:"required"`
		AdditionalProperties bool     `json:"additionalProperties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return false
	}
	if s.Type != "object" || len(s.Required) != 1 || s.Required[0] != "coverLetter" {
		return false
	}
	if s.AdditionalProperties || s.Properties.CoverLetter.Type != "string" {
		return false
	}
	return true
}

// TestHTTPClientSmoke is the real-network smoke test, matching the other
// modules'. It is skipped unless NOMI_OLLAMA_HOST is set. It confirms the
// adapter returns a non-empty cover letter grounded in the inputs (the model
// decides the wording — the test only asserts the shape).
func TestHTTPClientSmoke(t *testing.T) {
	host := os.Getenv("NOMI_OLLAMA_HOST")
	if host == "" {
		t.Skip("NOMI_OLLAMA_HOST not set; skipping real-network job application smoke test")
	}
	model := os.Getenv("NOMI_OLLAMA_MODEL")
	if model == "" {
		model = "qwen2.5:3b"
	}
	c := NewHTTPClient(host, model)
	got, err := c.DraftCoverLetter(context.Background(),
		JobOfferInput{
			Title:       "Senior Backend Engineer",
			Company:     "Acme",
			Location:    "Remote",
			Description: "Build Go services and run them in production.",
		},
		VariantInput{Name: "backend_engineer", Stack: []string{"Go", "PostgreSQL"}, Signals: []string{"backend"}, Summary: "Go services in production"},
	)
	if err != nil {
		t.Fatalf("smoke DraftCoverLetter: %v", err)
	}
	if strings.TrimSpace(got) == "" {
		t.Fatal("smoke: expected a non-empty cover letter")
	}
}
