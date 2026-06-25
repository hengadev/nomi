package resumevariants

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
)

// Builder compiles one resume-variants Variant's resume PDF. The sole
// implementation (MakeBuilder) shells out to the sibling repo's
// `make <lang>_<variant>` target; Job Application creation (issue 005) injects a
// Builder so the orchestration is unit-testable with a fake.
//
// The Builder is a generic compile: it does NOT repeat issue 009's "never build
// a draft Variant" rule. Job Application creation re-checks exclusion itself
// (via Reader.ListVariants + Variant.Excluded) before calling Build, so a draft
// Variant is never handed here even if a caller names it directly — but that is
// the service's domain guard, not the Builder's. Keeping the rule out of the
// Builder lets a future caller compile a real Variant without re-implementing
// the check, exactly as Match reuses Reader for its own filtering.
type Builder interface {
	// Build compiles the named Variant's resume PDF and returns its filesystem
	// path. An unknown Variant name or a failed build yields a clear error and
	// produces nothing.
	Build(ctx context.Context, variant string) (BuildResult, error)
}

// BuildResult is what Build returns: the absolute filesystem path to the
// compiled resume PDF. The path is what Job Application creation persists and
// the detail view links to, so it is absolute (no ambient working-directory
// dependency when the user later opens it).
type BuildResult struct {
	PDFPath string
}

// MakeBuilder compiles a Variant's resume by shelling out to the sibling
// resume-variants repo's make target, then resolves the freshly built PDF as the
// most recently modified .pdf under resume/.
//
// The target is `<lang>_<variant>` (e.g. en_go_backend_engineer), run from
// resume/: that is the make target resume/Makefile's BUILD_VARIANT macro
// defines — `make en_go_backend_engineer` compiles
// resume/en/gary_henry_go_backend_engineer_resume.tex into
// resume/output/en/. There is no bare `<variant>` target, so the language
// prefix is required for a real build to succeed.
//
// Why newest-PDF rather than a hardcoded path: the sibling repo's Makefile owns
// where `make <lang>_<variant>` lands its output (resume/output/<lang>/), and
// that convention is not part of the coupling this project agreed on (only the
// Metadata Header is, per the package doc). `make <lang>_<variant>` builds
// exactly one resume and rewrites it, so its mtime leads every other .pdf under
// resume/ — resolving by newest mtime finds the artifact make just produced
// without Nomi having to hardcode a path that could drift. If make reports
// success but no PDF is present, the build is treated as failed (a clear error,
// nothing returned).
type MakeBuilder struct {
	root string // checkout root (the dir containing resume/)
	lang string // language whose make target is built (e.g. "en"); defaults to DefaultLang

	// run executes the make command in the given directory. It is overridable
	// by tests in this package (white-box) to simulate a successful or failed
	// build without a real resume-variants checkout or a real `make` on PATH.
	// A nil run falls back to realMakeRun (the os/exec shell-out).
	run func(ctx context.Context, args []string, dir string) error
}

// NewMakeBuilder builds a Builder that compiles a Variant's <lang>_<variant>
// make target in the given resume-variants checkout root (the directory
// containing resume/). The same root backs the Reader (Metadata Headers).
func NewMakeBuilder(root, lang string) *MakeBuilder {
	if lang == "" {
		lang = DefaultLang
	}
	return &MakeBuilder{root: root, lang: lang}
}

var _ Builder = (*MakeBuilder)(nil)

// Build compiles the named Variant's resume PDF via `make <lang>_<variant>` run
// from resume/ and returns its absolute path. An empty variant name or an
// unconfigured checkout yields a clear error before anything is run.
func (b *MakeBuilder) Build(ctx context.Context, variant string) (BuildResult, error) {
	if strings.TrimSpace(variant) == "" {
		return BuildResult{}, errors.New("resume-variants: build requires a variant name")
	}
	if strings.TrimSpace(b.root) == "" {
		return BuildResult{}, errors.New("resume-variants: build has no checkout root configured")
	}

	// make runs from resume/, where resume/Makefile and the role .tex files live
	// (the Makefile's paths are resume/-relative). The target carries the
	// language prefix the BUILD_VARIANT macro defines.
	dir := filepath.Join(b.root, "resume")
	lang := b.lang
	if lang == "" {
		lang = DefaultLang
	}
	target := lang + "_" + variant

	run := b.run
	if run == nil {
		run = realMakeRun
	}
	if err := run(ctx, []string{target}, dir); err != nil {
		return BuildResult{}, fmt.Errorf("resume-variants: build %q: %w", target, err)
	}

	// make outputs under resume/output/<lang>/; walking resume/ finds it. The
	// just-built PDF leads by mtime, so newestPDF resolves it.
	pdf, err := newestPDF(dir)
	if err != nil {
		// make reported success but left no PDF: treat the build as failed
		// rather than persisting an empty path.
		return BuildResult{}, fmt.Errorf("resume-variants: build %q: %w", target, err)
	}
	return BuildResult{PDFPath: pdf}, nil
}

// realMakeRun runs `make <args...>` in dir via os/exec, capturing combined
// output for the error message on failure. It is the default MakeBuilder.run.
func realMakeRun(ctx context.Context, args []string, dir string) error {
	cmd := exec.CommandContext(ctx, "make", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("make %s failed: %w\n%s", strings.Join(args, " "), err, out)
	}
	return nil
}

// newestPDF returns the absolute path of the most recently modified .pdf file
// anywhere under root (including subdirectories). `make <lang>_<variant>`
// rewrites the one resume it builds, so its mtime leads. An error is returned
// when root holds no .pdf at all.
func newestPDF(root string) (string, error) {
	var (
		best    string
		bestMtu int64
	)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(path), ".pdf") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mt := info.ModTime().UnixNano()
		if mt > bestMtu {
			bestMtu = mt
			best = path
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("locate built pdf: %w", err)
	}
	if best == "" {
		return "", errors.New("no pdf found after build (make reported success but produced none)")
	}
	abs, err := filepath.Abs(best)
	if err != nil {
		return best, nil // fall back to the walked path if Abs somehow fails
	}
	return abs, nil
}
