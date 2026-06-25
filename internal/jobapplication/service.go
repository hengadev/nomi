package jobapplication

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"nomi/internal/joboffer"
	"nomi/internal/resumevariants"
)

// Service is the job application module's front door. It implements the
// commitment step (CONTEXT.md, issue 005): given a Job Offer and a chosen
// Variant name, it loads the offer, independently re-checks that the Variant is
// real (issue 009 — a draft Variant is never buildable, even named directly,
// bypassing Match), drafts a Cover Letter via one Ollama call, builds the
// compiled resume PDF via resumevariants.Builder, and persists a new Job
// Application at the Drafted status. It also fronts the read path (Get) and the
// cover-letter edit path (EditCoverLetter).
//
// Match never blocks this step based on fit level: the service takes only the
// chosen Variant name and never consults Match's fit levels, so a Weak-fit
// Variant is as usable as a Strong one (CONTEXT.md — the user picks whichever
// Variant to proceed with, regardless of fit). The one rule it re-applies is
// issue 009's exclusion check.
//
// The Service depends on joboffer.Reader and resumevariants.Reader (never their
// internals), its own Store, an OllamaClient, and a resumevariants.Builder — all
// injected, so the orchestration is unit-testable with fakes.
type Service struct {
	store    Store
	offers   joboffer.Reader
	variants resumevariants.Reader
	ollama   OllamaClient
	builder  resumevariants.Builder
}

// NewService wires the service's five collaborators.
func NewService(
	store Store,
	offers joboffer.Reader,
	variants resumevariants.Reader,
	ollama OllamaClient,
	builder resumevariants.Builder,
) *Service {
	return &Service{store: store, offers: offers, variants: variants, ollama: ollama, builder: builder}
}

// Create is the commitment step: pick one Variant of a Job Offer and start
// drafting. It returns the persisted Job Application — a separate record from
// the Job Offer (ADR 0003), starting at Drafted, carrying the drafted Cover
// Letter and the built resume PDF path.
//
// Order of operations is load-offer → exclusion-check → draft cover letter →
// build PDF → persist, so any failure leaves nothing behind: an unknown Job
// Offer yields joboffer.ErrNotFound (wrapped) for a 404; an unknown or draft
// Variant yields ErrUnknownVariant / ErrVariantExcluded (both create nothing);
// a model or build failure surfaces a clear error and persists no record. This
// matches the codebase's all-or-nothing creation semantics (e.g. jobmatch
// persists nothing on a model error).
func (s *Service) Create(ctx context.Context, jobOfferID int64, variantName string) (JobApplication, error) {
	if jobOfferID <= 0 {
		return JobApplication{}, errors.New("job application: job offer id is required")
	}
	if strings.TrimSpace(variantName) == "" {
		return JobApplication{}, errors.New("job application: variant name is required")
	}

	// Load the offer first: an unknown id aborts before any Variant lookup,
	// drafting, building, or persistence. Wrapping ErrNotFound keeps it
	// distinguishable for the handler's 404.
	offer, err := s.offers.GetByID(ctx, jobOfferID)
	if err != nil {
		if errors.Is(err, joboffer.ErrNotFound) {
			return JobApplication{}, fmt.Errorf("job application: create for job offer %d: %w", jobOfferID, joboffer.ErrNotFound)
		}
		return JobApplication{}, fmt.Errorf("job application: load job offer: %w", err)
	}

	// Independently re-check issue 009's exclusion rule. Match already filters
	// draft Variants out of its ranked candidates, but a caller can name a
	// Variant directly here, bypassing Match — so the check is repeated rather
	// than trusted. A Variant whose project carries a non-empty %% status value
	// is not yet real and must never be drafted or built. This is the only
	// Variant-level rule: fit level is never consulted, so a Weak-fit Variant is
	// as usable as a Strong one (CONTEXT.md).
	variant, err := s.resolveVariant(ctx, variantName)
	if err != nil {
		return JobApplication{}, err
	}

	// Draft the cover letter from the offer's requirements and the Variant's
	// metadata, passed as plain value types so the adapter stays decoupled from
	// the joboffer/resumevariants internals.
	coverLetter, err := s.ollama.DraftCoverLetter(ctx, toOfferInput(offer), toVariantInput(variant))
	if err != nil {
		return JobApplication{}, fmt.Errorf("job application: draft cover letter: %w", err)
	}
	if strings.TrimSpace(coverLetter) == "" {
		// Defense in depth: a model that emits the schema's object but an empty
		// letter is a generation failure, not a usable application.
		return JobApplication{}, errors.New("job application: model returned an empty cover letter")
	}

	// Build the compiled resume PDF by shelling out to resume-variants'
	// `make <variant>`. The draft already succeeded, but the record is not
	// persisted until the build succeeds too — a build failure means no Job
	// Application is created (atomic), rather than a half-application with a
	// letter but no resume.
	build, err := s.builder.Build(ctx, variant.Name)
	if err != nil {
		return JobApplication{}, fmt.Errorf("job application: build resume pdf: %w", err)
	}

	persisted, err := s.store.Create(ctx, offer.ID, variant.Name, coverLetter, build.PDFPath)
	if err != nil {
		return JobApplication{}, fmt.Errorf("job application: persist: %w", err)
	}
	return persisted, nil
}

