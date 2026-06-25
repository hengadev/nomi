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
	// The Content Inbox is a top-level cross-Article view (a worklist over
	// pending Post Suggestions, not an article-scoped resource), so it lives at
	// /api/inbox alongside the /api/articles collection rather than nested under
	// /api/articles/{id}. It mirrors the frontend's permanent /inbox route.
	mux.HandleFunc("GET /api/inbox", h.ContentInbox)
	// The Job Offer collection (issue 007) lives on this cross-module view rather
	// than on the joboffer handler: each row joins a Job Offer to its most recent
	// Match (a jobmatch concern), exactly as GET /api/articles joins articles to
	// their requests. The per-offer detail route GET /api/job-offers/{id}
	// (issue 002) stays on the joboffer handler; only the collection is here. The
	// method-scoped pattern is disjoint from that detail route and from the
	// joboffer handler's POST /api/job-offers, so all three coexist on one mux.
	mux.HandleFunc("GET /api/job-offers", h.JobOffers)
	// The Job Application tracker collection (issue 008) likewise lives here:
	// each row pairs a Job Application with its parent Job Offer's identity (a
	// joboffer concern). The per-application detail route GET
	// /api/job-applications/{id} (issues 005/006) stays on the jobapplication
	// handler; only the collection is here. The method-scoped pattern is disjoint
	// from that detail route and from the jobapplication handler's
	// PUT routes, so they coexist on one mux — exactly as GET /api/job-offers
	// coexists with GET /api/job-offers/{id}.
	mux.HandleFunc("GET /api/job-applications", h.JobApplications)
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
	Source    string `json:"source"`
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

// inboxJSON is the shape returned by GET /api/inbox: the Content Inbox — every
// article that currently has at least one pending Post Suggestion, each
// carrying only its pending suggestions. Unlike the history list, suggestion
// bodies ARE included (truncated client-side), because the inbox's whole point
// is to surface what still needs review without a click into each article.
type inboxJSON struct {
	Articles []inboxArticleJSON `json:"articles"`
}

// inboxArticleJSON is one card of the inbox: an article plus its pending
// suggestions. Only pending suggestions are nested (approved/rejected are
// omitted), and pendingCount mirrors len(suggestions) so the UI can render the
// badge without recounting.
type inboxArticleJSON struct {
	ID           int64            `json:"id"`
	URL          string           `json:"url"`
	Title        string           `json:"title"`
	Source       string           `json:"source"`
	CreatedAt    string           `json:"createdAt"`
	PendingCount int              `json:"pendingCount"`
	Suggestions  []suggestionJSON `json:"suggestions"`
}

// articleSummaryJSON is one row of the history list. It carries the article's
// identity and an aggregated summary (request/suggestion/approval counts, the
// distinct platforms targeted, and the most recent activity timestamp) — enough
// for the list to be meaningful and to link into the detail view.
type articleSummaryJSON struct {
	ID              int64    `json:"id"`
	URL             string   `json:"url"`
	Title           string   `json:"title"`
	Source          string   `json:"source"`
	CreatedAt       string   `json:"createdAt"`
	RequestCount    int      `json:"requestCount"`
	SuggestionTotal int      `json:"suggestionTotal"`
	ApprovedCount   int      `json:"approvedCount"`
	RejectedCount   int      `json:"rejectedCount"`
	PendingCount    int      `json:"pendingCount"`
	Platforms       []string `json:"platforms"`
	LastActivityAt  string   `json:"lastActivityAt"`
}

// jobOfferListJSON is the shape returned by GET /api/job-offers: every captured
// Job Offer, most recently captured first, each with a glance at its most
// recent Match. Like the article history list, captured bodies (the
// description) are omitted — the list is an index into the per-offer detail
// page, which is where the heavy text lives.
type jobOfferListJSON struct {
	JobOffers []jobOfferSummaryJSON `json:"jobOffers"`
}

