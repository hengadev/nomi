package resumevariants

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// writeFile is a tiny helper to drop a file inside a test checkout tree.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// projectHeader renders a project Metadata Header snippet for a fixture. status
// is included in the contiguous %% block only when non-empty — the %% status:
// line must sit directly under summary (no blank line) or parseHeader, which
// stops at the first non-%% line, would never see it.
func projectHeader(name, stack, signals, summary, status string) string {
	s := "%% project: " + name + "\n" +
		"%% stack: " + stack + "\n" +
		"%% signals: " + signals + "\n" +
		"%% summary: " + summary + "\n"
	if status != "" {
		s += "%% status: " + status + "\n"
	}
	return s + "\n"
}

// roleFile renders a minimal role resume .tex that \inputs the given project
// paths (each a resume/-relative path like "projects/production/en/leviosa"),
// interleaved with the non-project \inputs a real role file also carries
// (preamble, sections) which must be ignored when resolving projects.
func roleFile(projectInputs ...string) string {
	var b strings.Builder
	b.WriteString("\\input{preamble}\n\n\\begin{document}\n\n")
	b.WriteString("\\input{sections/en/header}\n")
	b.WriteString("\\resumeSubHeadingListStart\n")
	for _, in := range projectInputs {
		b.WriteString("    \\input{" + in + "}\n")
	}
	b.WriteString("\\resumeSubHeadingListEnd\n\n")
	b.WriteString("\\input{sections/education}\n")
	b.WriteString("\\input{sections/en/skills_role}\n")
	b.WriteString("\\end{document}\n")
	return b.String()
}

// makefile renders a resume/Makefile whose ROLES assignment lists the given
// roles, spanning multiple `\`-continued lines the way the real one does.
func makefile(roles ...string) string {
	var b strings.Builder
	b.WriteString("LATEX = pdflatex\n")
	b.WriteString("LANGS = en fr\n")
	b.WriteString("ROLES            =")
	for i, r := range roles {
		b.WriteString(" " + r)
		// Continue every line except the last.
		if i < len(roles)-1 {
			b.WriteString(" \\")
		}
		b.WriteString("\n")
		// Indent continuation lines like the real Makefile.
		if i < len(roles)-1 {
			b.WriteString("                    ")
		}
	}
	b.WriteString("VARIANTS = $(foreach l,$(LANGS),$(foreach r,$(ROLES),$(l)_$(r)))\n")
	return b.String()
}

// buildCheckout lays out a minimal resume-variants checkout under a temp dir:
// a resume/Makefile with two ROLES, each role's en/ file \input-ing real
// projects, plus the project .tex files themselves. Returns the checkout root.
func buildCheckout(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "resume", "Makefile"), makefile("backend_engineer", "systems_engineer"))

	// backend_engineer \inputs a production project and a systems project.
	writeFile(t, filepath.Join(root, "resume", "en", "gary_henry_backend_engineer_resume.tex"),
		roleFile("projects/production/en/leviosa", "projects/systems/en/minishell"))
	// systems_engineer \inputs a systems project.
	writeFile(t, filepath.Join(root, "resume", "en", "gary_henry_systems_engineer_resume.tex"),
		roleFile("projects/systems/en/minishell"))

	writeFile(t, filepath.Join(root, "resume", "projects", "production", "en", "leviosa.tex"),
		projectHeader("leviosa", "Go, SvelteKit, PostgreSQL", "full-stack, backend-heavy, payments",
			"Wellness booking platform with Stripe payments", ""))
	writeFile(t, filepath.Join(root, "resume", "projects", "systems", "en", "minishell.tex"),
		projectHeader("minishell", "C", "systems programming, parsing",
			"A bash-compatible shell built from scratch", ""))
	return root
}

// TestListVariantsHappyPath is issue 001's headline read: ListVariants returns
// one Variant per ROLES entry, each carrying its constituent Projects' parsed
// metadata, resolved from the role file's \input lines.
func TestListVariantsHappyPath(t *testing.T) {
	ctx := context.Background()
	svc := NewService(buildCheckout(t))

	got, err := svc.ListVariants(ctx)
	if err != nil {
		t.Fatalf("ListVariants: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 variants (one per ROLES entry), got %d", len(got))
	}
	byName := map[string]Variant{}
	for _, v := range got {
		byName[v.Name] = v
	}
	be, ok := byName["backend_engineer"]
	if !ok {
		t.Fatalf("expected a backend_engineer variant, got names %v", variantNames(got))
	}
	// backend_engineer \inputs leviosa then minishell, in that order.
	if len(be.Projects) != 2 {
		t.Fatalf("backend_engineer projects = %d, want 2", len(be.Projects))
	}
	if be.Projects[0].Name != "leviosa" || be.Projects[1].Name != "minishell" {
		names := []string{be.Projects[0].Name, be.Projects[1].Name}
		t.Fatalf("backend_engineer project order = %v, want [leviosa minishell]", names)
	}
	if !reflect.DeepEqual(be.Projects[0].Stack, []string{"Go", "SvelteKit", "PostgreSQL"}) {
		t.Errorf("leviosa stack = %v", be.Projects[0].Stack)
	}
	// Aggregated coverage the consumers rely on.
	if !reflect.DeepEqual(be.Stack(), []string{"Go", "SvelteKit", "PostgreSQL", "C"}) {
		t.Errorf("backend_engineer aggregated stack = %v", be.Stack())
	}
	// systems_engineer \inputs just minishell.
	se := byName["systems_engineer"]
	if len(se.Projects) != 1 || se.Projects[0].Name != "minishell" {
		t.Fatalf("systems_engineer projects = %+v, want [minishell]", se.Projects)
	}
}

