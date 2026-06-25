// Package generation is the orchestrator for producing Post Suggestions.
//
// It owns Content Generation Request records and the Ollama adapter, and
// depends on the article module's Reader/Writer and the suggestion module's
// Store — never on their internals. The service (service.go) drives the
// end-to-end flow for one request; the Ollama HTTP adapter (ollama.go) is the
// one piece that actually talks to the self-hosted model.
//
// Both creation flows live here: the new-article flow (the user supplies a URL
// + article text + target platforms, the article is upserted/deduplicated by
// URL) and the regeneration flow (the user points at an already-known article
// by ID, optionally scoped to a subset of platforms). For each requested
// platform the model produces a fixed number of candidate suggestions that are
// persisted starting in the Pending approval state. Regeneration is not a
// distinct entity — it is an ordinary Content Generation Request that happens
// to reference an existing article; its suggestions join the article's prior
// ones, and nothing earlier is modified or deleted.
package generation

import (
	"context"
	"time"

	"nomi/internal/shared/platform"
	"nomi/internal/suggestion"
)

// ExpectedCandidatesPerPlatform is how many candidate Post Suggestions the model
// is asked (and required) to produce per platform per request. It is the single
// source of truth referenced by both the prompt-building and the schema-building
// in the Ollama adapter, and by the service's count validation — never a
// duplicated magic number.
const ExpectedCandidatesPerPlatform = 3

// ContentGenerationRequest is one manual action asking Nomi to produce Post
// Suggestions for one Article across one or more Social Platforms.
type ContentGenerationRequest struct {
	ID        int64
	ArticleID int64
	Platforms []platform.Platform
	CreatedAt time.Time
}

// NewArticleInput is the input shape for the new-article flow: the article is
// upserted (deduplicated by URL) as part of the request.
type NewArticleInput struct {
	ArticleURL     string
	ArticleTitle   string
	ArticleContent string
	Platforms      []platform.Platform
}

// ExistingArticleInput is the input shape for regeneration: a request against
// an Article that already exists, identified by ID, optionally scoped to a
// subset of platforms (e.g. regenerate just the X candidates, leave LinkedIn
// alone). The article is looked up, never created — requesting regeneration
// against an unknown ID yields article.ErrNotFound wrapped in the returned
// error, before any generation or persistence happens.
type ExistingArticleInput struct {
	ArticleID int64
	Platforms []platform.Platform
}

// Result is what CreateForNewArticle returns: the article that was upserted, the
// created request, and every suggestion generated for it.
type Result struct {
	ArticleID     int64
	ArticleSource string
	Request       ContentGenerationRequest
	Suggestions   []suggestion.Suggestion
}

// RequestStore is the persistence interface for Content Generation Request rows.
type RequestStore interface {
	// Create inserts a new request row for the given article with the given
	// target platforms (stored as a JSON array on the row).
	Create(ctx context.Context, articleID int64, platforms []platform.Platform) (ContentGenerationRequest, error)
	// ListByArticle returns every request for an article, oldest first.
	ListByArticle(ctx context.Context, articleID int64) ([]ContentGenerationRequest, error)
	// ListArticleIDs returns the distinct ids of Articles that have at least one
	// Content Generation Request, ordered by most recent activity first — the
	// article whose latest request is newest comes first. It is the entry point
	// the history view uses to enumerate every article the user has ever run
	// through Nomi, without duplicates (an article with several requests,
	// including regenerations, still appears once). Articles that have never had
	// a request are not returned, which is exactly the history page's scope.
	ListArticleIDs(ctx context.Context) ([]int64, error)
}

// OllamaClient produces candidate post bodies for one platform from one article.
// Implementations own prompt/schema building and the HTTP call; they return
// whatever the model produced. The service validates that the count matches
// ExpectedCandidatesPerPlatform.
type OllamaClient interface {
	GenerateCandidates(ctx context.Context, p platform.Platform, articleURL, articleContent string) ([]string, error)
}
