// Package resumevariants reads the sibling resume-variants repository directly
// off the filesystem and produces, per Variant, the fit profile Nomi compares a
// Job Offer against at Match time (issue 004) and grounds a Cover Letter in at
// Job Application time (issue 005).
//
// This is the single cross-project coupling point agreed in CONTEXT.md's Job
// Application section. resume-variants owns its own glossary there, and Nomi
// reads its terms verbatim rather than redefining them:
//
//   - A Variant is a role-type resume file (e.g.
//     resume/en/gary_henry_go_backend_engineer_resume.tex), named after the kind
//     of role it targets. A Variant is NOT a single project — it \inputs a
//     handful of Projects, mixing production and systems work to suit the role.
//   - A Project is one self-contained LaTeX snippet under
//     resume/projects/{production,systems}/<lang>/, carrying a Metadata Header
//     (%% project: / %% stack: / %% signals: / %% summary: comment block, plus
//     an optional %% status: some files carry to mark work not yet real).
//
// So building a Variant's profile means: read the canonical list of real,
// buildable Variants from resume/Makefile's ROLES variable (not by scanning
// role .tex files — a role can exist as a file while deliberately left out of
// ROLES because its Projects aren't real yet); for each role, find the Projects
// its role file \inputs; then look up and aggregate those Projects' metadata.
//
// The module is read-only and persists nothing — there is no repository and no
// database table. The checkout path is configuration (NOMI_RESUME_VARIANTS_PATH,
// with a local sibling-checkout default), mirroring the NOMI_OLLAMA_HOST
// pattern. One language is read (NOMI_RESUME_VARIANTS_LANG, "en" by default): a
// role file's \input paths carry their own language, so reading one role-file
// subfolder yields exactly one complete record per Variant with no duplicates
// and no half-translated headers.
package resumevariants

import (
	"context"
	"encoding/json"
	"strings"
)

// Project is one parsed resume-variants Project Metadata Header: the atomic unit
// a Variant is composed of. Stack and Signals are the comma-separated values
// from the header, already split into trimmed tokens so consumers compare sets
// directly rather than re-parsing each time. Name and Summary stay as single
// strings — they are not comma-separated.
//
// Status carries the optional `%% status:` field a project file may declare to
// mark itself not yet real (observed in practice as `%% status: PLANNED — not
// yet implemented`, e.g. briefly present on redis_clone_python / db_engine_python
// before that work was finished and the field removed). It is read and exposed
// unmodified (issue 001); an absent or empty value means the Project is real,
// and a non-empty value makes the Project a draft. Nomi never redefines the
// field's meaning — it just surfaces the sibling repo's own signal.
type Project struct {
	Name    string   `json:"name"`
	Stack   []string `json:"stack"`
	Signals []string `json:"signals"`
	Summary string   `json:"summary"`
	Status  string   `json:"status,omitempty"`
}

// Excluded reports whether this Project is not yet real: a non-empty %% status
// value means the work it describes does not exist yet (a draft). This is the
// per-Project signal issue 009 aggregates up to a Variant: a Variant is Excluded
// if ANY of its Projects is a draft.
func (p Project) Excluded() bool { return strings.TrimSpace(p.Status) != "" }

// Variant is one role-type resume: a buildable entry from resume/Makefile's
// ROLES variable, composed of the Projects its role file \inputs (in \input
// order). Nomi compares a Job Offer against Variants at Match time and grounds a
// Cover Letter in one at Job Application time. Name is the role name (the ROLES
// entry, e.g. "go_backend_engineer") — it is also the make target stem and the
// variant a Job Application records and builds.
//
// Exclusion (issue 009): a Variant is Excluded when any Project it includes
// carries a non-empty %% status value — i.e. when any of its constituent work is
// not yet real. ROLES membership is NOT consulted for exclusion: ROLES is
// hand-maintained and can drift from whether every one of a Variant's Projects
// is actually finished, so a role can land in ROLES while a Project it depends
// on is still mid-build. The per-Project %% status header lives next to the
// content it describes and is the harder-to-drift signal, so it is the one Nomi
// honors. An excluded Variant never appears in a Job Offer Match's ranked
// candidates and is never compiled for a Job Application, even if named directly
// — sending an application built on work that doesn't exist yet is the one
// outcome this capability cannot silently allow.
type Variant struct {
	// Name is the role name (the ROLES entry), e.g. "go_backend_engineer". It is
	// the make target stem (make <lang>_<name>) and the variant a Job
	// Application records.
	Name string `json:"name"`
	// Projects are the constituent Projects this Variant's role file \inputs, in
	// \input order. Empty only if the role file \inputs no projects — itself a
	// signal the role is not real, though exclusion is driven by draft status,
	// not by count.
	Projects []Project `json:"projects"`
}

