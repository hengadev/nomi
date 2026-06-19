package suggestion

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nomi/internal/shared/httpx"
)

// Handler exposes the suggestion module's write operations over HTTP. It
// serves the edit-text endpoint (PUT /api/suggestions/{id}/text), which
// overwrites a Post Suggestion's body and forces its approval back to pending
// in one operation, and the approval endpoint (PUT
// /api/suggestions/{id}/approval), which records the user's review decision on
// a single suggestion without touching its body or its siblings.
type Handler struct {
	store Store
}

// NewHandler builds a handler over the given Store.
func NewHandler(store Store) *Handler { return &Handler{store: store} }

// Register mounts the handler's routes on the given mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/suggestions/{id}/text", h.UpdateText)
	mux.HandleFunc("PUT /api/suggestions/{id}/approval", h.SetApproval)
}

// updateTextBody is the JSON the edit-text endpoint accepts: just the new body.
type updateTextBody struct {
	Body string `json:"body"`
}

// setApprovalBody is the JSON the approval endpoint accepts: just the new
// approval value (pending | approved | rejected).
type setApprovalBody struct {
	Approval string `json:"approval"`
}

// suggestionJSON is the wire shape for a single Post Suggestion, matching the
// shapes the generation and query handlers already emit.
type suggestionJSON struct {
	ID        int64  `json:"id"`
	RequestID int64  `json:"requestId"`
	Platform  string `json:"platform"`
	Body      string `json:"body"`
	Approval  string `json:"approval"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// UpdateText handles PUT /api/suggestions/{id}/text. It overwrites the body and
// forces approval back to pending, returning the updated suggestion. The body is
// stored verbatim (whitespace preserved); only an all-whitespace body is
// rejected, since that is not a meaningful edit.
func (h *Handler) UpdateText(w http.ResponseWriter, r *http.Request) {
	idRaw := r.PathValue("id")
	id, err := strconv.ParseInt(idRaw, 10, 64)
	if err != nil || id <= 0 {
		httpx.WriteError(w, http.StatusBadRequest, "suggestion id must be a positive integer")
		return
	}

	var body updateTextBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}
	if strings.TrimSpace(body.Body) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "body is required")
		return
	}

	updated, err := h.store.UpdateText(r.Context(), id, body.Body)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.WriteError(w, http.StatusNotFound, "suggestion not found")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toSuggestionJSON(updated))
}

// SetApproval handles PUT /api/suggestions/{id}/approval. It records the user's
// review decision on a single suggestion — touching only that suggestion and
// only its approval column (never the body). Approval is independent per
// suggestion, so approving/rejecting one never affects its siblings. The
// returned suggestion reflects the new state, with its body unchanged.
func (h *Handler) SetApproval(w http.ResponseWriter, r *http.Request) {
	idRaw := r.PathValue("id")
	id, err := strconv.ParseInt(idRaw, 10, 64)
	if err != nil || id <= 0 {
		httpx.WriteError(w, http.StatusBadRequest, "suggestion id must be a positive integer")
		return
	}

	var body setApprovalBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}
	approval, err := ParseApproval(strings.TrimSpace(body.Approval))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	updated, err := h.store.SetApproval(r.Context(), id, approval)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.WriteError(w, http.StatusNotFound, "suggestion not found")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toSuggestionJSON(updated))
}

func toSuggestionJSON(s Suggestion) suggestionJSON {
	return suggestionJSON{
		ID:        s.ID,
		RequestID: s.RequestID,
		Platform:  string(s.Platform),
		Body:      s.Body,
		Approval:  string(s.Approval),
		CreatedAt: formatTime(s.CreatedAt),
		UpdatedAt: formatTime(s.UpdatedAt),
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
