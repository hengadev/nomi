package resumevariants

import (
	"os"
	"reflect"
	"testing"
)

// readFixture loads a testdata file. Test fixtures are committed .tex snippets
// (not the real sibling repo), per issue 001's testing requirement: the parser
// is exercised against representative header shapes, not the user's live
// checkout.
func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

// TestParseHeaderFullProject is the happy path: a complete Metadata Header with
// every field (including the local: line resume-variants also declares) parses
// into the expected Project, with stack/signals split into trimmed tokens.
func TestParseHeaderFullProject(t *testing.T) {
	p, err := parseHeader(readFixture(t, "valid_full.tex"))
	if err != nil {
		t.Fatalf("parseHeader: %v", err)
	}
	want := Project{
		Name:    "leviosa",
		Stack:   []string{"Go", "SvelteKit", "SQLite", "PostgreSQL", "Stripe"},
		Signals: []string{"full-stack", "backend-heavy", "payments", "Go"},
		Summary: "Wellness booking platform with Stripe payments and encrypted PII at rest",
	}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("got %+v, want %+v", p, want)
	}
}

// TestParseHeaderIgnoresLocalField confirms the local: line (which Nomi's
// Project does not carry) is tolerated rather than required, and that an absent
// local: does not break a valid header.
func TestParseHeaderIgnoresLocalField(t *testing.T) {
	if _, err := parseHeader(readFixture(t, "valid_single_stack.tex")); err != nil {
		t.Fatalf("header without local: should parse, got %v", err)
	}
}

// TestParseHeaderTrimsWhitespace confirms keys and values are trimmed: a header
// with stray spaces around the key, around commas, and trailing whitespace on a
// value still yields clean tokens. (The resume-variants repo is hand-written,
// so defensive trimming is the realistic robustness bar.)
func TestParseHeaderTrimsWhitespace(t *testing.T) {
	p, err := parseHeader(readFixture(t, "valid_extra_whitespace.tex"))
	if err != nil {
		t.Fatalf("parseHeader: %v", err)
	}
	want := Project{
		Name:    "spaced",
		Stack:   []string{"Go", "SvelteKit", "SQLite"},
		Signals: []string{"a", "b", "c"},
		Summary: "trimmed summary",
	}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("got %+v, want %+v", p, want)
	}
}

// TestParseHeaderSplitsOnFirstColon confirms a colon inside a value (e.g. a URL
// in the summary) survives splitting on the first colon only — the parser must
// not truncate a summary that mentions https://...
func TestParseHeaderSplitsOnFirstColon(t *testing.T) {
	p, err := parseHeader(readFixture(t, "valid_summary_with_colon.tex"))
	if err != nil {
		t.Fatalf("parseHeader: %v", err)
	}
	wantSummary := "See https://example.com/path for the write-up — colons must survive"
	if p.Summary != wantSummary {
		t.Fatalf("summary = %q, want %q", p.Summary, wantSummary)
	}
}

// TestParseHeaderMissingRequiredField is the "never silently incomplete" bar:
// a header missing any of the four required fields yields a clear error naming
// the missing field, rather than a Project with a zero string.
func TestParseHeaderMissingRequiredField(t *testing.T) {
	if _, err := parseHeader(readFixture(t, "missing_signals.tex")); err == nil {
		t.Fatal("expected an error for a header missing the signals field, got nil")
	}
}

// TestParseHeaderEmptyField confirms an empty required field is treated the
// same as a missing one — a declared-but-blank stack is not a valid stack.
func TestParseHeaderEmptyField(t *testing.T) {
	if _, err := parseHeader(readFixture(t, "empty_stack.tex")); err == nil {
		t.Fatal("expected an error for an empty stack field, got nil")
	}
}

// TestParseHeaderNoHeaderBlock confirms a file with no %% header at all yields
// a clear error, not an empty Project.
func TestParseHeaderNoHeaderBlock(t *testing.T) {
	if _, err := parseHeader(readFixture(t, "no_header.tex")); err == nil {
		t.Fatal("expected an error for a file with no metadata header, got nil")
	}
}

// TestParseHeaderMalformedLine confirms a %% line that is not a key/value pair
// (no colon) yields a clear error rather than being silently skipped.
func TestParseHeaderMalformedLine(t *testing.T) {
	if _, err := parseHeader(readFixture(t, "malformed_line.tex")); err == nil {
		t.Fatal("expected an error for a malformed metadata line, got nil")
	}
}

