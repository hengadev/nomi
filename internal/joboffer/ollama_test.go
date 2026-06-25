package joboffer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestHTTPExtractorParsesFields drives the real extractor against a fake Ollama
// server (no network) and confirms it parses the structured output into the four
// CapturedFields, and that the request it sent carried stream=false plus the
// fields JSON Schema in the `format` slot.
func TestHTTPExtractorParsesFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Stream {
			t.Error("expected stream=false")
		}
		if props, ok := decodeFieldsSchema(req.Format); !ok {
			t.Error("expected the fields JSON schema in the format field")
		} else {
			for _, field := range []string{"title", "company", "location", "description"} {
				if props[field] != "string" {
					t.Errorf("schema property %q = %q, want \"string\"", field, props[field])
				}
			}
		}

		// Ollama returns the model output as a JSON string inside message.content.
		content, _ := json.Marshal(extractedFields{
			Title:       "Senior Backend Engineer",
			Company:     "Acme",
			Location:    "Remote",
			Description: "Build Go services.",
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": string(content)},
		})
	}))
	defer srv.Close()

	c := NewHTTPExtractor(srv.URL, "mistral-nemo")
	got, err := c.Extract(context.Background(), "<html>a raw job posting page</html>")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	want := CapturedFields{
		Title: "Senior Backend Engineer", Company: "Acme",
		Location: "Remote", Description: "Build Go services.",
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// TestHTTPExtractorSurfacesOllamaError confirms an error reported by Ollama in
// the response body is surfaced (not silently swallowed).
func TestHTTPExtractorSurfacesOllamaError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "model not found"})
	}))
	defer srv.Close()

	c := NewHTTPExtractor(srv.URL, "nope")
	if _, err := c.Extract(context.Background(), "some page"); err == nil {
		t.Fatal("expected an error for ollama's error response, got nil")
	}
}

// TestHTTPExtractorRejectsMalformedOutput confirms a model reply that is not the
// constrained JSON shape surfaces as a parse error rather than a panic.
func TestHTTPExtractorRejectsMalformedOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": "not json at all"},
		})
	}))
	defer srv.Close()

	c := NewHTTPExtractor(srv.URL, "mistral-nemo")
	if _, err := c.Extract(context.Background(), "some page"); err == nil {
		t.Fatal("expected a parse error for malformed model output, got nil")
	}
}

// TestHTTPExtractorEmptyPage confirms an empty raw page (a BrightData fetch that
// returned nothing) surfaces as a clear error rather than being sent to Ollama.
func TestHTTPExtractorEmptyPage(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
	}))
	defer srv.Close()

	c := NewHTTPExtractor(srv.URL, "mistral-nemo")
	for _, in := range []string{"", "   ", "\n\t"} {
		if _, err := c.Extract(context.Background(), in); err == nil {
			t.Fatalf("expected an error for empty page %q, got nil", in)
		}
	}
	if called {
		t.Fatal("an empty page must short-circuit before calling Ollama")
	}
}

// decodeFieldsSchema digs the property name->type map out of the fields schema
// so the test can confirm all four fields are present and typed as strings.
func decodeFieldsSchema(raw json.RawMessage) (map[string]string, bool) {
	var s struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, false
	}
	if len(s.Properties) == 0 {
		return nil, false
	}
	out := make(map[string]string, len(s.Properties))
	for k, v := range s.Properties {
		out[k] = v.Type
	}
	return out, true
}

// TestExtractFixtureEndToEnd is the fixture-based extraction test the issue's
// 5th acceptance criterion calls for: a representative raw job-posting page is
// fed through the extractor against a fake Ollama server, proving the
// prompt/schema/parsing logic works on realistic input independent of any live
// BrightData call. The fake server asserts the prompt handed the model actually
// contains the page text, then returns canned fields.
func TestExtractFixtureEndToEnd(t *testing.T) {
	const fixturePage = `<html><head><title>Senior Backend Engineer at Acme</title></head>` +
		`<body><h1>Senior Backend Engineer</h1><p>Acme — Remote</p>` +
		`<div>We are hiring a backend engineer to build Go services and run them` +
		` in production. You will own APIs end to end.</div></body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		// The user prompt must carry the raw page verbatim so the model has the
		// text to extract from.
		gotPage := false
		for _, m := range req.Messages {
			if m.Role == "user" && strings.Contains(m.Content, "Senior Backend Engineer") && strings.Contains(m.Content, "Acme") {
				gotPage = true
			}
		}
		if !gotPage {
			t.Error("user prompt did not contain the fixture page text")
		}
		content, _ := json.Marshal(extractedFields{
			Title:       "Senior Backend Engineer",
			Company:     "Acme",
			Location:    "Remote",
			Description: "Backend engineer building Go services in production.",
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": string(content)},
		})
	}))
	defer srv.Close()

	got, err := NewHTTPExtractor(srv.URL, "mistral-nemo").Extract(context.Background(), fixturePage)
	if err != nil {
		t.Fatalf("Extract fixture: %v", err)
	}
	if got.Title != "Senior Backend Engineer" || got.Company != "Acme" {
		t.Fatalf("fixture extraction: got %+v", got)
	}
}

// TestHTTPExtractorSmoke is the real-network smoke test, matching
// internal/generation's. It is skipped unless NOMI_OLLAMA_HOST is set, so the
// default test run does not depend on external infrastructure. It confirms the
// extractor returns all four fields (not necessarily correct values — the model
// decides — just the shape) for a realistic fixture page.
func TestHTTPExtractorSmoke(t *testing.T) {
	host := os.Getenv("NOMI_OLLAMA_HOST")
	if host == "" {
		t.Skip("NOMI_OLLAMA_HOST not set; skipping real-network Ollama extraction smoke test")
	}
	model := os.Getenv("NOMI_OLLAMA_MODEL")
	if model == "" {
		model = "mistral-nemo"
	}
	const page = "Senior Backend Engineer at Acme (Remote). " +
		"We are hiring a backend engineer to build Go services in production."
	got, err := NewHTTPExtractor(host, model).Extract(context.Background(), page)
	if err != nil {
		t.Fatalf("smoke Extract: %v", err)
	}
	// Title and company should always be recoverable from this fixture; the
	// others may legitimately be empty per the prompt's "absent -> empty string"
	// rule, so we only assert the two strongest signals here.
	if got.Title == "" {
		t.Errorf("smoke: expected a non-empty title, got %+v", got)
	}
	if got.Company == "" {
		t.Errorf("smoke: expected a non-empty company, got %+v", got)
	}
}