// TestListVariantsReadsRolesNotRoleFiles is issue 001's "canonical list comes
// from ROLES" rule: a role file present on disk but absent from ROLES is NOT
// returned, and a role in ROLES whose file is absent is an error — Nomi never
// infers the variant set from which .tex files happen to exist.
func TestListVariantsReadsRolesNotRoleFiles(t *testing.T) {
	ctx := context.Background()
	root := buildCheckout(t)
	// Add a role file that is deliberately NOT in ROLES (mid-build, say).
	writeFile(t, filepath.Join(root, "resume", "en", "gary_henry_python_backend_engineer_resume.tex"),
		roleFile("projects/production/en/leviosa"))

	got, err := NewService(root).ListVariants(ctx)
	if err != nil {
		t.Fatalf("ListVariants: %v", err)
	}
	names := variantNames(got)
	if contains(names, "python_backend_engineer") {
		t.Fatalf("a role file absent from ROLES must not be returned; got %v", names)
	}
	// The two ROLES entries are still both present.
	for _, want := range []string{"backend_engineer", "systems_engineer"} {
		if !contains(names, want) {
			t.Fatalf("expected %q among variants, got %v", want, names)
		}
	}
}

// TestListVariantsRoleInRolesButFileMissing is the inverse: a ROLES entry whose
// role file is missing aborts with a clear error naming the role and the file —
// never a silently partial list.
func TestListVariantsRoleInRolesButFileMissing(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "resume", "Makefile"), makefile("backend_engineer"))
	// No role file written for backend_engineer.

	_, err := NewService(root).ListVariants(ctx)
	if err == nil {
		t.Fatal("expected an error for a ROLES entry with no role file, got nil")
	}
	if !strings.Contains(err.Error(), "backend_engineer") {
		t.Fatalf("error should name the role, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "missing") {
		t.Fatalf("error should say the file is missing, got %q", err.Error())
	}
}

// TestListVariantsInputPointsAtMissingProject confirms a role file \input-ing a
// project that does not exist aborts with a clear error naming the role, the
// \input path, and the missing file.
func TestListVariantsInputPointsAtMissingProject(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "resume", "Makefile"), makefile("backend_engineer"))
	writeFile(t, filepath.Join(root, "resume", "en", "gary_henry_backend_engineer_resume.tex"),
		roleFile("projects/production/en/leviosa", "projects/systems/en/ghost"))
	writeFile(t, filepath.Join(root, "resume", "projects", "production", "en", "leviosa.tex"),
		projectHeader("leviosa", "Go", "backend", "real", ""))

	_, err := NewService(root).ListVariants(ctx)
	if err == nil {
		t.Fatal("expected an error for a \\input to a missing project, got nil")
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("error should name the missing project, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "missing") {
		t.Fatalf("error should say the file is missing, got %q", err.Error())
	}
}

// TestListVariantsMalformedProjectAborts is the "never silently incomplete" bar
// for the project read: a malformed project file aborts the whole read with an
// error naming the file (checkout-relative path), rather than being dropped.
func TestListVariantsMalformedProjectAborts(t *testing.T) {
	ctx := context.Background()
	root := buildCheckout(t)
	// Corrupt one project's header.
	writeFile(t, filepath.Join(root, "resume", "projects", "systems", "en", "minishell.tex"),
		"\\resumeProjectHeading{no header}{2026}\n")

	_, err := NewService(root).ListVariants(ctx)
	if err == nil {
		t.Fatal("expected an error for a malformed project file, got nil")
	}
	if !strings.Contains(err.Error(), "minishell.tex") {
		t.Fatalf("error should name the broken file, got %q", err.Error())
	}
}

