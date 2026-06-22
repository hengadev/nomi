package inspiration

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// --- Fakes ----------------------------------------------------------------

// fakeOllama is an in-memory OllamaClient. It returns a canned batch, or an
// error, or a caller-chosen slice, and records that it was called, so a test
// can exercise every branch of the service's validation.
type fakeOllama struct {
	mu       sync.Mutex
	called   bool
	out      []Suggestion
	override bool // when true, return out verbatim (no count fixing)
	err      error
}

func (f *fakeOllama) GenerateSuggestions(ctx context.Context) ([]Suggestion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.called = true
	if f.err != nil {
		return nil, f.err
	}
	if f.override {
		return append([]Suggestion(nil), f.out...), nil
	}
	// Default: a valid batch of distinct, non-empty suggestions spread across
	// all four types.
	out := make([]Suggestion, BatchSize)
	types := AllTypes()
	for i := range out {
		out[i] = Suggestion{
			Text: "idea " + string(rune('a'+i)),
			Type: types[i%len(types)],
		}
	}
	return out, nil
}

func (f *fakeOllama) wasCalled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.called
}

func newFixture(t *testing.T) (*Service, *fakeOllama) {
	t.Helper()
	ollama := &fakeOllama{}
	return NewService(ollama), ollama
}

// distinctBatch builds a slice of n distinct, non-empty suggestions, cycling
// through the four types so the result is a valid mix.
func distinctBatch(n int) []Suggestion {
	types := AllTypes()
	out := make([]Suggestion, n)
	for i := range out {
		out[i] = Suggestion{
			Text: "distinct idea " + string(rune('a'+i)),
			Type: types[i%len(types)],
		}
	}
	return out
}

// --- Tests ----------------------------------------------------------------

// TestGenerateHappyPath verifies the service returns the model's batch
// unchanged when it is well-formed.
func TestGenerateHappyPath(t *testing.T) {
	ctx := context.Background()
	svc, ollama := newFixture(t)
	ollama.override = true
	ollama.out = distinctBatch(BatchSize)

	got, err := svc.Generate(ctx)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(got) != BatchSize {
		t.Fatalf("expected %d suggestions, got %d", BatchSize, len(got))
	}
	for i, want := range ollama.out {
		if got[i] != want {
			t.Errorf("got[%d]=%+v want %+v", i, got[i], want)
		}
	}
}

// TestGenerateModelErrorIsSurfaced confirms an outright model failure (e.g.
// Ollama unreachable) surfaces as a clear error and yields no batch.
func TestGenerateModelErrorIsSurfaced(t *testing.T) {
	ctx := context.Background()
	svc, ollama := newFixture(t)
	ollama.err = errors.New("ollama: connection refused")

	if _, err := svc.Generate(ctx); err == nil {
		t.Fatal("expected the model error to surface, got nil")
	}
}

// TestGenerateWrongCount fails loudly when the model returns the wrong number
// of suggestions, rather than truncating or padding.
func TestGenerateWrongCount(t *testing.T) {
	ctx := context.Background()
	svc, ollama := newFixture(t)
	ollama.override = true
	ollama.out = distinctBatch(BatchSize - 1)

	if _, err := svc.Generate(ctx); err == nil {
		t.Fatal("expected an error for the wrong suggestion count, got nil")
	}
}

// TestGenerateRejectsEmpty confirms a blank entry is rejected — a Content
// Suggestion must be an actual idea string, not whitespace.
func TestGenerateRejectsEmpty(t *testing.T) {
	ctx := context.Background()
	svc, ollama := newFixture(t)
	ollama.override = true
	ollama.out = distinctBatch(BatchSize)
	ollama.out[2].Text = "   "

	if _, err := svc.Generate(ctx); err == nil {
		t.Fatal("expected an error for an empty suggestion, got nil")
	}
}

// TestGenerateRejectsInvalidType confirms the type discriminant is validated:
// an item whose type is not one of the four known kinds is rejected, the same
// way an unknown platform value would be rejected elsewhere. (The Ollama
// schema's enum should already prevent this from the model side; the service
// check is the defense in depth that does not trust the model output.)
func TestGenerateRejectsInvalidType(t *testing.T) {
	ctx := context.Background()
	svc, ollama := newFixture(t)
	ollama.override = true
	ollama.out = distinctBatch(BatchSize)
	ollama.out[0].Type = "diatribe"

	if _, err := svc.Generate(ctx); err == nil {
		t.Fatal("expected an error for an invalid suggestion type, got nil")
	}
}

// TestGenerateRejectsDuplicate confirms the "distinct idea strings" acceptance
// criterion: two suggestions that normalize to the same idea are rejected,
// regardless of their type — the same wording in two columns is still a
// duplicate. This is the same idea worded slightly differently (case +
// surrounding whitespace), since that is the realistic model failure mode.
func TestGenerateRejectsDuplicate(t *testing.T) {
	ctx := context.Background()
	svc, ollama := newFixture(t)
	ollama.override = true
	ollama.out = distinctBatch(BatchSize)
	ollama.out[0].Text = "The deploy pipeline that lied"
	ollama.out[3].Text = " the deploy pipeline that lied "

	if _, err := svc.Generate(ctx); err == nil {
		t.Fatal("expected an error for a duplicate suggestion, got nil")
	}
}
