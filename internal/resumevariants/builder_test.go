package resumevariants

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMakeBuilderBuildsAndResolvesPDF drives the real MakeBuilder's PDF
// resolution against a temp checkout: the fake `make` (an overridable run that
// just succeeds) leaves a single PDF behind under resume/, and Build returns
// that PDF's absolute path. It also confirms make is run from resume/ with the
// <lang>_<variant> target the Makefile's BUILD_VARIANT macro defines (there is
// no bare <variant> target).
func TestMakeBuilderBuildsAndResolvesPDF(t *testing.T) {
	checkout := t.TempDir()
	// Stand up the PDF `make` would have produced, under resume/ where make
	// outputs (resume/output/<lang>/).
	pdf := filepath.Join(checkout, "resume", "output", "en", "gary_henry_backend_engineer_resume.pdf")
	if err := os.MkdirAll(filepath.Dir(pdf), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdf, []byte("%PDF-1.4 fake"), 0o644); err != nil {
		t.Fatal(err)
	}

	var ranArgs []string
	var ranDir string
	ran := false
	b := NewMakeBuilder(checkout, "en")
	b.run = func(_ context.Context, args []string, dir string) error {
		ran = true
		ranArgs = args
		ranDir = dir
		return nil
	}

	got, err := b.Build(context.Background(), "backend_engineer")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !ran {
		t.Fatal("expected the make runner to be invoked")
	}
	// The target carries the language prefix: make en_backend_engineer.
	if len(ranArgs) != 1 || ranArgs[0] != "en_backend_engineer" {
		t.Errorf("make was invoked with %v, want [en_backend_engineer]", ranArgs)
	}
	wantDir := filepath.Join(checkout, "resume")
	if ranDir != wantDir {
		t.Errorf("make ran in %q, want %q (resume/Makefile lives there)", ranDir, wantDir)
	}
	// The returned path is the absolute path to the one PDF under resume/.
	absWant, _ := filepath.Abs(pdf)
	if got.PDFPath != absWant {
		t.Errorf("PDFPath = %q, want %q", got.PDFPath, absWant)
	}
}

// TestMakeBuilderDefaultsLanguage confirms a Builder constructed without a
// language builds the DefaultLang ("en") target, so the composition root can
// pass an empty lang without breaking the make target shape.
func TestMakeBuilderDefaultsLanguage(t *testing.T) {
	checkout := t.TempDir()
	pdf := filepath.Join(checkout, "resume", "build", "x.pdf")
	_ = os.MkdirAll(filepath.Dir(pdf), 0o755)
	_ = os.WriteFile(pdf, []byte("%PDF"), 0o644)

	var target string
	b := NewMakeBuilder(checkout, "") // empty → DefaultLang
	b.run = func(_ context.Context, args []string, _ string) error {
		target = args[0]
		return nil
	}
	if _, err := b.Build(context.Background(), "go_backend_engineer"); err != nil {
		t.Fatalf("Build: %v", err)
	}
	if target != "en_go_backend_engineer" {
		t.Errorf("target = %q, want en_go_backend_engineer (DefaultLang prefix)", target)
	}
}

// TestMakeBuilderBuildFailureSurfacesError confirms a failed `make` surfaces a
// clear error and resolves no path.
func TestMakeBuilderBuildFailureSurfacesError(t *testing.T) {
	b := NewMakeBuilder(t.TempDir(), "en")
	b.run = func(_ context.Context, _ []string, _ string) error {
		return errors.New("make: *** No rule to make target 'nope'. Stop.")
	}

	_, err := b.Build(context.Background(), "backend_engineer")
	if err == nil {
		t.Fatal("expected the make failure to surface, got nil")
	}
	if !containsString(err.Error(), "No rule") {
		t.Errorf("error = %q, want it to carry the make output", err.Error())
	}
}

// TestMakeBuilderNoPDFAfterBuild confirms a make that reports success but
// leaves no PDF is treated as a build failure (nothing returned), so no empty
// path is ever persisted.
func TestMakeBuilderNoPDFAfterBuild(t *testing.T) {
	b := NewMakeBuilder(t.TempDir(), "en") // empty checkout: make "succeeds", no PDF
	b.run = func(_ context.Context, _ []string, _ string) error { return nil }

	_, err := b.Build(context.Background(), "backend_engineer")
	if err == nil {
		t.Fatal("expected an error when no PDF is produced, got nil")
	}
}

// TestMakeBuilderPicksNewestPDF confirms the resolver returns the most recently
// modified PDF under resume/ — the artifact `make <lang>_<variant>` just
// rewrote — when the checkout holds more than one PDF.
func TestMakeBuilderPicksNewestPDF(t *testing.T) {
	checkout := t.TempDir()
	old := filepath.Join(checkout, "resume", "stale.pdf")
	fresh := filepath.Join(checkout, "resume", "output", "en", "gary_henry_backend_engineer_resume.pdf")
	for _, p := range []string{old, fresh} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("%PDF"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Set `old`'s mtime strictly in the past so `fresh` (just written) leads.
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}

	b := NewMakeBuilder(checkout, "en")
	b.run = func(_ context.Context, _ []string, _ string) error { return nil }

	got, err := b.Build(context.Background(), "backend_engineer")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	absWant, _ := filepath.Abs(fresh)
	if got.PDFPath != absWant {
		t.Errorf("PDFPath = %q, want the newest PDF %q", got.PDFPath, absWant)
	}
}

// TestMakeBuilderValidatesInput confirms an empty variant or an unconfigured
// checkout yields a clear error before anything is run.
func TestMakeBuilderValidatesInput(t *testing.T) {
	called := false
	b := &MakeBuilder{lang: "en", run: func(context.Context, []string, string) error { called = true; return nil }}

	if _, err := b.Build(context.Background(), "  "); err == nil {
		t.Fatal("expected an error for a whitespace-only variant name")
	}
	b.root = t.TempDir()
	if _, err := b.Build(context.Background(), ""); err == nil {
		t.Fatal("expected an error for an empty variant name")
	}
	// Unconfigured root.
	b.root = ""
	if _, err := b.Build(context.Background(), "backend_engineer"); err == nil {
		t.Fatal("expected an error for an unconfigured checkout root")
	}
	if called {
		t.Fatal("validation must short-circuit before running make")
	}
}

// TestNewMakeBuilderLeavesRunNil confirms the composition-root constructor does
// not pre-set the run field, so the real os/exec path is used by default (a nil
// run falls back to realMakeRun inside Build).
func TestNewMakeBuilderLeavesRunNil(t *testing.T) {
	b := NewMakeBuilder(t.TempDir(), "en")
	if b.run != nil {
		t.Fatal("NewMakeBuilder must leave run nil so the real exec path is used")
	}
}

func containsString(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
