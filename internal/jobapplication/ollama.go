package jobapplication

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// HTTPClient is the OllamaClient backed by a real self-hosted Ollama instance.
//
// Given a Job Offer's requirements and the chosen Variant's metadata, it builds
// a prompt and JSON Schema and calls Ollama's chat API with structured outputs
// (the schema passed as the request's `format` field), then reads the drafted
// cover letter out of the model's response. Using structured outputs — not
// tool-calling — keeps the integration independent of whether a future model
// swap supports tool use, exactly as internal/generation, internal/inspiration,
// internal/joboffer's extractor, and internal/jobmatch all do.
//
// A cover letter is free-form prose rather than constrained fields, but it is
// still returned through a single-field JSON object ({coverLetter: "..."}) so
// the letter body is extracted deterministically: the structured-output
// contract forces the model to emit exactly that object, so there is no
// preamble ("Sure, here is your cover letter:") to strip and no risk of
// truncating the letter at a stray delimiter.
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

// letterOutput is the JSON shape the model is constrained to return: a single
// coverLetter string. The schema's additionalProperties:false plus the
// required field keep the model to exactly this shape.
type letterOutput struct {
	CoverLetter string `json:"coverLetter"`
}

// DraftCoverLetter asks the model to draft a cover letter for the Job Offer,
// grounded in the chosen Variant's stack/signals/summary, in a single
// structured-output call. It returns the letter body. An empty result is
// treated as a generation failure (the service re-checks non-emptiness rather
// than trusting the model).
func (c *HTTPClient) DraftCoverLetter(ctx context.Context, offer JobOfferInput, variant VariantInput) (string, error) {
	payload := chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt()},
			{Role: "user", Content: userPrompt(offer, variant)},
		},
		Stream: false,
		Format: letterSchema(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("job application: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.host+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("job application: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("job application: call ollama: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("job application: ollama returned %s", resp.Status)
	}

	var cr chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		return "", fmt.Errorf("job application: decode ollama response: %w", err)
	}
	if cr.Error != "" {
		return "", fmt.Errorf("job application: ollama error: %s", cr.Error)
	}

	var out letterOutput
	if err := json.Unmarshal([]byte(cr.Message.Content), &out); err != nil {
		return "", fmt.Errorf("job application: parse model output as JSON: %w (raw=%q)", err, cr.Message.Content)
	}
	return out.CoverLetter, nil
}

// systemPrompt sets the role: a cover-letter writer who grounds the letter in
// the candidate's real resume-variant work (the Variant's aggregated stack and
// signals, drawn from the projects that compose it) and the role's
// requirements, writing a single complete letter — not a commentary about it.
func systemPrompt() string {
	return "You are a cover-letter writer. Given a job posting and the " +
		"candidate's resume variant metadata (the role-tailored resume they " +
		"will submit), write ONE complete, ready-to-send cover letter. Ground " +
		"every claim in the variant's real stack and signals — never invent " +
		"experience the metadata does not support. Address the role's stated " +
		"requirements directly. Write the letter itself, in full, not a summary " +
		"of or commentary about the letter. No preamble, no sign-off note about " +
		"the task — just the letter body."
}

// userPrompt renders the Job Offer's requirements and the chosen Variant's
// metadata into the prompt the model drafts against. The instruction repeats
// the "respond only with the JSON object" rule next to the data, and points the
// model at the one resume variant it is writing for.
func userPrompt(offer JobOfferInput, variant VariantInput) string {
	var b strings.Builder
	b.WriteString("JOB POSTING:\n")
	b.WriteString("Title: " + offer.Title + "\n")
	b.WriteString("Company: " + offer.Company + "\n")
	b.WriteString("Location: " + offer.Location + "\n")
	b.WriteString("Description:\n" + offer.Description + "\n\n")
	b.WriteString("CANDIDATE'S RESUME VARIANT (write the letter for this one variant):\n")
	fmt.Fprintf(&b, "name: %s\n", variant.Name)
	fmt.Fprintf(&b, "stack: %s\n", strings.Join(variant.Stack, ", "))
	fmt.Fprintf(&b, "signals: %s\n", strings.Join(variant.Signals, ", "))
	fmt.Fprintf(&b, "summary: %s\n", variant.Summary)
	b.WriteString("\nDraft the cover letter. Respond ONLY with JSON of the shape " +
		"{\"coverLetter\": \"...\"} where the value is the full letter body. Ground " +
		"every claim in the variant's real stack and signals above; do not invent " +
		"experience that is not there.")
	return b.String()
}

// letterSchema is the JSON Schema handed to Ollama's `format` field for
// structured output: a single required coverLetter string. The constraint is
// what makes extraction deterministic — the model can only emit this object, so
// the letter body is read straight out of it with no preamble handling.
func letterSchema() json.RawMessage {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"coverLetter": map[string]any{"type": "string"},
		},
		"required":             []string{"coverLetter"},
		"additionalProperties": false,
	}
	b, err := json.Marshal(schema)
	if err != nil {
		// schema is a static structure; marshalling it cannot fail in practice.
		panic(fmt.Sprintf("job application: marshal letter schema: %v", err))
	}
	return b
}
