package resumevariants

import (
	"context"
	"os"
	"testing"
)

// TestListVariantsSmoke is the real-checkout smoke test, matching the
// network-gated Ollama smoke tests in internal/generation and internal/
// inspiration. It is skipped unless NOMI_RESUME_VARIANTS_PATH points at an
// actual resume-variants checkout, so the default test run does not depend on
// the sibling repo existing — but the endpoint stays independently verifiable
// against a real checkout (issue 001 acceptance criterion) rather than only
// with fixtures.
//
// Run it against the real checkout with, e.g.:
//
//	NOMI_RESUME_VARIANTS_PATH=/path/to/resume-variants go test ./internal/resumevariants/ -run Smoke -count=1
func TestListVariantsSmoke(t *testing.T) {
	root := os.Getenv("NOMI_RESUME_VARIANTS_PATH")
	if root == "" {
		t.Skip("NOMI_RESUME_VARIANTS_PATH not set; skipping real-checkout resume-variants smoke test")
	}
	variants, err := NewService(root).ListVariants(context.Background())
	if err != nil {
		t.Fatalf("smoke ListVariants: %v", err)
	}
	if len(variants) == 0 {
		t.Fatalf("smoke: expected at least one variant (from ROLES) under %s, got 0", root)
	}
	for i, v := range variants {
		if v.Name == "" {
			t.Errorf("smoke: variant %d has an empty name: %+v", i, v)
		}
		// Each real variant resolves at least one project with parseable metadata.
		if len(v.Projects) == 0 {
			t.Errorf("smoke: variant %q resolves no projects", v.Name)
		}
		for j, p := range v.Projects {
			if p.Name == "" || p.Summary == "" || len(p.Stack) == 0 || len(p.Signals) == 0 {
				t.Errorf("smoke: variant %q project %d parsed incompletely: %+v", v.Name, j, p)
			}
		}
		// A draft variant is allowed (exclusion is the caller's filter), but
		// log it so a smoke run surfaces how many roles are currently drafts.
		if v.Excluded() {
			t.Logf("smoke: variant %q is currently excluded (a draft project)", v.Name)
		}
	}
	t.Logf("smoke: parsed %d variants from %s", len(variants), root)
}
