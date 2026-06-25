package jobmatch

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

// HTTPClient is the OllamaClient backed by a real self-hosted Ollama instance.
//
// Given a Job Offer's requirements and every eligible Variant's metadata, it
// builds a prompt and JSON Schema and calls Ollama's chat API with structured
// outputs (the schema passed as the request's `format` field), then parses the
// ranked candidates the model emitted. Using structured outputs — not
// tool-calling — keeps the integration independent of whether a future model
// swap supports tool use, exactly as internal/generation and internal/inspiration
// (and internal/joboffer's extractor) do.
//
// The adapter never assigns fit levels a numeric weight: the schema constrains
// each candidate's fitLevel to the enum strong/moderate/weak, so the model can
// only emit the qualitative judgement CONTEXT.md calls for. The Service re-
// validates that enum (defense in depth) rather than trusting the schema alone.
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

// rankedOutput is the JSON shape the model is constrained to return: one entry
// per input Variant, in best-fit-first order. It maps onto a slice of Candidates
// carrying only Variant/FitLevel/Rationale (Rank/ID/MatchID/CreatedAt are zero
// here and assigned later by the Service/Store).
type rankedOutput struct {
	Candidates []rankedEntry `json:"candidates"`
}

type rankedEntry struct {
	Variant   string `json:"variant"`
	FitLevel  string `json:"fitLevel"`
	Rationale string `json:"rationale"`
}

// Match asks the model to rank the given Variants against the Job Offer's
// requirements in a single structured-output call. It returns one Candidate per
// input Variant in the model's output order (best-fit first); the Service
// validates completeness and assigns rank. A call with no Variants is rejected
// up front — ranking nothing is not a meaningful request — so the adapter never
// sends the model an empty candidate list.
func (c *HTTPClient) Match(ctx context.Context, offer JobOfferInput, variants []VariantInput) ([]Candidate, error) {
	if len(variants) == 0 {
		return nil, errors.New("job match: rank requires at least one variant")
	}

	payload := chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt()},
			{Role: "user", Content: userPrompt(offer, variants)},
		},
		Stream: false,
		Format: rankedSchema(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("job match: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.host+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("job match: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("job match: call ollama: %w", err)
	}
	defer resp.Body.Close()

	var cr chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		return nil, fmt.Errorf("job match: decode ollama response: %w", err)
	}
	if cr.Error != "" {
		return nil, fmt.Errorf("job match: ollama error: %s", cr.Error)
	}

	var out rankedOutput
	if err := json.Unmarshal([]byte(cr.Message.Content), &out); err != nil {
		return nil, fmt.Errorf("job match: parse model output as JSON: %w (raw=%q)", err, cr.Message.Content)
	}
	candidates := make([]Candidate, 0, len(out.Candidates))
	for _, e := range out.Candidates {
		candidates = append(candidates, Candidate{
			Variant:   e.Variant,
			FitLevel:  FitLevel(e.FitLevel),
			Rationale: e.Rationale,
		})
	}
	return candidates, nil
}

// systemPrompt sets the role: a recruiter-like judge that ranks every given
// Variant against one role, using only the qualitative Strong/Moderate/Weak
// vocabulary and a short rationale — and explicitly forbids a numeric score, so
// the model cannot smuggle in the very thing CONTEXT.md rules out. Each Variant
// is a role-tailored resume; its stack/signals/summary are the union of the
// projects that compose it, so the model judges the resume's overall coverage,
// not a single project.
func systemPrompt() string {
	return "You are a technical recruiter comparing a set of the candidate's " +
		"resume variants (each a role-tailored resume) against one job posting. " +
		"Rank how well each variant fits the role. For EVERY variant given, " +
		"output exactly one entry, ordered best-fit first. Assign each a " +
		"qualitative fit level — strong, moderate, or weak — based on how closely " +
		"the variant's stack and signals match what the role asks for, and write a " +
		"single short sentence explaining why. Never compute or mention a numeric " +
		"score, percentage, or ranking number: fit is qualitative. Never omit a " +
		"variant, never invent one that was not given, and never duplicate one."
}

// userPrompt renders the Job Offer's requirements and every Variant's metadata
// into the prompt the model ranks against. The Variant catalogue is numbered so
// the model can reference each by its declared name, and the instruction
// repeats the qualitative-only / cover-every-one rules so they sit next to the
// data, not just in the system message.
func userPrompt(offer JobOfferInput, variants []VariantInput) string {
	var b strings.Builder
	b.WriteString("JOB POSTING:\n")
	b.WriteString("Title: " + offer.Title + "\n")
	b.WriteString("Company: " + offer.Company + "\n")
	b.WriteString("Location: " + offer.Location + "\n")
	b.WriteString("Description:\n" + offer.Description + "\n\n")
	b.WriteString("CANDIDATE'S RESUME VARIANTS (one entry per variant, by name):\n")
	for i, v := range variants {
		fmt.Fprintf(&b, "%d. name: %s\n", i+1, v.Name)
		fmt.Fprintf(&b, "   stack: %s\n", strings.Join(v.Stack, ", "))
		fmt.Fprintf(&b, "   signals: %s\n", strings.Join(v.Signals, ", "))
		fmt.Fprintf(&b, "   summary: %s\n", v.Summary)
	}
	b.WriteString("\nRank every variant above against the job posting, best-fit " +
		"first. Respond ONLY with JSON of the shape {\"candidates\": " +
		"[{\"variant\": \"<name>\", \"fitLevel\": \"strong|moderate|weak\", " +
		"\"rationale\": \"...\"}, ...]}. Use each variant's name exactly as " +
		"given; include every variant exactly once; use only strong, moderate, " +
		"or weak for fitLevel.")
	return b.String()
}

// rankedSchema is the JSON Schema handed to Ollama's `format` field for
// structured output. The candidates array carries one object per Variant, each
// with a variant name, a fitLevel constrained to the strong/moderate/weak enum,
// and a rationale string. The enum is the mechanism that keeps fit qualitative:
// the model physically cannot emit a number here, only one of the three levels.
func rankedSchema() json.RawMessage {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"candidates": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"variant":   map[string]any{"type": "string"},
						"fitLevel":  map[string]any{"type": "string", "enum": []string{"strong", "moderate", "weak"}},
						"rationale": map[string]any{"type": "string"},
					},
					"required":             []string{"variant", "fitLevel", "rationale"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"candidates"},
		"additionalProperties": false,
	}
	b, err := json.Marshal(schema)
	if err != nil {
		// schema is a static structure; marshalling it cannot fail in practice.
		panic(fmt.Sprintf("job match: marshal ranked schema: %v", err))
	}
	return b
}
