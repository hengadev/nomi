package joboffer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// HTTPExtractor is the Extractor backed by a real self-hosted Ollama instance.
//
// Given a job posting's raw page text/HTML (whatever the BrightDataClient
// returned), it builds a prompt and JSON Schema and calls Ollama's chat API with
// structured outputs (the schema passed as the request's `format` field), then
// parses the title/company/location/description the model emitted. Using
// structured outputs — not tool-calling — keeps the integration independent of
// whether a future model swap supports tool use, exactly as internal/generation
// and internal/inspiration do (see docs/prd/content-suggestion-capability.md).
//
// This is the deliberate resilience layer CONTEXT.md's Flagged ambiguities calls
// for: the extraction runs over raw page text rather than a per-site scrape, so
// it survives markup changes on any one job board and is agnostic to which
// BrightData product produced the text.
type HTTPExtractor struct {
	host  string
	model string
	http  *http.Client
}

// NewHTTPExtractor builds an extractor targeting the given Ollama host and
// model.
func NewHTTPExtractor(host, model string) *HTTPExtractor {
	return &HTTPExtractor{
		host:  host,
		model: model,
		http:  &http.Client{Timeout: 2 * time.Minute},
	}
}

var _ Extractor = (*HTTPExtractor)(nil)

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model    string          `json:"model"`
	Messages []chatMessage   `json:"messages"`
	Stream   bool            `json:"stream"`
	Format   json.RawMessage `json:"format,omitempty"`
}

type chatResponse struct {
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	Error string `json:"error,omitempty"`
}

// extractedFields is the JSON shape the model is constrained to return — the
// four fields a Job Offer stores. It maps 1:1 onto CapturedFields.
type extractedFields struct {
	Title       string `json:"title"`
	Company     string `json:"company"`
	Location    string `json:"location"`
	Description string `json:"description"`
}

// Extract parses the title/company/location/description out of a job posting's
// raw page text via a single Ollama structured-output call. It returns whatever
// the model produced; the Capture service is responsible for persisting it.
func (e *HTTPExtractor) Extract(ctx context.Context, rawPage string) (CapturedFields, error) {
	rawPage = strings.TrimSpace(rawPage)
	if rawPage == "" {
		return CapturedFields{}, errorsEmptyPage()
	}

	payload := chatRequest{
		Model: e.model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt()},
			{Role: "user", Content: userPrompt(rawPage)},
		},
		Stream: false,
		Format: fieldsSchema(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return CapturedFields{}, fmt.Errorf("job offer: marshal extraction request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.host+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return CapturedFields{}, fmt.Errorf("job offer: build extraction request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.http.Do(req)
	if err != nil {
		return CapturedFields{}, fmt.Errorf("job offer: call ollama: %w", err)
	}
	defer resp.Body.Close()

	var cr chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		return CapturedFields{}, fmt.Errorf("job offer: decode ollama response: %w", err)
	}
	if cr.Error != "" {
		return CapturedFields{}, fmt.Errorf("job offer: ollama error: %s", cr.Error)
	}

	var out extractedFields
	if err := json.Unmarshal([]byte(cr.Message.Content), &out); err != nil {
		return CapturedFields{}, fmt.Errorf("job offer: parse model output as JSON: %w (raw=%q)", err, cr.Message.Content)
	}
	return CapturedFields{
		Title:       out.Title,
		Company:     out.Company,
		Location:    out.Location,
		Description: out.Description,
	}, nil
}

// errorsEmptyPage is the error returned when the extractor is asked to parse an
// empty page — a fetch that returned nothing useful. Factored out so tests can
// assert on the message without depending on construction order.
func errorsEmptyPage() error {
	return errors.New("job offer: extract: raw page is empty (BrightData returned no body)")
}

// systemPrompt sets the role: a precise extractor that lifts only what the page
// actually states. The instruction to use empty strings for anything absent
// (rather than inventing) keeps the model honest about postings that omit a
// field, so a missing location is stored as "" not a guess — matching the wire
// shape's never-omit invariant.
func systemPrompt() string {
	return "You extract the structured fields of a single job posting from its raw " +
		"page text or HTML. Pull exactly four fields: the job title, the hiring " +
		"company, the location, and a short plain-text description (a 1-3 sentence " +
		"summary of the role, distilled from the posting — not the whole page). " +
		"Report only what the page actually states; if a field is genuinely absent, " +
		"return an empty string for it rather than guessing. Strip all markup, " +
		"navigation, and boilerplate from the values. Do not add commentary."
}

func userPrompt(rawPage string) string {
	return "From the job posting page below, extract the title, company, location, " +
		"and a short description. Respond ONLY with JSON of the shape " +
		"{\"title\": \"...\", \"company\": \"...\", \"location\": \"...\", " +
		"\"description\": \"...\"}.\n\n" +
		"PAGE:\n" + rawPage
}

// fieldsSchema is the JSON Schema handed to Ollama's `format` field for
// structured output. Each property is a plain string and all four are required,
// so the model can only emit the exact object the extractor decodes — no extra
// keys, no missing keys, no guessing the shape.
func fieldsSchema() json.RawMessage {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"title":       map[string]any{"type": "string"},
			"company":     map[string]any{"type": "string"},
			"location":    map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
		},
		"required":             []string{"title", "company", "location", "description"},
		"additionalProperties": false,
	}
	b, err := json.Marshal(schema)
	if err != nil {
		// schema is a static structure; marshalling it cannot fail in practice.
		panic(fmt.Sprintf("job offer: marshal fields schema: %v", err))
	}
	return b
}
