package generation

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"nomi/internal/article"
	"nomi/internal/shared/platform"
	"nomi/internal/suggestion"
)

// Service orchestrates a Content Generation Request end to end. It depends on
// the article module's Writer (new-article flow: upsert by URL) and Reader
// (regeneration flow: validate an existing article by ID), the suggestion
// module's Store, its own RequestStore, and an OllamaClient — all injected, so
// the orchestration is unit-testable with fakes.
type Service struct {
	requests RequestStore
	articles article.Writer // upsert by URL — new-article flow
	reader   article.Reader // lookup by ID — regeneration flow
	store    suggestion.Store
	ollama   OllamaClient
}

// NewService wires the service's collaborators.
func NewService(requests RequestStore, articles article.Writer, reader article.Reader, store suggestion.Store, ollama OllamaClient) *Service {
	return &Service{requests: requests, articles: articles, reader: reader, store: store, ollama: ollama}
}

// CreateForNewArticle runs the new-article flow: validate input, upsert the
// article (deduplicated by URL), then generate and persist the request and its
// suggestions via the shared core.
func (s *Service) CreateForNewArticle(ctx context.Context, in NewArticleInput) (Result, error) {
	platforms, err := validatePlatforms(in.Platforms)
	if err != nil {
		return Result{}, err
	}
	if in.ArticleURL == "" {
		return Result{}, errors.New("generation: article URL is required")
	}
	if in.ArticleContent == "" {
		return Result{}, errors.New("generation: article content is required")
	}

	art, err := s.articles.Upsert(ctx, article.UpsertInput{
		URL: in.ArticleURL, Title: in.ArticleTitle, Content: in.ArticleContent,
	})
	if err != nil {
		return Result{}, fmt.Errorf("generation: upsert article: %w", err)
	}

	req, all, err := s.generateAndPersist(ctx, art, platforms)
	if err != nil {
		return Result{}, err
	}
	return Result{ArticleID: art.ID, ArticleSource: art.Source, Request: req, Suggestions: all}, nil
}

// CreateForExistingArticle runs the regeneration flow: validate input, look the
// article up by ID (it must already exist — this flow never creates one), then
// generate and persist a new request and its suggestions via the shared core.
// The new request is an ordinary Content Generation Request whose suggestions
// sit alongside the article's earlier ones; nothing prior is touched. An
// unknown article ID yields article.ErrNotFound (wrapped) before any generation
// or persistence, so the caller can answer 404 and nothing is created.
func (s *Service) CreateForExistingArticle(ctx context.Context, in ExistingArticleInput) (Result, error) {
	platforms, err := validatePlatforms(in.Platforms)
	if err != nil {
		return Result{}, err
	}
	if in.ArticleID <= 0 {
		return Result{}, errors.New("generation: article id is required")
	}

	art, err := s.reader.GetByID(ctx, in.ArticleID)
	if err != nil {
		if errors.Is(err, article.ErrNotFound) {
			return Result{}, fmt.Errorf("generation: regenerate against article %d: %w", in.ArticleID, article.ErrNotFound)
		}
		return Result{}, fmt.Errorf("generation: look up article: %w", err)
	}

	req, all, err := s.generateAndPersist(ctx, art, platforms)
	if err != nil {
		return Result{}, err
	}
	return Result{ArticleID: art.ID, ArticleSource: art.Source, Request: req, Suggestions: all}, nil
}

// generateAndPersist is the platform-agnostic core shared by both creation
// flows. It calls the model for every requested platform and validates each
// result's count BEFORE any row is written, so the "no partial/malformed batch"
// guarantee holds for regeneration just as for a brand-new article: if any
// platform errors or returns the wrong candidate count, nothing is persisted —
// no request row, no suggestions.
func (s *Service) generateAndPersist(ctx context.Context, art article.Article, platforms []platform.Platform) (ContentGenerationRequest, []suggestion.Suggestion, error) {
	candidates := make(map[platform.Platform][]string, len(platforms))
	for _, p := range platforms {
		bodies, err := s.ollama.GenerateCandidates(ctx, p, art.URL, art.Content)
		if err != nil {
			return ContentGenerationRequest{}, nil, fmt.Errorf("generation: %s: %w", p, err)
		}
		if len(bodies) != ExpectedCandidatesPerPlatform {
			return ContentGenerationRequest{}, nil, fmt.Errorf(
				"generation: platform %s: model returned %d candidates, expected exactly %d",
				p, len(bodies), ExpectedCandidatesPerPlatform,
			)
		}
		candidates[p] = bodies
	}

	// All candidates validated — safe to persist.
	req, err := s.requests.Create(ctx, art.ID, platforms)
	if err != nil {
		return ContentGenerationRequest{}, nil, fmt.Errorf("generation: create request: %w", err)
	}

	all := make([]suggestion.Suggestion, 0, len(platforms)*ExpectedCandidatesPerPlatform)
	for _, p := range platforms {
		created, err := s.store.CreateMany(ctx, req.ID, p, candidates[p])
		if err != nil {
			return ContentGenerationRequest{}, nil, fmt.Errorf("generation: store %s suggestions: %w", p, err)
		}
		all = append(all, created...)
	}
	return req, all, nil
}

// validatePlatforms returns a deduplicated, validated platform list, or an error
// if the list is empty or contains an unknown platform. This is the platform
// validation acceptance criterion; the output order is made deterministic so
// downstream behaviour (request row, suggestion grouping) does not depend on
// the order the client sent.
func validatePlatforms(in []platform.Platform) ([]platform.Platform, error) {
	if len(in) == 0 {
		return nil, errors.New("generation: at least one platform is required")
	}
	seen := make(map[platform.Platform]bool, len(in))
	out := make([]platform.Platform, 0, len(in))
	for _, p := range in {
		if !p.Valid() {
			return nil, fmt.Errorf("generation: unknown platform %q", p)
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}