// Excluded reports whether this Variant must be kept out of a Job Offer Match's
// ranked candidates and out of any resume build, per issue 009: a Variant is
// excluded if ANY Project it includes has a non-empty %% status value (a draft
// project), since part of the resume it would produce does not exist yet.
// ROLES membership is not part of this check (see the Variant doc). The
// aggregate is a short-circuiting OR over the Variant's Projects.
func (v Variant) Excluded() bool {
	for _, p := range v.Projects {
		if p.Excluded() {
			return true
		}
	}
	return false
}

// Stack is the union of every constituent Project's stack, de-duplicated with
// first-appearance order preserved (across Projects in \input order). It is the
// flat tech coverage a Match compares a Job Offer against and a Cover Letter is
// grounded in — the union, not a per-Project breakdown, because fit and letter
// drafting reason about what the role resume as a whole demonstrates. Consumers
// never re-aggregate; they call this once.
func (v Variant) Stack() []string {
	return unionTokens(v.Projects, func(p Project) []string { return p.Stack })
}

// Signals is the union of every constituent Project's signals, de-duplicated
// with first-appearance order preserved. See Stack for the aggregation
// rationale.
func (v Variant) Signals() []string {
	return unionTokens(v.Projects, func(p Project) []string { return p.Signals })
}

// Summary is the constituent Projects' one-line summaries joined as
// "<project>: <summary>" pairs (semicolon-separated, in \input order), so the
// role's overall story travels with the per-Project names a Cover Letter can
// reference. A Variant with no Projects yields the empty string.
func (v Variant) Summary() string {
	if len(v.Projects) == 0 {
		return ""
	}
	var b strings.Builder
	for i, p := range v.Projects {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(p.Name)
		b.WriteString(": ")
		b.WriteString(p.Summary)
	}
	return b.String()
}

// MarshalJSON renders a Variant as {"name", "projects", "excluded"}: the role
// name, its constituent Projects' parsed metadata (issue 001: "each carrying its
// name and its Projects' parsed metadata"), and the computed exclusion flag so a
// reader of GET /api/resume-variants can see at a glance which Variants are
// drafts. Excluded is derived (Variant.Excluded) rather than stored, so it can
// never drift from the Projects' status values; nil Projects serializes as []
// rather than null.
func (v Variant) MarshalJSON() ([]byte, error) {
	projects := v.Projects
	if projects == nil {
		projects = []Project{}
	}
	return json.Marshal(struct {
		Name     string    `json:"name"`
		Projects []Project `json:"projects"`
		Excluded bool      `json:"excluded"`
	}{
		Name:     v.Name,
		Projects: projects,
		Excluded: v.Excluded(),
	})
}

// unionTokens flattens the tokens picked from each Project by pick, de-duplicating
// while preserving first-appearance order across Projects in slice order. It is
// the shared implementation behind Variant.Stack and Variant.Signals.
func unionTokens(projects []Project, pick func(Project) []string) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, p := range projects {
		for _, t := range pick(p) {
			if t == "" {
				continue
			}
			if _, ok := seen[t]; ok {
				continue
			}
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	return out
}

// Reader exposes resume-variants lookups. It is the interface consumers outside
// this module — Job Offer Match (issue 004) first, Job Application (issue 005)
// later — depend on, so they program against the read contract rather than the
// concrete filesystem-walking Service. Mirrors internal/joboffer.Reader: the
// cross-module seam is the interface, never the other module's internals.
type Reader interface {
	// ListVariants returns every buildable role Variant from the configured
	// checkout (one per ROLES entry), each carrying its constituent Projects'
	// parsed metadata. Draft Variants are included verbatim — Excluded() is the
	// caller's filter to apply, per issue 009, not a property this read hides:
	// Job Offer Match filters them out of its ranked candidates, and Job
	// Application re-checks the chosen one before building, both independently.
	ListVariants(ctx context.Context) ([]Variant, error)
}

// Compile-time assertion that the concrete service satisfies the Reader the
// composition root hands to consumers.
var _ Reader = (*Service)(nil)
