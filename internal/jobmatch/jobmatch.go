// Package jobmatch implements Job Offer Match (CONTEXT.md, issue 004): comparing
// a Job Offer's requirements against every resume-variants Variant at once, in a
// single Ollama structured-output call, to produce a ranked list of Variants
// each carrying a qualitative fit level (Strong, Moderate, or Weak) and a short
// rationale — never a numeric score.
//
// The package mirrors internal/generation's shape: a Service orchestrating one
// "run" (here a Match), its own Store for the persisted Match + Candidate rows,
// and an OllamaClient adapter that owns the single HTTP structured-output call.
// As with Content Generation Requests, a re-Match on the same Job Offer creates
// a brand-new Match record; earlier Matches and their Candidates are untouched
// and still retrievable — Matching is exploration, and history is kept honest.
//
// The module depends on joboffer.Reader (to load the offer) and
// resumevariants.Reader (to load the Variants), never on their internals. Draft
// Variants — those whose project carries a non-empty %% status value — are
// filtered out entirely before the model is ever called (issue 009): they are
// not real choices, so they never appear among the candidates, not even as a
// Weak fit.
package jobmatch

import (
	"context"
	"fmt"
	"time"
)

// FitLevel is the qualitative fit of one Variant against a Job Offer — Strong,
// Moderate, or Weak. Per CONTEXT.md fit is qualitative by design: there is
// deliberately no numeric Match Score / Fit Score, so the value is an enum, not
// a number. The string value is what is stored on candidate rows
// (job_offer_match_candidates.fit_level) and exchanged over JSON.
type FitLevel string

const (
	FitStrong   FitLevel = "strong"
	FitModerate FitLevel = "moderate"
	FitWeak     FitLevel = "weak"
)

// Valid reports whether f is one of the three fit levels.
func (f FitLevel) Valid() bool {
	switch f {
	case FitStrong, FitModerate, FitWeak:
		return true
	}
	return false
}

// ParseFitLevel converts a raw string (e.g. from the model's JSON output) into a
// FitLevel, returning an error for anything that is not one of the three known
// levels. Defense in depth: the Ollama schema's enum should already prevent an
// unknown value, but the service re-validates rather than trusting the model.
func ParseFitLevel(s string) (FitLevel, error) {
	f := FitLevel(s)
	if !f.Valid() {
		return "", fmt.Errorf("job match: unknown fit level %q (want one of strong, moderate, weak)", s)
	}
	return f, nil
}

// Match is one Job Offer Match run: a single Ollama call that ranked the Job
// Offer's eligible Variants. Its ranked Candidates are carried alongside it in
// MatchWithCandidates; a Match row on its own (Store.ListByJobOffer) is just the
// run's identity + timestamp. Immutable after creation.
type Match struct {
	ID         int64
	JobOfferID int64
	CreatedAt  time.Time
}

// Candidate is one entry in a Match's ranked list: one Variant's qualitative fit
// against the Job Offer. Rank is the 1-based position in the order the model
// returned the candidates (best-fit first), preserved verbatim rather than
// re-derived from the fit level. Variant is the resume-variants project name;
// FitLevel is qualitative; Rationale is the model's short written justification.
//
// The ID, MatchID and CreatedAt fields are assigned by the Store on persist and
// are zero in the Ollama adapter's raw output; Rank is assigned by the Service
// from the model's output order before persist.
type Candidate struct {
	ID        int64
	MatchID   int64
	Rank      int
	Variant   string
	FitLevel  FitLevel
	Rationale string
	CreatedAt time.Time
}

// MatchWithCandidates is a Match together with its ranked Candidates — the shape
// the create-match flow returns and the list-matches read nests under each Match.
// Candidates are in rank order (Rank ascending).
type MatchWithCandidates struct {
	Match      Match
	Candidates []Candidate
}

// Store persists Match runs and their ranked Candidates, and reads them back.
// It is jobmatch's own persistence point (Candidates have no home in any other
// module), mirroring generation's RequestStore + the suggestion Store rolled
// into one. All of its writes are all-or-nothing: a Match is created together
// with every one of its Candidates.
type Store interface {
	// Create inserts a new Match row for the Job Offer together with all its
	// Candidates (in their given rank order) in one operation, returning the
	// persisted Match with its Candidates carrying assigned ids/timestamps.
	Create(ctx context.Context, jobOfferID int64, candidates []Candidate) (MatchWithCandidates, error)
	// ListByJobOffer returns every Match run for a Job Offer, each with its
	// ranked Candidates nested, most recent Match first (candidates in rank
	// order within each). Older Matches are kept, never overwritten or dropped.
	ListByJobOffer(ctx context.Context, jobOfferID int64) ([]MatchWithCandidates, error)
}

// OllamaClient ranks Variants against a Job Offer in a single structured-output
// call. Implementations own the prompt + JSON-Schema building and the HTTP call,
// and return one Candidate per input Variant (Variant/FitLevel/Rationale
// populated; Rank/ID/MatchID/CreatedAt zero, assigned later). The Service
// validates the result (every fit level valid, the variant set complete) before
// persisting, exactly as generation validates a model's candidate count — it
// does not trust the model output.
type OllamaClient interface {
	Match(ctx context.Context, offer JobOfferInput, variants []VariantInput) ([]Candidate, error)
}

// JobOfferInput is the Job Offer's requirements handed to the model: the
// captured fields that define what the role asks for. It is a value type built
// from a joboffer.JobOffer by the Service, so the OllamaClient stays decoupled
// from the joboffer package's internals (it depends only on this read shape).
type JobOfferInput struct {
	Title       string
	Company     string
	Location    string
	Description string
}

// VariantInput is one Variant's fit-relevant metadata handed to the model: the
// name plus stack/signals/summary it is to be judged on. Built from a
// resumevariants.Variant by the Service, so the OllamaClient depends on this
// shape rather than the resumevariants package's internals. Draft Variants never
// reach here — the Service filters them (issue 009) before building inputs.
type VariantInput struct {
	Name    string
	Stack   []string
	Signals []string
	Summary string
}
