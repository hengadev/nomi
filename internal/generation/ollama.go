package generation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"nomi/internal/shared/platform"
)

// HTTPClient is the OllamaClient backed by a real self-hosted Ollama instance.
//
// It builds a platform-specific prompt and JSON Schema, calls Ollama's chat API
// with structured outputs (the schema is passed as the request's `format`
// field), and parses the returned candidate bodies. Using structured outputs —
// not tool-calling — keeps the integration independent of whether a future model
// swap supports tool use (see docs/prd/content-suggestion-capability.md).
type HTTPClient struct {
	host  string
	model string
	http  *http.Client
}

// NewHTTPClient builds an adapter targeting the given Ollama host and model.
func NewHTTPClient(host, model string) *HTTPClient {
	return &HTTPClient{
		host:  host,
		model: model,
		http:  &http.Client{Timeout: 2 * time.Minute},
	}
}

var _ OllamaClient = (*HTTPClient)(nil)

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

// candidateOutput is the JSON shape the model is constrained to return.
type candidateOutput struct {
	Suggestions []string `json:"suggestions"`
}

// GenerateCandidates asks the model for candidate posts for one platform, drawn
// from the article's content. It returns the raw list the model produced; the
// service is responsible for asserting the count is correct.
func (c *HTTPClient) GenerateCandidates(ctx context.Context, p platform.Platform, articleURL, articleContent string) ([]string, error) {
	if !p.Valid() {
		return nil, fmt.Errorf("generation: invalid platform %q", p)
	}

	payload := chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt(p)},
			{Role: "user", Content: userPrompt(p, articleContent)},
		},
		Stream: false,
		Format: candidateSchema(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("generation: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.host+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("generation: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("generation: call ollama: %w", err)
	}
	defer resp.Body.Close()

	var cr chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		return nil, fmt.Errorf("generation: decode ollama response: %w", err)
	}
	if cr.Error != "" {
		return nil, fmt.Errorf("generation: ollama error: %s", cr.Error)
	}

	var out candidateOutput
	if err := json.Unmarshal([]byte(cr.Message.Content), &out); err != nil {
		return nil, fmt.Errorf("generation: parse model output as JSON: %w (raw=%q)", err, cr.Message.Content)
	}
	return out.Suggestions, nil
}

// systemPrompt injects the platform-specific constraints the PRD calls for:
// short/single-post/punchy for X, longer/professional for LinkedIn.
func systemPrompt(p platform.Platform) string {
	switch p {
	case platform.X:
		return "You write punchy single X (Twitter) posts distilled from a published article. " +
			"Constraints: exactly ONE post (never a thread), short and under 280 characters, plain text, " +
			"no hashtag stuffing. Lead with a sharp hook."
	case platform.LinkedIn:
		return "You write professional LinkedIn posts distilled from a published article. " +
			"Constraints: a single longer post with a substantive, professional tone; use line breaks " +
			"for readability; no emoji spam. Lead with an insight, not a humblebrag."
	default:
		return "You write social posts distilled from a published article."
	}
}

func userPrompt(p platform.Platform, content string) string {
	return fmt.Sprintf(
		"Based on the article below, write exactly %d distinct candidate posts for %s. "+
			"Each candidate must be a complete, standalone post that respects the platform's constraints. "+
			"Respond ONLY with JSON of the shape {\"suggestions\": [\"...\", \"...\"]}.\n\n"+
			"ARTICLE:\n%s",
		ExpectedCandidatesPerPlatform, platformDisplayName(p), content,
	)
}

func platformDisplayName(p platform.Platform) string {
	switch p {
	case platform.X:
		return "X (Twitter)"
	case platform.LinkedIn:
		return "LinkedIn"
	default:
		return string(p)
	}
}

// candidateSchema is the JSON Schema handed to Ollama's `format` field for
// structured output. minItems/maxItems both reference the same constant as the
// prompt, so the two never drift.
func candidateSchema() json.RawMessage {
	n := ExpectedCandidatesPerPlatform
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"suggestions": map[string]any{
				"type":     "array",
				"items":    map[string]any{"type": "string"},
				"minItems": n,
				"maxItems": n,
			},
		},
		"required":             []string{"suggestions"},
		"additionalProperties": false,
	}
	b, err := json.Marshal(schema)
	if err != nil {
		// schema is a static structure; marshalling it cannot fail in practice.
		panic(fmt.Sprintf("generation: marshal candidate schema: %v", err))
	}
	return b
}
