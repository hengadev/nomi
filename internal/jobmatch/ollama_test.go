package jobmatch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestHTTPClientRanksVariants drives the real adapter against a fake Ollama
// server (no network) and confirms it parses the structured output into ranked
// Candidates, and that the request it sent carried stream=false, the
// strong/moderate/weak enum on fitLevel, and both the Job Offer text and every
// Variant's metadata in the prompt.
func TestHTTPClientRanksVariants(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Stream {
			t.Error("expected stream=false")
		}
		// The schema must constrain fitLevel to the qualitative enum so the model
		// can never emit a numeric score.
		levels := decodeFitLevelEnum(req.Format)
		if len(levels) != 3 {
			t.Fatalf("expected the fitLevel enum to list strong/moderate/weak, got %v", levels)
		}
		want := map[string]bool{"strong": true, "moderate": true, "weak": true}
		for _, l := range levels {
			if !want[l] {
				t.Errorf("unexpected enum value %q", l)
			}
		}

		// The user prompt must carry the offer's text and every variant's name.
		var userMsg string
		for _, m := range req.Messages {
			if m.Role == "user" {
				userMsg = m.Content
			}
		}
		for _, needle := range []string{"Senior Backend Engineer", "Acme", "backend_engineer", "platform_engineer"} {
			if !strings.Contains(userMsg, needle) {
				t.Errorf("user prompt missing %q", needle)
			}
		}

		// Ollama returns the model output as a JSON string inside message.content.
		content, _ := json.Marshal(rankedOutput{Candidates: []rankedEntry{
			{Variant: "backend_engineer", FitLevel: "strong", Rationale: "stack matches"},
			{Variant: "platform_engineer", FitLevel: "moderate", Rationale: "partial overlap"},
		}})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": string(content)},
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, "qwen2.5:3b")
	got, err := c.Match(context.Background(),
		JobOfferInput{Title: "Senior Backend Engineer", Company: "Acme", Location: "Remote", Description: "Build Go services."},
		[]VariantInput{
			{Name: "backend_engineer", Stack: []string{"Go"}, Signals: []string{"backend"}, Summary: "Go in prod"},
			{Name: "platform_engineer", Stack: []string{"Kubernetes"}, Signals: []string{"platform"}, Summary: "Infra"},
		},
	)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(got))
	}
	if got[0].Variant != "backend_engineer" || got[0].FitLevel != FitStrong || got[0].Rationale != "stack matches" {
		t.Errorf("candidate[0] = %+v", got[0])
	}
	if got[1].Variant != "platform_engineer" || got[1].FitLevel != FitModerate {
		t.Errorf("candidate[1] = %+v", got[1])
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
	_, err := c.Match(context.Background(),
		JobOfferInput{Title: "T"},
		[]VariantInput{{Name: "v1"}},
	)
	if err == nil {
		t.Fatal("expected an error for ollama's error response, got nil")
	}
}

// TestHTTPClientRejectsMalformedOutput confirms a model reply that is not the
// constrained JSON shape surfaces as a parse error rather than a panic.
func TestHTTPClientRejectsMalformedOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": "not json at all"},
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, "qwen2.5:3b")
	_, err := c.Match(context.Background(),
		JobOfferInput{Title: "T"},
		[]VariantInput{{Name: "v1"}},
	)
	if err == nil {
		t.Fatal("expected a parse error for malformed model output, got nil")
	}
}

// TestHTTPClientRejectsEmptyVariants confirms ranking nothing is rejected up
// front, before the model is ever called.
func TestHTTPClientRejectsEmptyVariants(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, "qwen2.5:3b")
	_, err := c.Match(context.Background(), JobOfferInput{Title: "T"}, nil)
	if err == nil {
		t.Fatal("expected an error for an empty variant list, got nil")
	}
	if called {
		t.Fatal("an empty variant list must short-circuit before calling Ollama")
	}
}

// decodeFitLevelEnum digs the fitLevel enum out of the schema's nested
// properties so the test can confirm the three qualitative levels are present.
func decodeFitLevelEnum(raw json.RawMessage) []string {
	var s struct {
		Properties struct {
			Candidates struct {
				Items struct {
					Properties struct {
						FitLevel struct {
							Enum []string `json:"enum"`
						} `json:"fitLevel"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"candidates"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil
	}
	return s.Properties.Candidates.Items.Properties.FitLevel.Enum
}

// TestHTTPClientSmoke is the real-network smoke test, matching the other
// modules'. It is skipped unless NOMI_OLLAMA_HOST is set, so the default test
// run does not depend on external infrastructure. It confirms the adapter
// returns one Candidate per input Variant with a valid fit level (the model
// decides the level — the test only asserts the shape).
func TestHTTPClientSmoke(t *testing.T) {
	host := os.Getenv("NOMI_OLLAMA_HOST")
	if host == "" {
		t.Skip("NOMI_OLLAMA_HOST not set; skipping real-network job match smoke test")
	}
	model := os.Getenv("NOMI_OLLAMA_MODEL")
	if model == "" {
		model = "qwen2.5:3b"
	}
	c := NewHTTPClient(host, model)
	got, err := c.Match(context.Background(),
		JobOfferInput{
			Title:       "Senior Backend Engineer",
			Company:     "Acme",
			Location:    "Remote",
			Description: "Build Go services and run them in production.",
		},
		[]VariantInput{
			{Name: "backend_engineer", Stack: []string{"Go", "PostgreSQL"}, Signals: []string{"backend"}, Summary: "Go services in production"},
			{Name: "frontend_dev", Stack: []string{"SvelteKit"}, Signals: []string{"frontend"}, Summary: "Web apps"},
		},
	)
	if err != nil {
		t.Fatalf("smoke Match: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("smoke: expected one candidate per input variant (2), got %d", len(got))
	}
	for i, c := range got {
		if !c.FitLevel.Valid() {
			t.Errorf("smoke candidate %d fit level %q is invalid", i, c.FitLevel)
		}
	}
}
