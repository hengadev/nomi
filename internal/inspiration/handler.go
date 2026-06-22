package inspiration

import (
	"net/http"

	"nomi/internal/shared/httpx"
)

// Handler exposes the Content Suggestion service over HTTP. It serves the
// generate-batch endpoint, which produces a fresh, disposable batch of Content
// Suggestions and persists nothing.
type Handler struct {
	svc *Service
}

// NewHandler builds a handler over the given service.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Register mounts the handler's routes on the given mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/content-suggestions", h.Generate)
}

// generateResponse is the JSON returned on success: a list of Content
// Suggestions, each carrying its text and its Type discriminant (topic | hook |
// angle | question). The type is what the /ideas page groups its four columns
// on; the frontend renders an empty-state line for any type with no ideas in
// the current batch, so the four-column structure stays stable across
// regenerations even when a type happens to be absent this round.
type generateResponse struct {
	Suggestions []Suggestion `json:"suggestions"`
}

// Generate handles POST /api/content-suggestions. The request carries no input
// (Content Suggestions are pre-writing inspiration with no Article to derive
// from); the body, if present, is ignored. The endpoint persists nothing — it
// returns the batch and forgets it. Any failure (Ollama unreachable, malformed
// model output, wrong count, duplicates) is surfaced as a clear 500 error so
// the frontend can leave the previous batch visible rather than blanking the
// page.
func (h *Handler) Generate(w http.ResponseWriter, r *http.Request) {
	suggestions, err := h.svc.Generate(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, generateResponse{Suggestions: suggestions})
}
