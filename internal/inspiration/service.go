package inspiration

import (
	"context"
	"fmt"
	"strings"
)

// Service produces a batch of Content Suggestions on demand. It has a single
// collaborator — the OllamaClient — and persists nothing: a generated batch is
// returned to the caller and forgotten, because Content Suggestions have no
// lifecycle of their own (see CONTEXT.md). The service validates that the model
// returned exactly BatchSize non-empty, distinct suggestions, each tagged with
// a recognized Type; anything else is a loud failure rather than a partial
// batch, mirroring how internal/generation's service rejects a wrong candidate
// count.
type Service struct {
	ollama OllamaClient
}

// NewService wires the service's single collaborator.
func NewService(ollama OllamaClient) *Service { return &Service{ollama: ollama} }

// Generate asks the model for a batch of Content Suggestions and validates it.
// It returns the batch on success. On any model failure, a wrong count, an
// empty entry, an unknown Type, or a duplicate suggestion, it returns a clear
// error and yields no batch for this request — the frontend keeps whatever it
// already had visible rather than blanking the page.
func (s *Service) Generate(ctx context.Context) ([]Suggestion, error) {
	suggestions, err := s.ollama.GenerateSuggestions(ctx)
	if err != nil {
		return nil, fmt.Errorf("inspiration: generate: %w", err)
	}
	if len(suggestions) != BatchSize {
		return nil, fmt.Errorf(
			"inspiration: model returned %d suggestions, expected exactly %d",
			len(suggestions), BatchSize,
		)
	}
	for i, s := range suggestions {
		if strings.TrimSpace(s.Text) == "" {
			return nil, fmt.Errorf("inspiration: model returned an empty suggestion at position %d", i)
		}
		if !s.Type.Valid() {
			return nil, fmt.Errorf("inspiration: model returned suggestion %d with an invalid type %q", i, s.Type)
		}
	}
	if dup, ok := firstDuplicate(suggestions); ok {
		return nil, fmt.Errorf("inspiration: model returned a duplicate suggestion: %q", dup)
	}
	return suggestions, nil
}

// firstDuplicate returns the first entry whose normalized text collides with an
// earlier one, comparing case-insensitively after trimming whitespace (so "Foo"
// and " foo " count as the same idea). Returns "", false when every entry is
// distinct. Type is deliberately ignored: two ideas that say the same thing in
// different columns are still the same idea, and the /ideas page would render
// the duplicate text twice.
func firstDuplicate(in []Suggestion) (string, bool) {
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		key := strings.ToLower(strings.TrimSpace(s.Text))
		if _, ok := seen[key]; ok {
			return s.Text, true
		}
		seen[key] = struct{}{}
	}
	return "", false
}
