// Package query builds the read models the frontend needs — views that span
// the article, generation, and suggestion modules.
//
// Per docs/prd/content-suggestion-capability.md, this aggregation lives outside
// any single module: it takes each module's reader interface as a parameter
// rather than forcing a dependency direction between modules that don't
// otherwise need one. So this package imports all three modules' exported
// reader interfaces, and none of those modules import each other.
package query

import (
	"context"
	"errors"
	"time"

	"nomi/internal/article"
	"nomi/internal/generation"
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

// View composes the three modules' readers into cross-module read models.
type View struct {
	articles    article.Reader
	requests    generation.RequestStore
	suggestions suggestion.Store
}

// New builds a View from each module's reader interface.
func New(articles article.Reader, requests generation.RequestStore, suggestions suggestion.Store) *View {
	return &View{articles: articles, requests: requests, suggestions: suggestions}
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
