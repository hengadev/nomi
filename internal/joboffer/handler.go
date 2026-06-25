package joboffer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nomi/internal/shared/httpx"
)

// Handler exposes the job offer service over HTTP: a create endpoint that runs
// Capture, and a detail endpoint that returns one Job Offer.
type Handler struct {
	svc *Service
}

// NewHandler builds a handler over the given service.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Register mounts the handler's routes on the given mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/job-offers", h.Create)
	mux.HandleFunc("GET /api/job-offers/{id}", h.Get)
}

// createRequestBody is the JSON the create endpoint accepts: just the source
// URL. The service is responsible for turning the URL into the stored fields —
// the user supplies nothing else.
type createRequestBody struct {
	URL string `json:"url"`
}

// jobOfferJSON is the wire shape for a Job Offer, shared by the create and
// detail responses. Empty captured fields serialize as "" (they are never
// omitted), so a not-yet-fully-captured offer is still a stable shape the
// frontend can render without null checks.
type jobOfferJSON struct {
	ID          int64  `json:"id"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Company     string `json:"company"`
	Location    string `json:"location"`
	Description string `json:"description"`
	CreatedAt   string `json:"createdAt"`
}

// Create handles POST /api/job-offers. It takes a source URL, runs Capture, and
// returns the captured (or reused) Job Offer. A capture failure — including the
// default "BrightData is not configured" stub — surfaces as a 500 carrying the
// adapter's clear message; a missing or empty URL is a 400. Nothing is written
// on any failure (the service never reaches the store on a capture error).
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var body createRequestBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}

	url := strings.TrimSpace(body.URL)
	if url == "" {
		httpx.WriteError(w, http.StatusBadRequest, "url is required")
		return
	}

	offer, err := h.svc.Capture(r.Context(), url)
	if err != nil {
		// Input was validated above; a service error here is a capture failure
		// (BrightData not configured, or an upstream error). Surface its message
		// clearly with a 500 — the same convention the generation handler uses
		// for upstream model failures.
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}

	httpx.WriteJSON(w, http.StatusOK, toJobOfferJSON(offer))
}

// Get handles GET /api/job-offers/{id}. An unknown id yields a clear 404; a
// non-positive or non-integer id yields a 400.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "job offer id must be a positive integer")
		return
	}

	offer, err := h.svc.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.WriteError(w, http.StatusNotFound, fmt.Sprintf("job offer %d not found", id))
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toJobOfferJSON(offer))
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

func toJobOfferJSON(o JobOffer) jobOfferJSON {
	return jobOfferJSON{
		ID:          o.ID,
		URL:         o.URL,
		Title:       o.Title,
		Company:     o.Company,
		Location:    o.Location,
		Description: o.Description,
		CreatedAt:   formatTime(o.CreatedAt),
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
