// Package query builds the read models the frontend needs — views that span
// the article, generation, suggestion, job-offer, and job-match modules.
//
// Per docs/prd/content-suggestion-capability.md, this aggregation lives outside
// any single module: it takes each module's reader interface as a parameter
// rather than forcing a dependency direction between modules that don't
// otherwise need one. So this package imports those modules' exported reader
// interfaces, and none of those modules import each other.
package query

import (
	"context"
	"errors"
	"time"

	"nomi/internal/article"
	"nomi/internal/generation"
	"nomi/internal/jobapplication"
	"nomi/internal/jobmatch"
	"nomi/internal/joboffer"
	"nomi/internal/shared/platform"
	"nomi/internal/suggestion"
)

// ArticleDetail is the nested view rendered on the article detail page: the
// article itself, plus every Content Generation Request run against it, each
// carrying its Post Suggestions.
type ArticleDetail struct {
	Article  article.Article
	Requests []RequestWithSuggestions
}

// ArticleSummary is one row of the history list: an article that has had at
// least one Content Generation Request, plus the aggregated counts the list
// uses as a per-article summary (how many requests, how many suggestions in
// total, and how many of those are approved). It carries no body content — the
// list is an index, and the heavy per-suggestion text lives on the detail view.
type ArticleSummary struct {
	Article         article.Article
	RequestCount    int
	SuggestionTotal int
	ApprovedCount   int
	RejectedCount   int
	PendingCount    int
	// Platforms is the distinct set of Social Platforms targeted across every
	// request for this article, in the canonical platform.All() order.
	Platforms []platform.Platform
	// LastActivityAt is the created_at of the article's most recent request —
	// the timestamp the list sorts on and surfaces as "last activity".
	LastActivityAt time.Time
}

// JobOfferSummary is one row of the Job Offer browse list (issue 007): a
// captured Job Offer plus a glance at its most recent Job Offer Match — the
// top-fit (rank 1) Variant and its qualitative fit level — so the list gives a
// sense of fit at a glance without opening each offer. When no Match has been
// run yet, Matched is false and the remaining fields are zero values; the row
// still appears, clearly unmatched, rather than being omitted. Per CONTEXT.md a
// Job Offer can sit unreviewed or be Matched repeatedly without ever having a
// Job Application, and this view browses what's been captured regardless of
// commitment, so neither Matching nor an application is a precondition for
// appearing here.
type JobOfferSummary struct {
	Offer joboffer.JobOffer
	// Matched reports whether at least one Match has been run for the offer.
	Matched bool
	// TopVariant is the Variant the most recent Match ranked #1 (best fit).
	TopVariant string
	// TopFitLevel is that top Variant's qualitative fit level (never a score).
	TopFitLevel jobmatch.FitLevel
	// MatchedAt is the most recent Match's created_at.
	MatchedAt time.Time
}

// JobApplicationSummary is one row of the Job Application tracker (issue 008):
// a Job Application paired with its parent Job Offer's identity, so the
// cross-offer worklist shows what role and company each application targets
// without a click into the detail view. Per CONTEXT.md a Job Application is a
// separate record from its Job Offer, so the join lives here in the view layer
// (the composition-of-readers seam) rather than in either module — exactly as
// JobOfferHistory joins each offer to its most recent Match.
//
// The Application carries the chosen Variant and the current Status (which the
// detail view renders and advances); the Offer carries only the identity fields
// the list needs at a glance (title/company). Applications still at Drafted are
// included — they are real commitments being tracked, not filtered out (contrast
// with the Content Inbox, which drops articles with no pending work).
type JobApplicationSummary struct {
	Application jobapplication.JobApplication
	Offer       joboffer.JobOffer
}

// RequestWithSuggestions pairs a request with the suggestions it produced.
type RequestWithSuggestions struct {
	Request     generation.ContentGenerationRequest
	Suggestions []suggestion.Suggestion
}

// InboxArticle is one card of the Content Inbox (CONTEXT.md): an Article that
// currently has at least one pending Post Suggestion, carrying just those
// pending suggestions — the only ones left to review. Approved and rejected
// suggestions are absent, and an article with no pending work never yields an
// InboxArticle at all, so the inbox is a true cross-Article worklist over what
// still needs attention rather than another index of everything.
type InboxArticle struct {
	Article     article.Article
	Suggestions []suggestion.Suggestion
}

// View composes the modules' readers into cross-module read models.
type View struct {
	articles    article.Reader
	requests    generation.RequestStore
	suggestions suggestion.Store
	offers      joboffer.Reader
	matches     jobmatch.Store
	apps        jobapplication.Store
}

