package resumevariants

import (
	"errors"
	"fmt"
	"strings"
)

// requiredHeaderFields are the Metadata Header keys every project file must
// declare, in the order parseHeader validates them. They map directly onto the
// Project fields Nomi compares a Job Offer against (see CONTEXT.md). The
// `local` and `roadmap source` keys resume-variants also defines are
// deliberately absent: Nomi's Project value does not carry them, so they are
// tolerated-and-ignored rather than required.
var requiredHeaderFields = []string{"project", "stack", "signals", "summary"}

// parseHeader reads the Metadata Header from a project .tex file's bytes and
// returns the parsed Project. The header is the maximal run of `%%` comment
// lines at the top of the file (see resume-variants' CONTEXT.md); the first
// non-`%%` line ends it. A file with no header, a header missing any required
// field, an empty required field, or a header line that is not `%% key: value`
// all yield a clear error rather than a partial Project — per issue 001 a
// malformed file must never produce a silently incomplete result.
func parseHeader(content []byte) (Project, error) {
	fields := map[string]string{}
	sawHeader := false
	for _, raw := range strings.Split(string(content), "\n") {
		line := strings.TrimRight(raw, "\r")
		if !strings.HasPrefix(line, "%%") {
			break // first non-comment line ends the header block
		}
		sawHeader = true
		key, val, ok := splitHeaderLine(line)
		if !ok {
			return Project{}, fmt.Errorf("malformed metadata line %q (want %%%% key: value)", line)
		}
		// Last definition wins; resume-variants writes each field exactly once.
		fields[key] = val
	}
	if !sawHeader {
		return Project{}, errors.New("no metadata header found (expected a %% project:/%% stack:/%% signals:/%% summary: block at the top of the file)")
	}

	p := Project{}
	for _, key := range requiredHeaderFields {
		raw, present := fields[key]
		if !present {
			return Project{}, fmt.Errorf("missing required metadata field %q (%%%% %s:)", key, key)
		}
		val := strings.TrimSpace(raw)
		if val == "" {
			return Project{}, fmt.Errorf("empty metadata field %q (%%%% %s:)", key, key)
		}
		switch key {
		case "project":
			p.Name = val
		case "stack":
			p.Stack = splitCSV(val)
		case "signals":
			p.Signals = splitCSV(val)
		case "summary":
			p.Summary = val
		}
	}
	// status is optional: resume-variants project files may declare a %% status
	// value (e.g. "PLANNED — not yet implemented") to mark a project not yet
	// real. Nomi surfaces it unmodified (issue 001); a non-empty value makes the
	// Project a draft and, via Variant.Excluded, excludes any Variant that
	// includes it from Match/Build (issue 009). It is intentionally NOT a
	// required field, so a file without it parses fine and yields Status "".
	if raw, ok := fields["status"]; ok {
		p.Status = strings.TrimSpace(raw)
	}
	return p, nil
}

// splitHeaderLine splits a `%% key: value` comment line into its key and value,
// splitting on the first colon so a value may itself contain colons (e.g. a URL
// in a summary). ok is false when the line is not a parseable key/value pair —
// no colon, or an empty key.
func splitHeaderLine(line string) (key, val string, ok bool) {
	rest := strings.TrimSpace(strings.TrimPrefix(line, "%%"))
	idx := strings.Index(rest, ":")
	if idx < 0 {
		return "", "", false
	}
	key = strings.TrimSpace(rest[:idx])
	if key == "" {
		return "", "", false
	}
	return key, rest[idx+1:], true
}