// jobOfferSummaryJSON is one row of the Job Offer browse list. The captured
// identity fields always serialize (even when empty, as a stable shape); the
// match-glance fields are omitted unless a Match has been run, so an unmatched
// offer is exactly `{..., "matched": false}` — clearly distinguishable from a
// matched one rather than silently dropping the row.
type jobOfferSummaryJSON struct {
	ID          int64  `json:"id"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Company     string `json:"company"`
	Location    string `json:"location"`
	CreatedAt   string `json:"createdAt"`
	Matched     bool   `json:"matched"`
	TopVariant  string `json:"topVariant,omitempty"`
	TopFitLevel string `json:"topFitLevel,omitempty"`
	MatchedAt   string `json:"matchedAt,omitempty"`
}

// jobApplicationListJSON is the shape returned by GET /api/job-applications:
// every Job Application, most recently active first, each paired with its
// parent Job Offer's identity. Like the other list responses, the heavy text
// (the cover letter, the offer description) is omitted — the tracker is an
// index into the per-application detail view, which is where that text lives.
type jobApplicationListJSON struct {
	Applications []jobApplicationSummaryJSON `json:"applications"`
}

// jobApplicationSummaryJSON is one row of the Job Application tracker. The
// application's identity and progress (id, variant, status, timestamps) always
// serialize, plus the parent Job Offer's title/company so the row shows what
// role and company it targets without a click. The id is the link target into
// the application's detail view; jobOfferId supports a cross-link back to the
// Job Offer. Every field always serializes (no omitempty) so a stable shape the
// frontend can render without null checks — mirroring jobOfferJSON's choice.
type jobApplicationSummaryJSON struct {
	ID         int64  `json:"id"`
	JobOfferID int64  `json:"jobOfferId"`
	Variant    string `json:"variant"`
	Status     string `json:"status"`
	Title      string `json:"title"`
	Company    string `json:"company"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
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

// ContentInbox handles GET /api/inbox. It returns the Content Inbox — every
// article that currently has at least one pending Post Suggestion, each with
// only its pending suggestions nested, ordered by most recent activity first.
// An article with no pending work is absent entirely (not a zero-count row),
// so approving the last pending suggestion on an article drops it from the
// inbox on the next read. The read is live, so the inbox reflects the current
// approval state without a server restart. An empty inbox yields
// {"articles": []}.
func (h *Handler) ContentInbox(w http.ResponseWriter, r *http.Request) {
	inbox, err := h.view.ContentInbox(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, inboxJSON{Articles: toInboxJSONs(inbox)})
}

// JobOffers handles GET /api/job-offers. It returns every captured Job Offer,
// most recently captured first, each carrying a glance at its most recent Match
// (the top-fit Variant's qualitative fit level) when one has been run. Offers
// with no Match yet still appear with matched=false — the list browses what's
// been captured regardless of whether it has been Matched or pursued. The read
// is live, so newly captured offers and fresh Matches show up without a server
// restart. An empty list yields {"jobOffers": []}.
func (h *Handler) JobOffers(w http.ResponseWriter, r *http.Request) {
	summaries, err := h.view.JobOfferHistory(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, jobOfferListJSON{JobOffers: toJobOfferSummaryJSONs(summaries)})
}

// JobApplications handles GET /api/job-applications. It returns every Job
// Application, most recently active first, each carrying its parent Job Offer's
// identity (title/company), the chosen Variant, and the current Status — the
// cross-offer worklist the tracker renders. Applications still at Drafted are
// included; they are real commitments being tracked. The read is live, so newly
// created applications and status changes show up without a server restart. An
// empty list yields {"applications": []}.
func (h *Handler) JobApplications(w http.ResponseWriter, r *http.Request) {
	summaries, err := h.view.JobApplications(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, jobApplicationListJSON{Applications: toJobApplicationSummaryJSONs(summaries)})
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
			Source:    d.Article.Source,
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
			Source:          s.Article.Source,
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

func toInboxJSONs(in []InboxArticle) []inboxArticleJSON {
	out := make([]inboxArticleJSON, 0, len(in))
	for _, a := range in {
		out = append(out, inboxArticleJSON{
			ID:           a.Article.ID,
			URL:          a.Article.URL,
			Title:        a.Article.Title,
			Source:       a.Article.Source,
			CreatedAt:    formatTime(a.Article.CreatedAt),
			PendingCount: len(a.Suggestions),
			Suggestions:  toSuggestionJSONs(a.Suggestions),
		})
	}
	return out
}

func toJobOfferSummaryJSONs(in []JobOfferSummary) []jobOfferSummaryJSON {
	out := make([]jobOfferSummaryJSON, 0, len(in))
	for _, s := range in {
		row := jobOfferSummaryJSON{
			ID:        s.Offer.ID,
			URL:       s.Offer.URL,
			Title:     s.Offer.Title,
			Company:   s.Offer.Company,
			Location:  s.Offer.Location,
			CreatedAt: formatTime(s.Offer.CreatedAt),
			Matched:   s.Matched,
		}
		if s.Matched {
			row.TopVariant = s.TopVariant
			row.TopFitLevel = string(s.TopFitLevel)
			row.MatchedAt = formatTime(s.MatchedAt)
		}
		out = append(out, row)
	}
	return out
}

func toJobApplicationSummaryJSONs(in []JobApplicationSummary) []jobApplicationSummaryJSON {
	out := make([]jobApplicationSummaryJSON, 0, len(in))
	for _, s := range in {
		out = append(out, jobApplicationSummaryJSON{
			ID:         s.Application.ID,
			JobOfferID: s.Application.JobOfferID,
			Variant:    s.Application.Variant,
			Status:     string(s.Application.Status),
			Title:      s.Offer.Title,
			Company:    s.Offer.Company,
			CreatedAt:  formatTime(s.Application.CreatedAt),
			UpdatedAt:  formatTime(s.Application.UpdatedAt),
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