// Get returns the one Job Application, including its Cover Letter text and the
// resume PDF path. An unknown id yields ErrNotFound. While the Job Application
// is Drafted the returned cover letter is editable (EditCoverLetter); once the
// status moves forward the wording is locked.
func (s *Service) Get(ctx context.Context, id int64) (JobApplication, error) {
	if id <= 0 {
		return JobApplication{}, errors.New("job application: id is required")
	}
	ja, err := s.store.GetByID(ctx, id)
	if err != nil {
		return JobApplication{}, fmt.Errorf("job application: get %d: %w", id, err)
	}
	return ja, nil
}

// EditCoverLetter overwrites the Cover Letter text in place — same overwrite
// semantics as a Post Suggestion's body edit (no separate record of the original
// wording is kept). It is only permitted while the Job Application is Drafted;
// once the status has moved forward (Applied and beyond) the wording is locked
// and this returns ErrCoverLetterLocked, changing nothing. An unknown id yields
// ErrNotFound.
//
// The Drafted guard is enforced here (load + check), not left to the Store, so
// the domain rule travels with the orchestration that owns the status concept.
func (s *Service) EditCoverLetter(ctx context.Context, id int64, coverLetter string) (JobApplication, error) {
	if id <= 0 {
		return JobApplication{}, errors.New("job application: id is required")
	}
	if strings.TrimSpace(coverLetter) == "" {
		return JobApplication{}, errors.New("job application: cover letter is required")
	}

	ja, err := s.store.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return JobApplication{}, ErrNotFound
		}
		return JobApplication{}, fmt.Errorf("job application: load for edit: %w", err)
	}
	if !ja.Status.coverLetterEditable() {
		return JobApplication{}, ErrCoverLetterLocked
	}

	updated, err := s.store.UpdateCoverLetter(ctx, id, coverLetter)
	if err != nil {
		return JobApplication{}, fmt.Errorf("job application: edit cover letter: %w", err)
	}
	return updated, nil
}

// UpdateStatus applies one forward status transition to a Job Application,
// returning the updated record. It loads the record first and consults the
// state machine (Status.canTransitionTo) before writing anything: an invalid
// transition — skipping forward (e.g. Drafted → Interviewing), moving backward,
// or moving out of a terminal status — yields ErrInvalidTransition and changes
// nothing. An unknown id yields ErrNotFound.
//
// Once the status leaves Drafted the cover letter is locked (EditCoverLetter
// refuses further edits); this is the only path that advances status, so the
// lock boundary is exactly the Drafted → Applied step.
func (s *Service) UpdateStatus(ctx context.Context, id int64, next Status) (JobApplication, error) {
	if id <= 0 {
		return JobApplication{}, errors.New("job application: id is required")
	}

	ja, err := s.store.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return JobApplication{}, ErrNotFound
		}
		return JobApplication{}, fmt.Errorf("job application: load for status change: %w", err)
	}
	if !ja.Status.canTransitionTo(next) {
		return JobApplication{}, fmt.Errorf("job application: %s -> %s: %w", ja.Status, next, ErrInvalidTransition)
	}

	updated, err := s.store.UpdateStatus(ctx, id, next)
	if err != nil {
		return JobApplication{}, fmt.Errorf("job application: update status: %w", err)
	}
	return updated, nil
}

// resolveVariant finds the named Variant in the resume-variants catalogue and
// applies issue 009's exclusion check independently of Match. An unknown name
// yields ErrUnknownVariant; a draft (excluded) Variant yields ErrVariantExcluded.
// Both abort creation before any drafting or building.
func (s *Service) resolveVariant(ctx context.Context, name string) (resumevariants.Variant, error) {
	all, err := s.variants.ListVariants(ctx)
	if err != nil {
		return resumevariants.Variant{}, fmt.Errorf("job application: load resume-variants: %w", err)
	}
	for _, v := range all {
		if v.Name == name {
			if v.Excluded() {
				return resumevariants.Variant{}, fmt.Errorf("job application: variant %q: %w", name, ErrVariantExcluded)
			}
			return v, nil
		}
	}
	return resumevariants.Variant{}, fmt.Errorf("job application: variant %q: %w", name, ErrUnknownVariant)
}

func toOfferInput(o joboffer.JobOffer) JobOfferInput {
	return JobOfferInput{
		Title:       o.Title,
		Company:     o.Company,
		Location:    o.Location,
		Description: o.Description,
	}
}

func toVariantInput(v resumevariants.Variant) VariantInput {
	return VariantInput{
		Name:    v.Name,
		Stack:   v.Stack(),
		Signals: v.Signals(),
		Summary: v.Summary(),
	}
}
