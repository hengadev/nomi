// Package platform models the Social Platforms a Post Suggestion targets.
//
// It lives in shared (not inside any single module) on purpose: both the
// generation and suggestion modules refer to platforms, but the PRD forbids a
// direct dependency between those modules. Keeping the Platform type in a
// neutral package lets each module depend on this type without one module
// importing the other.
//
// At this scope the only Social Platforms are LinkedIn and X (see CONTEXT.md).
package platform

import "fmt"

// Platform is the destination a Post Suggestion is written for. The string
// value is what is stored on rows (post_suggestions.platform,
// content_generation_requests.platforms) and exchanged over JSON.
type Platform string

const (
	LinkedIn Platform = "linkedin"
	X        Platform = "x"
)

// All returns every platform supported at this scope, in a stable order.
func All() []Platform { return []Platform{LinkedIn, X} }

// Valid reports whether p is one of the supported platforms.
func (p Platform) Valid() bool {
	switch p {
	case LinkedIn, X:
		return true
	}
	return false
}

// Parse converts a raw string (e.g. from JSON input) into a Platform, returning
// an error for anything that is not a known platform.
func Parse(s string) (Platform, error) {
	p := Platform(s)
	if !p.Valid() {
		return "", fmt.Errorf("platform: unknown %q (want one of %v)", s, names())
	}
	return p, nil
}

func names() []string {
	out := make([]string, 0, len(All()))
	for _, p := range All() {
		out = append(out, string(p))
	}
	return out
}
