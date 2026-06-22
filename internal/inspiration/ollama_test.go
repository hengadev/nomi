package inspiration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// TestHTTPClientParsesSuggestions drives the real HTTP adapter against a fake
// Ollama server (no network) and confirms it parses the structured output into
// the suggestion slice, including each item's type discriminant.
func TestHTTPClientParsesSuggestions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Stream {
			t.Error("expected stream=false")
		}
		if min, max, enum, ok := decodeSchemaShape(req.Format); !ok {
			t.Error("expected a JSON schema in format field")
		} else {
			if min != BatchSize || max != BatchSize {
				t.Errorf("schema bounds = min %d max %d, want %d", min, max, BatchSize)
			}
			wantEnum := make([]string, 0, len(AllTypes()))
			for _, ty := range AllTypes() {
				wantEnum = append(wantEnum, string(ty))
			}
			if !sameStringSet(enum, wantEnum) {
				t.Errorf("schema type enum = %v, want %v", enum, wantEnum)
			}
		}

		// Ollama returns the model output as a JSON string inside message.content.
		content, _ := json.Marshal(suggestionOutput{Suggestions: []Suggestion{
			{Text: "one", Type: Topic},
			{Text: "two", Type: Hook},
			{Text: "three", Type: Question},
		}})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": string(content)},
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, "mistral-nemo")
	got, err := c.GenerateSuggestions(context.Background())
	if err != nil {
		t.Fatalf("GenerateSuggestions: %v", err)
	}
	want := []Suggestion{
		{Text: "one", Type: Topic},
		{Text: "two", Type: Hook},
		{Text: "three", Type: Question},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%+v want %+v", i, got[i], want[i])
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
	if _, err := c.GenerateSuggestions(context.Background()); err == nil {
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

	c := NewHTTPClient(srv.URL, "mistral-nemo")
	if _, err := c.GenerateSuggestions(context.Background()); err == nil {
		t.Fatal("expected a parse error for malformed model output, got nil")
	}
}

// decodeSchemaShape digs the array bounds and the per-item type enum out of the
// suggestion schema so the test can confirm the schema references the expected
// constant and constrains type to the four known kinds. Returns ok only if the
// bounds match BatchSize.
func decodeSchemaShape(raw json.RawMessage) (min, max int, typeEnum []string, ok bool) {
	var s struct {
		Properties struct {
			Suggestions struct {
				MinItems int `json:"minItems"`
				MaxItems int `json:"maxItems"`
				Items    struct {
					Properties struct {
						Text struct {
							Type string `json:"type"`
						} `json:"text"`
						Type struct {
							Type string   `json:"type"`
							Enum []string `json:"enum"`
						} `json:"type"`
					} `json:"properties"`
					Required []string `json:"required"`
				} `json:"items"`
			} `json:"suggestions"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, 0, nil, false
	}
	return s.Properties.Suggestions.MinItems, s.Properties.Suggestions.MaxItems,
		s.Properties.Suggestions.Items.Properties.Type.Enum,
		s.Properties.Suggestions.MinItems == BatchSize &&
			s.Properties.Suggestions.MaxItems == BatchSize
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]bool, len(b))
	for _, x := range b {
		seen[x] = true
	}
	for _, x := range a {
		if !seen[x] {
			return false
		}
	}
	return true
}

// TestHTTPClientSmoke is the real-network smoke test, matching
// internal/generation's. It is skipped unless NOMI_OLLAMA_HOST is set, so the
// default test run does not depend on external infrastructure.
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
	got, err := c.GenerateSuggestions(context.Background())
	if err != nil {
		t.Fatalf("smoke GenerateSuggestions: %v", err)
	}
	if len(got) != BatchSize {
		t.Fatalf("smoke: expected %d suggestions, got %d (%v)", BatchSize, len(got), got)
	}
	for i, s := range got {
		if !s.Type.Valid() {
			t.Errorf("smoke: suggestion %d has invalid type %q", i, s.Type)
		}
	}
}
