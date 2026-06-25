package jobmatch

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"nomi/internal/joboffer"
	"nomi/internal/resumevariants"
)

// Service is the job match module's front door. It runs one Job Offer Match
// (CONTEXT.md): load the Job Offer, load every resume-variants Variant, drop the
// draft (excluded) ones per issue 009, hand the rest plus the offer's
// requirements to one Ollama structured-output call, validate the model's ranked
// output, and persist a new Match with its Candidates. It also fronts the read
// path (ListMatches) for the matches-list endpoint.
//
// Re-Matching the same Job Offer always creates a new Match record; the prior
// Match and its Candidates are untouched and still retrievable — consistent with
// how Content Generation Request regenerations coexist, and with CONTEXT.md's
// "the new Match does not delete the previous one."
//
// The Service depends on joboffer.Reader and resumevariants.Reader (never their
// internals), its own Store, and an OllamaClient — all injected, so the
// orchestration is unit-testable with fakes.
type Service struct {
	store    Store
	offers   joboffer.Reader
	variants resumevariants.Reader
	ollama   OllamaClient
}

// NewService wires the service's four collaborators.
func NewService(store Store, offers joboffer.Reader, variants resumevariants.Reader, ollama OllamaClient) *Service {
	return &Service{store: store, offers: offers, variants: variants, ollama: ollama}
}

// Match runs a single Job Offer Match for the given Job Offer and returns the
// persisted Match with its ranked Candidates. A Job Offer that does not exist
// yields joboffer.ErrNotFound (wrapped) before any generation or persistence, so
// the caller can answer 404 and create nothing. Any other failure — no eligible
// Variants, a model error, or a malformed model result (an unknown fit level, or
// a candidate set that does not rank every eligible Variant exactly once) —
// returns a clear error and persists nothing.
func (s *Service) Match(ctx context.Context, jobOfferID int64) (MatchWithCandidates, error) {
	if jobOfferID <= 0 {
		return MatchWithCandidates{}, errors.New("job match: job offer id is required")
	}

	// Load the offer first: an unknown id aborts before any Variant lookup,
	// model call, or persistence. Wrapping ErrNotFound keeps it distinguishable
	// for the handler's 404.
	offer, err := s.offers.GetByID(ctx, jobOfferID)
	if err != nil {
		if errors.Is(err, joboffer.ErrNotFound) {
			return MatchWithCandidates{}, fmt.Errorf("job match: match against job offer %d: %w", jobOfferID, joboffer.ErrNotFound)
		}
		return MatchWithCandidates{}, fmt.Errorf("job match: load job offer: %w", err)
	}

	// Load every Variant, then drop the draft ones (issue 009): a Variant whose
	// project carries a non-empty %% status value is not yet real, so it must
	// never appear among the candidates — not even as a Weak fit. The filter is
	// applied here, before the model is ever called, so draft Variants are not a
	// real choice the model could rank.
	all, err := s.variants.ListVariants(ctx)
	if err != nil {
		return MatchWithCandidates{}, fmt.Errorf("job match: load resume-variants: %w", err)
	}
	eligible := make([]resumevariants.Variant, 0, len(all))
	for _, v := range all {
		if v.Excluded() {
			continue
		}
		eligible = append(eligible, v)
	}
	if len(eligible) == 0 {
		// Nothing real to rank. There is no meaningful Ollama call to make, and a
		// Match with zero candidates is not actionable, so surface a clear error
		// rather than persisting an empty run. This is a precondition state, not
		// a malformed request — the handler surfaces it as a service-level error.
		return MatchWithCandidates{}, errors.New(
			"job match: no eligible resume-variants to match against " +
				"(every Variant is currently a draft with a %% status, or none are configured)",
		)
	}

	// One structured-output call ranks every eligible Variant at once. The
	// offer's text and each Variant's metadata are passed as plain value types,
	// so the adapter stays decoupled from the joboffer/resumevariants internals.
	raw, err := s.ollama.Match(ctx, toOfferInput(offer), toVariantInputs(eligible))
	if err != nil {
		return MatchWithCandidates{}, fmt.Errorf("job match: rank variants: %w", err)
	}

	// Validate the model's output before any persistence: every fit level must
	// be one of strong/moderate/weak, and the candidate set must rank every
	// eligible Variant exactly once (no omissions, no inventions, no dupes). A
	// Match is a ranking of the real Variants — an incomplete or padded one is
	// malformed, so the whole batch is rejected and nothing is written, exactly
	// as generation rejects a wrong candidate count.
	candidates := make([]Candidate, 0, len(raw))
	seenCounts := make(map[string]int, len(eligible))
	for i, c := range raw {
		if !c.FitLevel.Valid() {
			return MatchWithCandidates{}, fmt.Errorf(
				"job match: candidate %d (%s) has unknown fit level %q", i+1, c.Variant, c.FitLevel,
			)
		}
		candidates = append(candidates, Candidate{
			Variant:   c.Variant,
			FitLevel:  c.FitLevel,
			Rationale: c.Rationale,
		})
		seenCounts[c.Variant]++
	}
	eligibleCounts := make(map[string]int, len(eligible))
	for _, v := range eligible {
		eligibleCounts[v.Name]++
	}
	if !reflect.DeepEqual(seenCounts, eligibleCounts) {
		return MatchWithCandidates{}, fmt.Errorf(
			"job match: model candidate set does not match eligible variants (got %v, want %v)",
			seenCounts, eligibleCounts,
		)
	}

	// Rank is the model's own output order (best-fit first), preserved verbatim.
	for i := range candidates {
		candidates[i].Rank = i + 1
	}

	persisted, err := s.store.Create(ctx, offer.ID, candidates)
	if err != nil {
		return MatchWithCandidates{}, fmt.Errorf("job match: persist match: %w", err)
	}
	return persisted, nil
}

// ListMatches returns every Match run for a Job Offer with its ranked
// Candidates nested, most recent Match first — the read the matches-list
// endpoint renders, surfacing older Matches rather than discarding them. A
// Job Offer with no Matches yet yields an empty (non-nil) slice.
func (s *Service) ListMatches(ctx context.Context, jobOfferID int64) ([]MatchWithCandidates, error) {
	if jobOfferID <= 0 {
		return nil, errors.New("job match: job offer id is required")
	}
	matches, err := s.store.ListByJobOffer(ctx, jobOfferID)
	if err != nil {
		return nil, fmt.Errorf("job match: list matches for job offer %d: %w", jobOfferID, err)
	}
	return matches, nil
}

func toOfferInput(o joboffer.JobOffer) JobOfferInput {
	return JobOfferInput{
		Title:       o.Title,
		Company:     o.Company,
		Location:    o.Location,
		Description: o.Description,
	}
}

func toVariantInputs(vs []resumevariants.Variant) []VariantInput {
	out := make([]VariantInput, len(vs))
	for i, v := range vs {
		out[i] = VariantInput{
			Name:    v.Name,
			Stack:   v.Stack(),
			Signals: v.Signals(),
			Summary: v.Summary(),
		}
	}
	return out
}