// TestListVariantsExcludesVariantWithDraftProject is issue 009's headline read:
// a Variant is Excluded (and so kept out of Match / never built) when ANY
// project it \inputs carries a non-empty %% status — even if its other projects
// are real. The draft Variant is still returned (Excluded is the caller's
// filter), but its Excluded() is true and the draft project's status is exposed
// unmodified.
func TestListVariantsExcludesVariantWithDraftProject(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "resume", "Makefile"), makefile("backend_engineer", "platform_engineer"))
	// backend_engineer \inputs one real project and one draft (PLANNED).
	writeFile(t, filepath.Join(root, "resume", "en", "gary_henry_backend_engineer_resume.tex"),
		roleFile("projects/production/en/leviosa", "projects/systems/en/redis_clone_python"))
	writeFile(t, filepath.Join(root, "resume", "en", "gary_henry_platform_engineer_resume.tex"),
		roleFile("projects/production/en/leviosa"))
	writeFile(t, filepath.Join(root, "resume", "projects", "production", "en", "leviosa.tex"),
		projectHeader("leviosa", "Go", "backend", "real", ""))
	writeFile(t, filepath.Join(root, "resume", "projects", "systems", "en", "redis_clone_python.tex"),
		projectHeader("redis_clone_python", "Python, Redis", "systems, low-level", "A Redis-compatible server",
			"PLANNED — not yet implemented"))

	got, err := NewService(root).ListVariants(ctx)
	if err != nil {
		t.Fatalf("ListVariants: %v", err)
	}
	byName := map[string]Variant{}
	for _, v := range got {
		byName[v.Name] = v
	}
	if !byName["backend_engineer"].Excluded() {
		t.Error("backend_engineer (one PLANNED project) must be Excluded")
	}
	if byName["platform_engineer"].Excluded() {
		t.Error("platform_engineer (all real projects) must not be Excluded")
	}
	// The draft project's status is exposed unmodified.
	var draft Project
	for _, p := range byName["backend_engineer"].Projects {
		if p.Name == "redis_clone_python" {
			draft = p
		}
	}
	if draft.Status != "PLANNED — not yet implemented" {
		t.Errorf("draft project status = %q, want it surfaced unmodified", draft.Status)
	}
}

// TestListVariantsPathNotFound is the path-not-found error case: a non-existent
// checkout root yields a clear error naming the directory and the env var, never
// a nil/empty result.
func TestListVariantsPathNotFound(t *testing.T) {
	ctx := context.Background()
	svc := NewService(filepath.Join(t.TempDir(), "does-not-exist"))

	got, err := svc.ListVariants(ctx)
	if err == nil {
		t.Fatalf("expected an error for a missing checkout, got variants %v", got)
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("error should mention 'not found', got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "NOMI_RESUME_VARIANTS_PATH") {
		t.Fatalf("error should hint NOMI_RESUME_VARIANTS_PATH, got %q", err.Error())
	}
}

// TestListVariantsMissingMakefile confirms a checkout with a resume/ dir but no
// Makefile surfaces a clear error (Nomi cannot know which Variants are real
// without ROLES) rather than an empty list.
func TestListVariantsMissingMakefile(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	// resume/ exists but has no Makefile.
	if err := os.MkdirAll(filepath.Join(root, "resume", "en"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := NewService(root).ListVariants(ctx)
	if err == nil {
		t.Fatal("expected an error for a missing resume/Makefile, got nil")
	}
	if !strings.Contains(err.Error(), "Makefile") {
		t.Fatalf("error should mention Makefile, got %q", err.Error())
	}
}

// TestListVariantsRespectsCancelledContext confirms a cancelled context aborts
// the read rather than running to completion.
func TestListVariantsRespectsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled before the call

	svc := NewService(buildCheckout(t))
	if _, err := svc.ListVariants(ctx); err == nil {
		t.Fatal("expected an error on a cancelled context, got nil")
	}
}

// TestListVariantsReadsConfiguredLanguage confirms NewServiceLang selects the
// language subfolder whose role files are read: a checkout whose only complete
// role tree is under fr/ is readable via NewServiceLang(root, "fr") while the
// default (en) service returns its en/ tree (here empty of roles it can fully
// resolve, but it must not bleed fr/ in).
func TestListVariantsReadsConfiguredLanguage(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "resume", "Makefile"), makefile("backend_engineer"))
	// Only the fr/ role file + fr/ project exist.
	writeFile(t, filepath.Join(root, "resume", "fr", "gary_henry_backend_engineer_resume.tex"),
		roleFile("projects/production/fr/leviosa"))
	writeFile(t, filepath.Join(root, "resume", "projects", "production", "fr", "leviosa.tex"),
		projectHeader("leviosa", "Go", "backend", "real (fr)", ""))

	// Default (en) service: backend_engineer is in ROLES but its en/ role file is
	// missing → error (it does not silently fall back to fr/).
	if _, err := NewService(root).ListVariants(ctx); err == nil {
		t.Fatal("default en service should error when only the fr/ role file exists, got nil")
	}
	// fr service reads the fr/ tree and resolves the fr/ project.
	got, err := NewServiceLang(root, "fr").ListVariants(ctx)
	if err != nil {
		t.Fatalf("fr service: %v", err)
	}
	if len(got) != 1 || got[0].Name != "backend_engineer" {
		t.Fatalf("fr service: got %+v", got)
	}
	if len(got[0].Projects) != 1 || got[0].Projects[0].Name != "leviosa" {
		t.Fatalf("fr service project = %+v, want [leviosa]", got[0].Projects)
	}
}

// variantNames returns the sorted variant names from a list, for readable
// set-based assertions.
func variantNames(vs []Variant) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.Name
	}
	sort.Strings(out)
	return out
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}
