package jobapplication

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nomi/internal/joboffer"
	"nomi/internal/shared/httpx"
)

// Handler exposes the job application service over HTTP: a create-application
// endpoint scoped under a Job Offer, a get-application endpoint, and a
// cover-letter edit endpoint. Creating an application is the commitment step —
// it drafts the cover letter and builds the resume PDF in one call.
type Handler struct {
	svc *Service
}

// NewHandler builds a handler over the given service.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Register mounts the handler's routes on the given mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/job-offers/{id}/applications", h.Create)
	mux.HandleFunc("GET /api/job-applications/{id}", h.Get)
	mux.HandleFunc("PUT /api/job-applications/{id}/cover-letter", h.EditCoverLetter)
	mux.HandleFunc("PUT /api/job-applications/{id}/status", h.UpdateStatus)
}

// applicationJSON is the wire shape for one Job Application: its identity, the
// chosen Variant, the drafted Cover Letter text, the built resume PDF path, and
// the Status (which the frontend uses to decide whether the cover letter is
// editable — Drafted means editable). Shared by the create and get responses.
type applicationJSON struct {
	ID            int64  `json:"id"`
	JobOfferID    int64  `json:"jobOfferId"`
	Variant       string `json:"variant"`
	CoverLetter   string `json:"coverLetter"`
	ResumePDFPath string `json:"resumePdfPath"`
	Status        string `json:"status"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

// createBody is the JSON the create-application endpoint accepts: the chosen
// Variant name. It is the only input beyond the Job Offer id in the path —
// Match's fit level is deliberately not carried (fit never blocks creation).
type createBody struct {
	VariantName string `json:"variantName"`
}

// editBody is the JSON the cover-letter edit endpoint accepts: just the new
// cover letter text, stored verbatim.
type editBody struct {
	CoverLetter string `json:"coverLetter"`
}

// statusBody is the JSON the status endpoint accepts: just the next status to
// transition to. The value must be a known Status (ParseStatus) and a legal
// forward transition from the record's current status (the service enforces
// that; an illegal one yields a 409).
type statusBody struct {
	Status string `json:"status"`
}

// Create handles POST /api/job-offers/{id}/applications. It takes the chosen
// Variant name, drafts the cover letter, builds the resume PDF, and returns the
// persisted Job Application. An unknown Job Offer yields a clear 404; a
// non-positive/non-integer id, a missing variant name, an unknown Variant, or a
// draft (excluded) Variant each yield a 400 (the variant is not a valid,
// buildable choice); any other failure (model error, build failure, DB failure)
// surfaces as a 500 carrying the service's clear message. Nothing is written on
// any failure.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "job offer id must be a positive integer")
		return
	}

	var body createBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}
	if strings.TrimSpace(body.VariantName) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "variantName is required")
		return
	}

	ja, err := h.svc.Create(r.Context(), id, body.VariantName)
	if err != nil {
		switch {
		case errors.Is(err, joboffer.ErrNotFound):
			httpx.WriteError(w, http.StatusNotFound, fmt.Sprintf("job offer %d not found", id))
		case errors.Is(err, ErrUnknownVariant), errors.Is(err, ErrVariantExcluded):
			httpx.WriteError(w, http.StatusBadRequest, err.Error())
		default:
			httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toApplicationJSON(ja))
}

// Get handles GET /api/job-applications/{id}. It returns the one Job
// Application, including its Cover Letter text and the resume PDF path. A
// non-positive/non-integer id yields a 400; an unknown id yields a 404.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "job application id must be a positive integer")
		return
	}

	ja, err := h.svc.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.WriteError(w, http.StatusNotFound, fmt.Sprintf("job application %d not found", id))
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toApplicationJSON(ja))
}

// EditCoverLetter handles PUT /api/job-applications/{id}/cover-letter. It
// overwrites the cover letter text in place (same overwrite semantics as a Post
// Suggestion's body edit) while the Job Application is Drafted. A non-positive/
// non-integer id or an empty/whitespace body yields a 400; an unknown id yields
// a 404; an edit against a record whose status has left Drafted yields a 409
// (the edit conflicts with the locked state) and changes nothing.
func (h *Handler) EditCoverLetter(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "job application id must be a positive integer")
		return
	}

	var body editBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}
	if strings.TrimSpace(body.CoverLetter) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "coverLetter is required")
		return
	}

	ja, err := h.svc.EditCoverLetter(r.Context(), id, body.CoverLetter)
	if err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			httpx.WriteError(w, http.StatusNotFound, fmt.Sprintf("job application %d not found", id))
		case errors.Is(err, ErrCoverLetterLocked):
			httpx.WriteError(w, http.StatusConflict, err.Error())
		default:
			httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toApplicationJSON(ja))
}

// UpdateStatus handles PUT /api/job-applications/{id}/status. It validates and
// applies one forward status transition. A non-positive/non-integer id yields a
// 400; a missing or unrecognized status string yields a 400; an unknown
// application id yields a 404; an illegal transition (a skip, a backward move,
// or a move out of a terminal status) yields a 409 and changes nothing.
func (h *Handler) UpdateStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "job application id must be a positive integer")
		return
	}

	var body statusBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}
	status, err := ParseStatus(strings.TrimSpace(body.Status))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	ja, err := h.svc.UpdateStatus(r.Context(), id, status)
	if err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			httpx.WriteError(w, http.StatusNotFound, fmt.Sprintf("job application %d not found", id))
		case errors.Is(err, ErrInvalidTransition):
			httpx.WriteError(w, http.StatusConflict, err.Error())
		default:
			httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toApplicationJSON(ja))
}

// parseID parses a positive integer path id, returning ok=false on any parse
// failure or non-positive value. Mirrors the helper the other handlers carry.
func parseID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func toApplicationJSON(ja JobApplication) applicationJSON {
	return applicationJSON{
		ID:            ja.ID,
		JobOfferID:    ja.JobOfferID,
		Variant:       ja.Variant,
		CoverLetter:   ja.CoverLetter,
		ResumePDFPath: ja.ResumePDFPath,
		Status:        string(ja.Status),
		CreatedAt:     formatTime(ja.CreatedAt),
		UpdatedAt:     formatTime(ja.UpdatedAt),
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
