package generation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"nomi/internal/shared/platform"
)

// TestHTTPClientParsesCandidates drives the real HTTP adapter against a fake
// Ollama server (no network) and confirms it parses the structured output into
// the candidate slice.
func TestHTTPClientParsesCandidates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Stream {
			t.Error("expected stream=false")
		}
		if _, _, _, ok := decodeSchemaArrayBounds(req.Format); !ok {
			t.Error("expected a JSON schema in format field")
		}

		// Ollama returns the model output as a JSON string inside message.content.
		content, _ := json.Marshal(candidateOutput{Suggestions: []string{"one", "two", "three"}})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": string(content)},
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, "mistral-nemo")
	got, err := c.GenerateCandidates(context.Background(), platform.X, "https://u", "article body")
	if err != nil {
		t.Fatalf("GenerateCandidates: %v", err)
	}
	want := []string{"one", "two", "three"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%q want %q", i, got[i], want[i])
		}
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
	if _, err := c.GenerateCandidates(context.Background(), platform.X, "u", "body"); err == nil {
		t.Fatal("expected an error for ollama's error response, got nil")
	}
}

// decodeSchemaArrayBounds digs minItems/maxItems out of the candidate schema so
// the test can confirm the schema references the expected constant. Returns ok
// only if both bounds match ExpectedCandidatesPerPlatform.
func decodeSchemaArrayBounds(raw json.RawMessage) (min, max int, itemsType string, ok bool) {
	var s struct {
		Properties struct {
			Suggestions struct {
				MinItems int `json:"minItems"`
				MaxItems int `json:"maxItems"`
				Items    struct {
					Type string `json:"type"`
				} `json:"items"`
			} `json:"suggestions"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, 0, "", false
	}
	return s.Properties.Suggestions.MinItems, s.Properties.Suggestions.MaxItems,
		s.Properties.Suggestions.Items.Type,
		s.Properties.Suggestions.MinItems == ExpectedCandidatesPerPlatform &&
			s.Properties.Suggestions.MaxItems == ExpectedCandidatesPerPlatform
}

// TestHTTPClientSmoke is the real-network smoke test from the PRD's testing
// decisions. It is skipped unless NOMI_OLLAMA_HOST is set, so the default test
// run does not depend on external infrastructure.
func TestHTTPClientSmoke(t *testing.T) {
	host := os.Getenv("NOMI_OLLAMA_HOST")
	if host == "" {
		t.Skip("NOMI_OLLAMA_HOST not set; skipping real-network Ollama smoke test")
	}
	model := os.Getenv("NOMI_OLLAMA_MODEL")
	if model == "" {
		model = "mistral-nemo"
	}
	c := NewHTTPClient(host, model)
	got, err := c.GenerateCandidates(context.Background(), platform.X,
		"https://blog.example.com/smoke", "This is a short article about testing.")
	if err != nil {
		t.Fatalf("smoke GenerateCandidates: %v", err)
	}
	if len(got) != ExpectedCandidatesPerPlatform {
		t.Fatalf("smoke: expected %d candidates, got %d (%v)", ExpectedCandidatesPerPlatform, len(got), got)
	}
}