// New builds a View from each module's reader interface. The article, request,
// and suggestion readers back the content-suggestion views (ArticleHistory,
// ArticleDetail, ContentInbox); the job-offer reader and job-match store back
// the Job Offer browse list (issue 007), which joins each offer to its most
// recent Match; the job-application store back the Job Application tracker
// (issue 008), which pairs each application with its parent Job Offer. Each
// module is passed by interface, never by internals, so the dependency
// direction stays one-way into this package.
func New(
	articles article.Reader,
	requests generation.RequestStore,
	suggestions suggestion.Store,
	offers joboffer.Reader,
	matches jobmatch.Store,
	apps jobapplication.Store,
) *View {
	return &View{
		articles:    articles,
		requests:    requests,
		suggestions: suggestions,
		offers:      offers,
		matches:     matches,
		apps:        apps,
	}
}

// ArticleDetail assembles the nested article view. An unknown article id yields
// article.ErrNotFound so the handler can answer 404.
func (v *View) ArticleDetail(ctx context.Context, id int64) (ArticleDetail, error) {
	art, err := v.articles.GetByID(ctx, id)
	if err != nil {
		return ArticleDetail{}, err
	}

	reqs, err := v.requests.ListByArticle(ctx, id)
	if err != nil {
		return ArticleDetail{}, err
	}

	withSuggestions := make([]RequestWithSuggestions, 0, len(reqs))
	for _, req := range reqs {
		sugs, err := v.suggestions.ListByRequest(ctx, req.ID)
		if err != nil {
			return ArticleDetail{}, err
		}
		withSuggestions = append(withSuggestions, RequestWithSuggestions{Request: req, Suggestions: sugs})
	}
	return ArticleDetail{Article: art, Requests: withSuggestions}, nil
}

// IsNotFound reports whether err is an article-not-found error from the reader.
func IsNotFound(err error) bool {
	return errors.Is(err, article.ErrNotFound)
}

// ArticleHistory builds the history list: one ArticleSummary per article that
// has at least one Content Generation Request, most recently active first.
//
// The set of articles comes from the requests table (ListArticleIDs) rather
// than the articles table, so an article with no requests — never run through
// Nomi — never appears, and an article with several requests (including
// regenerations) still yields exactly one row. Each summary's counts are
// aggregated here, in the cross-module view layer, from the three modules'
// reader interfaces — exactly the read-aggregation placement the PRD mandates,
// rather than forcing one module to depend on another's internals.
func (v *View) ArticleHistory(ctx context.Context) ([]ArticleSummary, error) {
	ids, err := v.requests.ListArticleIDs(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]ArticleSummary, 0, len(ids))
	for _, id := range ids {
		art, err := v.articles.GetByID(ctx, id)
		if err != nil {
			// Nothing is ever deleted and requests reference articles via foreign
			// key, so an id surfaced by ListArticleIDs must resolve. If it ever
			// does not, fail loudly rather than silently dropping a row.
			return nil, err
		}

		reqs, err := v.requests.ListByArticle(ctx, id)
		if err != nil {
			return nil, err
		}

		summary := ArticleSummary{Article: art, RequestCount: len(reqs)}
		seenPlatforms := make(map[platform.Platform]struct{})
		for _, req := range reqs {
			for _, p := range req.Platforms {
				seenPlatforms[p] = struct{}{}
			}
			if req.CreatedAt.After(summary.LastActivityAt) {
				summary.LastActivityAt = req.CreatedAt
			}

			sugs, err := v.suggestions.ListByRequest(ctx, req.ID)
			if err != nil {
				return nil, err
			}
			for _, s := range sugs {
				summary.SuggestionTotal++
				switch s.Approval {
				case suggestion.Approved:
					summary.ApprovedCount++
				case suggestion.Rejected:
					summary.RejectedCount++
				default:
					summary.PendingCount++
				}
			}
		}
		summary.Platforms = distinctPlatformsOrdered(seenPlatforms)
		out = append(out, summary)
	}
	return out, nil
}

// ContentInbox builds the cross-Article worklist defined in CONTEXT.md: every
// Article that currently has at least one pending Post Suggestion, each
// carrying only its pending suggestions, ordered by most recent activity first.
//
// It reuses the same composition-of-readers shape as ArticleHistory — the same
// ListArticleIDs entry point, the same per-article fan-out over requests and
// suggestions — and applies the inbox's one defining filter: an article is kept
// only if at least one of its suggestions is still pending, and only those
// pending suggestions ride along. Because the filter is applied over a live
// read of the current approval state, a suggestion drops out of the inbox the
// moment it is approved or rejected (and re-enters if an edit resets it back to
// pending), with no caching to invalidate.
//
// Ordering is the history list's ordering (most recent Content Generation
// Request first), preserved through the filter, so the two cross-Article views
// agree on what "activity" means. An article whose only pending suggestions are
// on an older request still appears, ranked by its most recent request.
func (v *View) ContentInbox(ctx context.Context) ([]InboxArticle, error) {
	ids, err := v.requests.ListArticleIDs(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]InboxArticle, 0, len(ids))
	for _, id := range ids {
		art, err := v.articles.GetByID(ctx, id)
		if err != nil {
			// Same invariant as ArticleHistory: requests reference articles via
			// foreign key and nothing is ever deleted, so every id surfaced by
			// ListArticleIDs must resolve. Fail loudly rather than dropping a row.
			return nil, err
		}

		reqs, err := v.requests.ListByArticle(ctx, id)
		if err != nil {
			return nil, err
		}

		pending := make([]suggestion.Suggestion, 0)
		for _, req := range reqs {
			sugs, err := v.suggestions.ListByRequest(ctx, req.ID)
			if err != nil {
				return nil, err
			}
			for _, s := range sugs {
				if s.Approval == suggestion.Pending {
					pending = append(pending, s)
				}
			}
		}
		// An article with no pending work never appears in the inbox — not even
		// as a zero-count row. This is the inbox's defining scoping rule.
		if len(pending) == 0 {
			continue
		}
		out = append(out, InboxArticle{Article: art, Suggestions: pending})
	}
	return out, nil
}

