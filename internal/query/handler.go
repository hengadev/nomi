package query

import (
	"net/http"
	"strconv"
	"time"

	"nomi/internal/shared/httpx"
	"nomi/internal/shared/platform"
	"nomi/internal/suggestion"
)

// Handler exposes the cross-module read views over HTTP.
type Handler struct {
	view *View
}

// NewHandler builds a handler over the given view.
func NewHandler(view *View) *Handler { return &Handler{view: view} }

// Register mounts the handler's routes on the given mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/articles", h.ArticleHistory)
	mux.HandleFunc("GET /api/articles/{id}", h.ArticleDetail)
}

// articleDetailJSON is the nested JSON shape returned by GET /api/articles/{id}:
// the article plus its requests, each with nested suggestions.
type articleDetailJSON struct {
	Article  articleJSON           `json:"article"`
	Requests []requestWithSuggJSON `json:"requests"`
}

type articleJSON struct {
	ID        int64  `json:"id"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	CreatedAt string `json:"createdAt"`
}

type requestWithSuggJSON struct {
	ID          int64            `json:"id"`
	ArticleID   int64            `json:"articleId"`
	Platforms   []string         `json:"platforms"`
	CreatedAt   string           `json:"createdAt"`
	Suggestions []suggestionJSON `json:"suggestions"`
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

// articleListJSON is the shape returned by GET /api/articles: the history list
// of every article that has had at least one Content Generation Request, each
// summarized. Content bodies are deliberately omitted — the list is an index;
// the heavy text lives on the detail view it links into.
type articleListJSON struct {
	Articles []articleSummaryJSON `json:"articles"`
}

// articleSummaryJSON is one row of the history list. It carries the article's
// identity and an aggregated summary (request/suggestion/approval counts, the
// distinct platforms targeted, and the most recent activity timestamp) — enough
// for the list to be meaningful and to link into the detail view.
type articleSummaryJSON struct {
	ID              int64    `json:"id"`
	URL             string   `json:"url"`
	Title           string   `json:"title"`
	CreatedAt       string   `json:"createdAt"`
	RequestCount    int      `json:"requestCount"`
	SuggestionTotal int      `json:"suggestionTotal"`
	ApprovedCount   int      `json:"approvedCount"`
	RejectedCount   int      `json:"rejectedCount"`
	PendingCount    int      `json:"pendingCount"`
	Platforms       []string `json:"platforms"`
	LastActivityAt  string   `json:"lastActivityAt"`
}

// ArticleHistory handles GET /api/articles. It returns every article that has
// had at least one Content Generation Request, each summarized and ordered by
// most recent activity first. The read is live — every request queries the
// current state of the database — so newly created articles and requests show
// up without a server restart. An empty history yields {"articles": []}.
func (h *Handler) ArticleHistory(w http.ResponseWriter, r *http.Request) {
	summaries, err := h.view.ArticleHistory(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, articleListJSON{Articles: toSummaryJSONs(summaries)})
}

// ArticleDetail handles GET /api/articles/{id}.
func (h *Handler) ArticleDetail(w http.ResponseWriter, r *http.Request) {
	idRaw := r.PathValue("id")
	id, err := strconv.ParseInt(idRaw, 10, 64)
	if err != nil || id <= 0 {
		httpx.WriteError(w, http.StatusBadRequest, "article id must be a positive integer")
		return
	}

	detail, err := h.view.ArticleDetail(r.Context(), id)
	if err != nil {
		if IsNotFound(err) {
			httpx.WriteError(w, http.StatusNotFound, "article not found")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toDetailJSON(detail))
}

func toDetailJSON(d ArticleDetail) articleDetailJSON {
	reqs := make([]requestWithSuggJSON, 0, len(d.Requests))
	for _, rw := range d.Requests {
		reqs = append(reqs, requestWithSuggJSON{
			ID:          rw.Request.ID,
			ArticleID:   rw.Request.ArticleID,
			Platforms:   platformsToStrings(rw.Request.Platforms),
			CreatedAt:   formatTime(rw.Request.CreatedAt),
			Suggestions: toSuggestionJSONs(rw.Suggestions),
		})
	}
	return articleDetailJSON{
		Article: articleJSON{
			ID:        d.Article.ID,
			URL:       d.Article.URL,
			Title:     d.Article.Title,
			Content:   d.Article.Content,
			CreatedAt: formatTime(d.Article.CreatedAt),
		},
		Requests: reqs,
	}
}

func toSummaryJSONs(in []ArticleSummary) []articleSummaryJSON {
	out := make([]articleSummaryJSON, 0, len(in))
	for _, s := range in {
		out = append(out, articleSummaryJSON{
			ID:              s.Article.ID,
			URL:             s.Article.URL,
			Title:           s.Article.Title,
			CreatedAt:       formatTime(s.Article.CreatedAt),
			RequestCount:    s.RequestCount,
			SuggestionTotal: s.SuggestionTotal,
			ApprovedCount:   s.ApprovedCount,
			RejectedCount:   s.RejectedCount,
			PendingCount:    s.PendingCount,
			Platforms:       platformsToStrings(s.Platforms),
			LastActivityAt:  formatTime(s.LastActivityAt),
		})
	}
	return out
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

func platformsToStrings(ps []platform.Platform) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	return out
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
