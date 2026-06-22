package inspiration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// HTTPClient is the OllamaClient backed by a real self-hosted Ollama instance.
//
// It builds a prompt and JSON Schema that ask for a batch of Content
// Suggestions with no Article text as input (this is pre-writing inspiration,
// not derived from a specific piece), calls Ollama's chat API with structured
// outputs (the schema passed as the request's `format` field), and parses the
// returned ideas. Using structured outputs — not tool-calling — keeps the
// integration independent of whether a future model swap supports tool use,
// matching internal/generation's adapter (see
// docs/prd/content-suggestion-capability.md).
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

// suggestionOutput is the JSON shape the model is constrained to return.
type suggestionOutput struct {
	Suggestions []Suggestion `json:"suggestions"`
}

// GenerateSuggestions asks the model for a batch of Content Suggestions with no
// Article as input. It returns the raw list the model produced; the service is
// responsible for asserting the count, distinctness, and type-correctness.
func (c *HTTPClient) GenerateSuggestions(ctx context.Context) ([]Suggestion, error) {
	payload := chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt()},
			{Role: "user", Content: userPrompt()},
		},
		Stream: false,
		Format: suggestionSchema(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("inspiration: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.host+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("inspiration: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("inspiration: call ollama: %w", err)
	}
	defer resp.Body.Close()

	var cr chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		return nil, fmt.Errorf("inspiration: decode ollama response: %w", err)
	}
	if cr.Error != "" {
		return nil, fmt.Errorf("inspiration: ollama error: %s", cr.Error)
	}

	var out suggestionOutput
	if err := json.Unmarshal([]byte(cr.Message.Content), &out); err != nil {
		return nil, fmt.Errorf("inspiration: parse model output as JSON: %w (raw=%q)", err, cr.Message.Content)
	}
	return out.Suggestions, nil
}

// systemPrompt sets the role: a writing coach that proposes what to write about
// next. Content Suggestions are pre-Article inspiration, so no published piece
// is referenced; the emphasis is on concrete, evocative, self-contained ideas
// rather than generic topics. It names the four Content Suggestion types and
// asks for a spread across them — the type discriminant on each item is what
// the /ideas page groups its columns on, and a batch clustered on a single type
// would leave three empty columns, so the prompt steers toward a mix.
func systemPrompt() string {
	return "You are a writing coach for a practitioner who publishes a personal blog " +
		"and then turns what they write into social posts. Propose what they should " +
		"write about NEXT, before anything is drafted. Each suggestion is a single " +
		"concrete, evocative idea that could seed a whole piece — a specific moment, " +
		"question, tension, or reframing, not a generic topic. Prefer the vivid and " +
		"specific ('the deploy pipeline that lied to us') over the abstract ('devops'). " +
		"Never reference any specific article: the user has not written one yet. " +
		"Tag every suggestion with exactly one of four types: \"topic\" (a subject " +
		"area worth exploring), \"hook\" (a sharp opener that would grab a reader), " +
		"\"angle\" (a lens or framing on a subject), or \"question\" (an open question " +
		"worth chasing). Spread the batch across all four types rather than " +
		"clustering on one — a reader looking for somewhere to start is served by a " +
		"mix. Plain text, no numbering, no preamble."
}

func userPrompt() string {
	return fmt.Sprintf(
		"Give me exactly %d distinct ideas for what to write about next, each tagged "+
			"with one of the four types (topic, hook, angle, question). Mix across the "+
			"types — do not return all of one type. Each idea's text must be a "+
			"complete, standalone phrase or sentence — specific and evocative, not a "+
			"generic topic — and as different from the others as possible, both in "+
			"wording AND in type. Respond ONLY with JSON of the shape "+
			"{\"suggestions\": [{\"text\": \"...\", \"type\": \"topic\"}, ...]}.",
		BatchSize,
	)
}

// suggestionSchema is the JSON Schema handed to Ollama's `format` field for
// structured output. minItems/maxItems both reference the same constant as the
// prompt, so the two never drift. Each item is constrained to an object with a
// text string and a type whose enum is built from AllTypes, so the model can
// only emit one of the four known kinds — the same guarantee the shared
// platform values enjoy via their Valid() check.
func suggestionSchema() json.RawMessage {
	n := BatchSize
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"suggestions": map[string]any{
				"type":     "array",
				"items":    suggestionItemSchema(),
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
		panic(fmt.Sprintf("inspiration: marshal suggestion schema: %v", err))
	}
	return b
}

// suggestionItemSchema is the per-item shape: a non-negotiable object with a
// text string and a type drawn from a closed enum built from AllTypes.
func suggestionItemSchema() map[string]any {
	enums := make([]any, 0, len(AllTypes()))
	for _, t := range AllTypes() {
		enums = append(enums, string(t))
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"text": map[string]any{"type": "string"},
			"type": map[string]any{
				"type": "string",
				"enum": enums,
			},
		},
		"required":             []string{"text", "type"},
		"additionalProperties": false,
	}
}
