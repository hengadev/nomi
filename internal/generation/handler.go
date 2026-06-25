package generation

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"nomi/internal/article"
	"nomi/internal/shared/httpx"
	"nomi/internal/shared/platform"
	"nomi/internal/suggestion"
)

// Handler exposes the generation service over HTTP. At this issue's scope it
// serves the create-request endpoint for the new-article flow.
type Handler struct {
	svc *Service
}

// NewHandler builds a handler over the given service.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Register mounts the handler's routes on the given mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/generation-requests", h.Create)
}

// createRequestBody is the JSON the create-request endpoint accepts. It serves
// both flows: a regeneration request carries articleId (and omits the article
// URL/content), while a new-article request carries articleUrl + articleContent
// (and omits articleId). articleId is a pointer so its presence — not just a
// non-zero value — is what selects the regeneration flow.
type createRequestBody struct {
	ArticleID      *int64   `json:"articleId,omitempty"`
	ArticleURL     string   `json:"articleUrl"`
	ArticleContent string   `json:"articleContent"`
	Platforms      []string `json:"platforms"`
}

// createResponse is the JSON returned on success: enough for the frontend to
// navigate to the article detail page and show what was just generated.
type createResponse struct {
	ArticleID   int64            `json:"articleId"`
	Source      string           `json:"source"`
	Request     requestJSON      `json:"request"`
	Suggestions []suggestionJSON `json:"suggestions"`
}

type requestJSON struct {
	ID        int64    `json:"id"`
	ArticleID int64    `json:"articleId"`
	Platforms []string `json:"platforms"`
	CreatedAt string   `json:"createdAt"`
}

type suggestionJSON struct {
	ID        int64  `json:"id"`
	RequestID int64  `json:"requestId"`
	Platform  string `json:"platform"`
	Body      string `json:"body"`
	Approval  string `json:"approval"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// Create handles POST /api/generation-requests for both flows. The request is
// a regeneration when it carries an articleId (pointing at an existing
// article); otherwise it is the new-article flow (URL + content). Both flows
// require a non-empty, valid platform list, parsed up front so the error is the
// same regardless of flow.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var body createRequestBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}

	platforms, err := parsePlatformsInput(body.Platforms)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	if body.ArticleID != nil {
		h.createForExistingArticle(w, r, *body.ArticleID, platforms)
		return
	}
	h.createForNewArticle(w, r, body, platforms)
}

// createForNewArticle handles the new-article flow: the article URL and content
// are required and the article is upserted (deduplicated by URL) by the service.
func (h *Handler) createForNewArticle(w http.ResponseWriter, r *http.Request, body createRequestBody, platforms []platform.Platform) {
	url := strings.TrimSpace(body.ArticleURL)
	if url == "" || strings.TrimSpace(body.ArticleContent) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "articleUrl and articleContent are required")
		return
	}

	result, err := h.svc.CreateForNewArticle(r.Context(), NewArticleInput{
		ArticleURL:     url,
		ArticleContent: body.ArticleContent,
		Platforms:      platforms,
	})
	if err != nil {
		// Input was already validated above, so a service error here is a
		// generation/upstream failure (model error, wrong candidate count, DB
		// failure) — surface its message clearly with a 500.
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}

	httpx.WriteJSON(w, http.StatusOK, toCreateResponse(result))
}

// createForExistingArticle handles the regeneration flow: the article must
// already exist. An unknown article id yields a clear 404 and creates nothing;
// any other service error (model error, wrong candidate count, DB failure) is a
// 500.
func (h *Handler) createForExistingArticle(w http.ResponseWriter, r *http.Request, articleID int64, platforms []platform.Platform) {
	if articleID <= 0 {
		httpx.WriteError(w, http.StatusBadRequest, "articleId must be a positive integer")
		return
	}

	result, err := h.svc.CreateForExistingArticle(r.Context(), ExistingArticleInput{
		ArticleID: articleID,
		Platforms: platforms,
	})
	if err != nil {
		if errors.Is(err, article.ErrNotFound) {
			httpx.WriteError(w, http.StatusNotFound, fmt.Sprintf("article %d not found", articleID))
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}

	httpx.WriteJSON(w, http.StatusOK, toCreateResponse(result))
}

// parsePlatformsInput converts the raw JSON platform list into validated
// platform values. An empty list or an unknown value yields a descriptive
// error; this is the single parse point shared by both creation flows.
func parsePlatformsInput(raw []string) ([]platform.Platform, error) {
	if len(raw) == 0 {
		return nil, errors.New("at least one platform is required")
	}
	out := make([]platform.Platform, 0, len(raw))
	for _, r := range raw {
		p, err := platform.Parse(strings.TrimSpace(r))
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func toCreateResponse(result Result) createResponse {
	return createResponse{
		ArticleID:   result.ArticleID,
		Source:      result.ArticleSource,
		Request:     toRequestJSON(result.Request),
		Suggestions: toSuggestionJSONs(result.Suggestions),
	}
}

func toRequestJSON(req ContentGenerationRequest) requestJSON {
	platforms := make([]string, len(req.Platforms))
	for i, p := range req.Platforms {
		platforms[i] = string(p)
	}
	return requestJSON{
		ID:        req.ID,
		ArticleID: req.ArticleID,
		Platforms: platforms,
		CreatedAt: formatTime(req.CreatedAt),
	}
}

func toSuggestionJSONs(in []suggestion.Suggestion) []suggestionJSON {
	out := make([]suggestionJSON, 0, len(in))
	for _, s := range in {
		out = append(out, suggestionJSON{
			ID:        s.ID,
			RequestID: s.RequestID,
			Platform:  string(s.Platform),
			Body:      s.Body,
			Approval:  string(s.Approval),
			CreatedAt: formatTime(s.CreatedAt),
			UpdatedAt: formatTime(s.UpdatedAt),
		})
	}
	return out
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
