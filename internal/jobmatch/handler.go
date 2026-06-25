package jobmatch

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"nomi/internal/joboffer"
	"nomi/internal/shared/httpx"
)

// Handler exposes the job match service over HTTP: a create-match endpoint that
// runs one Match, and a list endpoint that returns every Match run for the
// offer, most recent first. Both are scoped under a single Job Offer.
type Handler struct {
	svc *Service
}

// NewHandler builds a handler over the given service.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Register mounts the handler's routes on the given mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/job-offers/{id}/matches", h.Create)
	mux.HandleFunc("GET /api/job-offers/{id}/matches", h.List)
}

// matchJSON is the wire shape for one Match, carrying its ranked Candidates
// nested. Shared by the create (single match) and list (array of matches)
// responses, and by the frontend's most-recent + older-matches rendering.
type matchJSON struct {
	ID         int64           `json:"id"`
	JobOfferID int64           `json:"jobOfferId"`
	Candidates []candidateJSON `json:"candidates"`
	CreatedAt  string          `json:"createdAt"`
}

// candidateJSON is the wire shape for one ranked Candidate: the Variant name,
// its qualitative fit level (never a numeric score), the rank within the Match,
// and the short rationale. The fitLevel string is exactly strong/moderate/weak.
type candidateJSON struct {
	ID        int64  `json:"id"`
	Rank      int    `json:"rank"`
	Variant   string `json:"variant"`
	FitLevel  string `json:"fitLevel"`
	Rationale string `json:"rationale"`
}

// Create handles POST /api/job-offers/{id}/matches. It takes no body — the
// Job Offer id in the path is the only input — runs a new Match, and returns
// the persisted Match with its ranked Candidates. An unknown Job Offer yields a
// clear 404; a non-positive or non-integer id yields a 400; any other failure
// (no eligible Variants, a model error, a malformed model result) surfaces as a
// 500 carrying the service's clear message. Nothing is written on any failure.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "job offer id must be a positive integer")
		return
	}

	result, err := h.svc.Match(r.Context(), id)
	if err != nil {
		if errors.Is(err, joboffer.ErrNotFound) {
			httpx.WriteError(w, http.StatusNotFound, fmt.Sprintf("job offer %d not found", id))
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toMatchJSON(result))
}

// List handles GET /api/job-offers/{id}/matches. It returns every Match run for
// the Job Offer, most recent first, each with its ranked Candidates nested — so
// the detail page renders the most recent Match prominently and keeps the older
// ones visible rather than discarding them. A non-positive or non-integer id
// yields a 400; an unknown Job Offer still returns 200 with an empty list (the
// read is over Matches, not the offer, and no Matches is a legitimate empty
// state, not a not-found one).
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "job offer id must be a positive integer")
		return
	}

	matches, err := h.svc.ListMatches(r.Context(), id)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]matchJSON, 0, len(matches))
	for _, m := range matches {
		out = append(out, toMatchJSON(m))
	}
	httpx.WriteJSON(w, http.StatusOK, listResponse{Matches: out})
}

// listResponse wraps the matches array so the JSON is an object with a
// "matches" key, never a bare array — matching the convention the other list
// endpoints (resume-variants, history) use.
type listResponse struct {
	Matches []matchJSON `json:"matches"`
}

// parseID parses a positive integer path id, returning ok=false on any parse
// failure or non-positive value.
func parseID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func toMatchJSON(m MatchWithCandidates) matchJSON {
	cands := make([]candidateJSON, 0, len(m.Candidates))
	for _, c := range m.Candidates {
		cands = append(cands, candidateJSON{
			ID:        c.ID,
			Rank:      c.Rank,
			Variant:   c.Variant,
			FitLevel:  string(c.FitLevel),
			Rationale: c.Rationale,
		})
	}
	return matchJSON{
		ID:         m.Match.ID,
		JobOfferID: m.Match.JobOfferID,
		Candidates: cands,
		CreatedAt:  formatTime(m.Match.CreatedAt),
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