// TestParseHeaderDropsEmptyCSVTokens confirms a trailing comma (or doubled
// commas) in a CSV field does not yield an empty token in the slice.
func TestParseHeaderDropsEmptyCSVTokens(t *testing.T) {
	got := splitCSV("Go, , SvelteKit,,")
	want := []string{"Go", "SvelteKit"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// TestParseHeaderReadsStatus is the optional-status read that issue 001's
// acceptance criterion calls for ("each carrying its name and its Projects'
// parsed metadata, including any status value, unmodified"). A file with a
// %% status value parses it verbatim onto Project.Status; the required fields
// still drive validation, so a header with status but every required field is
// valid.
func TestParseHeaderReadsStatus(t *testing.T) {
	p, err := parseHeader(readFixture(t, "valid_with_status.tex"))
	if err != nil {
		t.Fatalf("parseHeader: %v", err)
	}
	if p.Status != "PLANNED — not yet implemented" {
		t.Fatalf("status = %q, want it surfaced unmodified", p.Status)
	}
	if p.Name != "redis_clone_python" {
		t.Errorf("name = %q, want redis_clone_python", p.Name)
	}
}

// TestParseHeaderAbsentsStatusIsEligible confirms a header WITHOUT a status
// line yields an empty Status — the project is real and the Project stays
// eligible (Excluded is false). This is the common case: most project files
// carry no status.
func TestParseHeaderAbsentsStatusIsEligible(t *testing.T) {
	p, err := parseHeader(readFixture(t, "valid_full.tex"))
	if err != nil {
		t.Fatalf("parseHeader: %v", err)
	}
	if p.Status != "" {
		t.Fatalf("status = %q, want empty for a header with no status line", p.Status)
	}
	if p.Excluded() {
		t.Fatal("a Project with no status must not be Excluded")
	}
}

// TestProjectExcluded is the per-Project exclusion rule issue 009 builds on: a
// Project with a non-empty Status is a draft (not yet real); one with an empty
// or blank Status is not. Match (issue 004) and Job Application (issue 005)
// consume this through Variant.Excluded rather than each re-deriving it.
func TestProjectExcluded(t *testing.T) {
	if (Project{Name: "leviosa"}).Excluded() {
		t.Error("a real Project must not be Excluded")
	}
	if !(Project{Name: "redis_clone_python", Status: "PLANNED"}).Excluded() {
		t.Error("a Project with a non-empty Status must be Excluded")
	}
	// A status declared but blank is treated as absent — not excluded.
	if (Project{Name: "edge", Status: "   "}).Excluded() {
		t.Error("a blank Status must not be Excluded")
	}
}

// TestVariantExcluded is issue 009's headline rule at the Variant level: a
// Variant (role) is Excluded if ANY Project it includes carries a non-empty
// %% status value — i.e. if any of its constituent work is not yet real. A
// Variant whose every Project is real is not Excluded. ROLES membership is not
// part of this (a role in ROLES can still be excluded while a Project it
// depends on is mid-build).
func TestVariantExcluded(t *testing.T) {
	allReal := Variant{Name: "go_backend_engineer", Projects: []Project{
		{Name: "rest_api_platform"},
		{Name: "encx"},
	}}
	if allReal.Excluded() {
		t.Error("a Variant of all-real Projects must not be Excluded")
	}

	// One draft project anywhere in the Variant excludes the whole Variant,
	// even when other projects are real.
	oneDraft := Variant{Name: "go_backend_engineer", Projects: []Project{
		{Name: "rest_api_platform"},
		{Name: "redis_clone_python", Status: "PLANNED — not yet implemented"},
	}}
	if !oneDraft.Excluded() {
		t.Error("a Variant with any draft Project must be Excluded")
	}

	// A draft project is excluded regardless of position.
	leadingDraft := Variant{Name: "x", Projects: []Project{
		{Name: "draft", Status: "WIP"},
		{Name: "real"},
	}}
	if !leadingDraft.Excluded() {
		t.Error("a Variant whose first Project is a draft must be Excluded")
	}

	// A Variant with no Projects cannot be excluded by this rule (it is not
	// excluded by status; whether an empty role is buildable is the Makefile's
	// concern, not issue 009's).
	if (Variant{Name: "empty"}).Excluded() {
		t.Error("a Variant with no Projects must not be Excluded by the status rule")
	}
}

// TestVariantAggregates confirms the Variant's aggregated stack/signals/summary
// are derived from its Projects as the consumers (Match, Cover Letter) expect:
// stack and signals are de-duplicated unions preserving first-appearance order;
// summary joins each project as "name: summary".
func TestVariantAggregates(t *testing.T) {
	v := Variant{Name: "fullstack_engineer", Projects: []Project{
		{Name: "cluo", Stack: []string{"Go", "SvelteKit"}, Signals: []string{"full-stack", "AI"}, Summary: "Four-app ecosystem"},
		{Name: "leviosa", Stack: []string{"Go", "Stripe"}, Signals: []string{"payments", "full-stack"}, Summary: "Booking platform"},
	}}
	if got, want := v.Stack(), ([]string{"Go", "SvelteKit", "Stripe"}); !reflect.DeepEqual(got, want) {
		t.Errorf("Stack = %v, want %v (union, deduped, first-appearance order)", got, want)
	}
	if got, want := v.Signals(), ([]string{"full-stack", "AI", "payments"}); !reflect.DeepEqual(got, want) {
		t.Errorf("Signals = %v, want %v", got, want)
	}
	if got, want := v.Summary(), "cluo: Four-app ecosystem; leviosa: Booking platform"; got != want {
		t.Errorf("Summary = %q, want %q", got, want)
	}
	// A variant with no projects aggregates to empty, not nil/null-y content.
	empty := Variant{Name: "none"}
	if got := empty.Stack(); len(got) != 0 {
		t.Errorf("empty Stack = %v, want empty", got)
	}
	if empty.Summary() != "" {
		t.Errorf("empty Summary = %q, want empty", empty.Summary())
	}
}

// --- parseRoles (resume/Makefile ROLES) -----------------------------------

// TestParseRolesMultiLineContinuation is the real Makefile's shape: ROLES spans
// several physical lines joined by make's `\` continuation. The roles come back
// in declaration order, whitespace collapsed.
func TestParseRolesMultiLineContinuation(t *testing.T) {
	makefile := "LATEX = pdflatex\n" +
		"LANGS = en fr\n" +
		"ROLES            = fullstack_engineer platform_engineer \\\n" +
		"                    distributed_systems_engineer database_engineer \\\n" +
		"                    go_backend_engineer\n" +
		"VARIANTS = $(foreach l,$(LANGS),$(foreach r,$(ROLES),$(l)_$(r)))\n"
	got, err := parseRoles(makefile)
	if err != nil {
		t.Fatalf("parseRoles: %v", err)
	}
	want := []string{
		"fullstack_engineer", "platform_engineer",
		"distributed_systems_engineer", "database_engineer",
		"go_backend_engineer",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// TestParseRolesSingleLine confirms a single-line ROLES assignment parses too.
func TestParseRolesSingleLine(t *testing.T) {
	got, err := parseRoles("ROLES = a b c\n")
	if err != nil {
		t.Fatalf("parseRoles: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("got %v, want [a b c]", got)
	}
}

// TestParseRolesValueOnFollowingLine confirms ROLES whose value begins on the
// next physical line (ROLES = \ then roles) still parses — a layout some make
// files use.
func TestParseRolesValueOnFollowingLine(t *testing.T) {
	makefile := "ROLES = \\\n  one_engineer two_engineer\n"
	got, err := parseRoles(makefile)
	if err != nil {
		t.Fatalf("parseRoles: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"one_engineer", "two_engineer"}) {
		t.Fatalf("got %v, want [one_engineer two_engineer]", got)
	}
}

// TestParseRolesMissing is the not-found case: a Makefile with no ROLES
// assignment yields a clear error, since Nomi cannot know which Variants are
// real without it.
func TestParseRolesMissing(t *testing.T) {
	if _, err := parseRoles("LATEX = pdflatex\nclean:\n\trm -f *.pdf\n"); err == nil {
		t.Fatal("expected an error for a Makefile with no ROLES assignment, got nil")
	}
}

// TestParseRolesEmpty is the empty-assignment case: ROLES declared but with no
// roles is an error, not an empty list (an empty list would be a silently
// unusable checkout).
func TestParseRolesEmpty(t *testing.T) {
	if _, err := parseRoles("ROLES =\n"); err == nil {
		t.Fatal("expected an error for an empty ROLES assignment, got nil")
	}
}

// TestParseRolesDoesNotMatchSimilarNames confirms the matcher keys on the exact
// ROLES identifier: a ROLES_EXTRA or a commented #ROLES line is not mistaken
// for the real assignment.
func TestParseRolesDoesNotMatchSimilarNames(t *testing.T) {
	makefile := "# ROLES = not_this\nROLES_EXTRA = decoy\nROLES = real_one\n"
	got, err := parseRoles(makefile)
	if err != nil {
		t.Fatalf("parseRoles: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"real_one"}) {
		t.Fatalf("got %v, want [real_one] (must match only the real ROLES assignment)", got)
	}
}

// --- parseRoleInputs (role file \input lines) -----------------------------

// TestParseRoleInputsExtractsProjects is the real role file's shape: it \inputs
// several projects plus non-project fragments (preamble, sections). Only the
// projects/ \inputs come back, in file order, as resume/-relative paths.
func TestParseRoleInputsExtractsProjects(t *testing.T) {
	roleFile := "% Role: Go Backend Engineer\n" +
		"\\input{preamble}\n" +
		"\n" +
		"\\begin{document}\n" +
		"\\input{sections/en/header}\n" +
		"\\resumeSubHeadingListStart\n" +
		"    \\input{projects/systems/en/rest_api_platform}\n" +
		"    \\input{projects/production/en/encx}\n" +
		"    \\input{projects/systems/en/redis_clone}\n" +
		"\\resumeSubHeadingListEnd\n" +
		"\\input{sections/education}\n" +
		"\\input{sections/en/skills_go_backend_engineer}\n" +
		"\\end{document}\n"
	got := parseRoleInputs(roleFile)
	want := []string{
		"projects/systems/en/rest_api_platform",
		"projects/production/en/encx",
		"projects/systems/en/redis_clone",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// TestParseRoleInputsNone confirms a role file that \inputs no projects yields
// an empty (nil) slice rather than erroring — a role with no projects is a
// buildable-but-empty variant; whether that is real is upstream's concern.
func TestParseRoleInputsNone(t *testing.T) {
	roleFile := "\\input{preamble}\n\\input{sections/en/header}\n"
	if got := parseRoleInputs(roleFile); len(got) != 0 {
		t.Fatalf("got %v, want no project inputs", got)
	}
}