// splitCSV splits a comma-separated metadata value (stack, signals) into
// trimmed, non-empty tokens: "Go, SvelteKit, SQLite" -> ["Go","SvelteKit","SQLite"].
// Empty tokens such as a trailing comma are dropped.
func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// parseRoles reads resume/Makefile's ROLES assignment and returns the role
// names in declaration order. ROLES is the canonical list of real, buildable
// Variants (issue 001): Nomi reads it rather than scanning role .tex files, so a
// role deliberately left unbuilt (its file present but absent from ROLES) is
// mechanically excluded rather than something Nomi guesses at.
//
// The assignment spans one or more physical lines joined by make's `\` line
// continuation, e.g.:
//
//	ROLES            = fullstack_engineer platform_engineer \
//	                    distributed_systems_engineer database_engineer \
//	                    ...
//
// A Makefile with no ROLES assignment, or one whose value is empty, yields a
// clear error — both mean Nomi cannot know which Variants are real.
func parseRoles(makefile string) ([]string, error) {
	lines := strings.Split(makefile, "\n")
	start, ok := findRolesAssignment(lines)
	if !ok {
		return nil, errors.New(
			"resume-variants: resume/Makefile has no ROLES assignment " +
				"(expected a line like `ROLES = fullstack_engineer ...`)",
		)
	}
	// Reconstruct the assignment's full value, joining make's `\` line
	// continuations. The first physical line contributes the text after `=`;
	// each subsequent continuation line contributes its full text. Whitespace
	// (spaces, tabs, newlines) between tokens is collapsed by the final split.
	eq := strings.IndexByte(lines[start], '=')
	value := lines[start][eq+1:]
	for endsWithContinuation(value) {
		value = stripTrailingBackslash(value)
		start++
		if start >= len(lines) {
			return nil, errors.New("resume-variants: resume/Makefile ROLES assignment ends with a dangling line continuation")
		}
		value += "\n" + lines[start]
	}
	roles := strings.Fields(value)
	if len(roles) == 0 {
		return nil, errors.New("resume-variants: resume/Makefile ROLES assignment is empty")
	}
	return roles, nil
}

// findRolesAssignment locates the ROLES assignment line: a line beginning with
// `ROLES` (at column 0) immediately followed by optional whitespace and `=`. It
// does not match commented lines (#ROLES) or unrelated identifiers (ROLES_EXTRA).
func findRolesAssignment(lines []string) (int, bool) {
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if !strings.HasPrefix(line, "ROLES") {
			continue
		}
		rest := strings.TrimLeft(line[len("ROLES"):], " \t")
		if strings.HasPrefix(rest, "=") {
			return i, true
		}
	}
	return -1, false
}

// endsWithContinuation reports whether s ends with make's line-continuation
// backslash, tolerating trailing whitespace and a trailing carriage return.
func endsWithContinuation(s string) bool {
	return strings.HasSuffix(strings.TrimRight(s, " \t\r"), "\\")
}

// stripTrailingBackslash removes the single trailing line-continuation backslash
// (and any whitespace between it and the newline Nomi will re-add), so joined
// tokens do not carry a stray `\`. It assumes endsWithContinuation(s) is true.
func stripTrailingBackslash(s string) string {
	trimmed := strings.TrimRight(s, " \t\r")
	trimmed = strings.TrimSuffix(trimmed, "\\")
	return trimmed
}

// parseRoleInputs reads a role resume .tex file's bytes and returns the project
// paths it \inputs, in order, as resume/-relative paths (e.g.
// "projects/systems/en/rest_api_platform"). Only \input lines whose target is
// under projects/ are returned: a role file also \inputs non-project fragments
// (\input{preamble}, \input{sections/en/header}, \input{sections/education},
// \input{sections/en/skills_<role>}) which are not Projects and must not be
// resolved as such. issue 001: "its constituent Projects are discovered by
// parsing the \input{projects/...} lines in its role file".
func parseRoleInputs(roleFile string) []string {
	var paths []string
	const prefix = `\input{projects/`
	for _, raw := range strings.Split(roleFile, "\n") {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		open := strings.IndexByte(line, '{')
		close := strings.IndexByte(line, '}')
		if open < 0 || close < open {
			continue
		}
		paths = append(paths, line[open+1:close])
	}
	return paths
}