// JobOfferHistory builds the Job Offer browse list (issue 007): every captured
// Job Offer, most recently captured first, each carrying a glance at its most
// recent Match — the top-fit (rank 1) Variant and its qualitative fit level —
// so the list gives a sense of fit at a glance without opening each offer.
//
// It is deliberately separate from the Job Application tracker (issue 008):
// per CONTEXT.md a Job Offer can exist, sit unreviewed, or be Matched several
// times without ever having a Job Application, so this view browses what's been
// captured regardless of commitment. That means every captured offer appears —
// offers with no Match yet are kept, clearly unmatched (Matched false), rather
// than dropped like the inbox drops articles with no pending work.
//
// The composition mirrors ArticleHistory: one ListAll over the offers (the
// index entry point, already ordered most-recent-captured-first), then a
// per-offer fan-out over the match store. The match store's ListByJobOffer is
// newest-Match-first with candidates in rank order, so the most recent Match's
// first candidate is that Match's best fit — the glance this view surfaces. A
// Match always has at least one candidate, so matches[0].Candidates[0] is safe
// once any Match exists; offers with none stay unmatched.
func (v *View) JobOfferHistory(ctx context.Context) ([]JobOfferSummary, error) {
	offers, err := v.offers.ListAll(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]JobOfferSummary, 0, len(offers))
	for _, o := range offers {
		summary := JobOfferSummary{Offer: o}

		matches, err := v.matches.ListByJobOffer(ctx, o.ID)
		if err != nil {
			return nil, err
		}
		if len(matches) > 0 {
			latest := matches[0]
			if len(latest.Candidates) > 0 {
				top := latest.Candidates[0] // rank order: index 0 is the #1 fit
				summary.Matched = true
				summary.TopVariant = top.Variant
				summary.TopFitLevel = top.FitLevel
				summary.MatchedAt = latest.Match.CreatedAt
			}
		}

		out = append(out, summary)
	}
	return out, nil
}

// JobApplications builds the Job Application tracker (issue 008): every Job
// Application, most recently active first, each paired with its parent Job
// Offer's identity (title/company) so the cross-offer worklist shows what each
// application targets at a glance and links into the application's detail view.
//
// It is the dual of JobOfferHistory over the same composition-of-readers seam:
// one ListAll over the application store (the index entry point, already
// ordered most-recent-activity-first by updated_at), then a per-application
// fan-out over the job-offer reader to attach the parent offer. The two views
// never import each other's module internals — jobapplication and joboffer are
// siblings, joined only here — exactly the placement CONTEXT.md's separate-
// records decision (ADR 0003) calls for.
//
// Per the issue's defining scoping rule, applications still at Drafted are
// included: they are real commitments being tracked (the user picked a Variant
// and started drafting), not filtered out like the Content Inbox drops articles
// with no pending work. Nothing is ever deleted and job_applications.job_offer_id
// is a foreign key into job_offers, so every application's parent offer must
// resolve; if one ever does not, the view fails loudly rather than silently
// dropping a row.
func (v *View) JobApplications(ctx context.Context) ([]JobApplicationSummary, error) {
	apps, err := v.apps.ListAll(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]JobApplicationSummary, 0, len(apps))
	for _, app := range apps {
		offer, err := v.offers.GetByID(ctx, app.JobOfferID)
		if err != nil {
			// job_applications.job_offer_id is a foreign key into job_offers and
			// nothing is ever deleted, so every application's offer must resolve.
			// Fail loudly rather than dropping a row — same invariant the other
			// cross-module joins rely on.
			return nil, err
		}
		out = append(out, JobApplicationSummary{Application: app, Offer: offer})
	}
	return out, nil
}

// distinctPlatformsOrdered returns the canonical-platform-ordered list of the
// platforms in seen. Unknown platforms cannot be stored (validated at request
// creation), so iterating platform.All() is sufficient and keeps the slice
// order stable and predictable for the UI.
func distinctPlatformsOrdered(seen map[platform.Platform]struct{}) []platform.Platform {
	out := make([]platform.Platform, 0, len(seen))
	for _, p := range platform.All() {
		if _, ok := seen[p]; ok {
			out = append(out, p)
		}
	}
	return out
}
