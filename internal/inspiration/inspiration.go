// Package inspiration generates Content Suggestions — topics, hooks, angles, or
// questions Nomi proposes for the user to consider writing about next.
//
// Unlike internal/generation (which turns a published Article into Post
// Suggestions), Content Suggestions are generated with NO Article as input: they
// are pure pre-writing inspiration. Per CONTEXT.md they have no lifecycle of
// their own — no Approval, no Review, and nothing is persisted. This package
// therefore talks only to Ollama; there is no repository, and a generated batch
// is returned straight to the caller and forgotten.
//
// The shape mirrors internal/generation at the minimum needed here: an Ollama
// adapter that builds a prompt and JSON Schema and calls Ollama's structured-
// output chat API (the schema passed as the request's `format` field, not
// tool-calling), and a thin service that validates the returned batch. Each
// suggestion carries a Type discriminant (topic | hook | angle | question),
// validated the same way the shared platform package validates its values: a
// named string type with a Valid() predicate the service calls.
package inspiration

import "context"

// BatchSize is how many Content Suggestions the model is asked (and required)
// to produce per request. It is the single source of truth referenced by both
// the prompt-building and schema-building in the Ollama adapter, and by the
// service's count validation — never a duplicated magic number.
const BatchSize = 8

// Type is the kind of a Content Suggestion — the discriminant the /ideas page
// groups its four columns on. The string value is what is exchanged over JSON
// and what the Ollama schema's enum constrains the model to.
type Type string

const (
	// Topic: a subject area worth exploring.
	Topic Type = "topic"
	// Hook: a sharp opener that would grab a reader.
	Hook Type = "hook"
	// Angle: a lens or framing on a subject.
	Angle Type = "angle"
	// Question: an open question worth chasing.
	Question Type = "question"
)

// AllTypes returns every Content Suggestion type supported at this scope, in a
// stable order. The order is also the column order the /ideas page renders and
// the enum order the JSON Schema advertises, so the two never drift.
func AllTypes() []Type { return []Type{Topic, Hook, Angle, Question} }

// Valid reports whether t is one of the supported Content Suggestion types.
// This is the predicate the service calls to reject an unknown type the model
// emitted (defense in depth on top of the schema's enum) — the same validation
// idiom the shared platform package uses for platform values.
func (t Type) Valid() bool {
	switch t {
	case Topic, Hook, Angle, Question:
		return true
	}
	return false
}

// Suggestion is one Content Suggestion: the idea text plus its Type
// discriminant. Type is what the /ideas page groups its columns on
// (Topic/Hook/Angle/Question); Text is the idea itself.
type Suggestion struct {
	Text string `json:"text"`
	Type Type   `json:"type"`
}

// OllamaClient produces a batch of Content Suggestions with no Article input.
// Implementations own prompt/schema building and the HTTP call; they return
// whatever the model produced. The service validates the count, distinctness,
// and type-correctness of the result.
type OllamaClient interface {
	GenerateSuggestions(ctx context.Context) ([]Suggestion, error)
}
