package resumevariants

import (
	"net/http"

	"nomi/internal/shared/httpx"
)

// Handler exposes the read-only resume-variants service over HTTP. It serves
// the list endpoint, which re-parses the configured checkout on every request
// and persists nothing.
type Handler struct {
	svc *Service
}

// NewHandler builds a handler over the given service.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Register mounts the handler's routes on the given mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/resume-variants", h.List)
}

// listResponse is the JSON returned on success: every buildable role Variant
// from the configured resume-variants checkout, each carrying its name, its
// constituent Projects' parsed metadata, and the computed exclusion flag
// (Variant.MarshalJSON).
type listResponse struct {
	Variants []Variant `json:"variants"`
}

// List handles GET /api/resume-variants. It takes no input. A missing checkout,
// a missing resume/Makefile (or ROLES), a role listed in ROLES whose file is
// missing, a \input to a missing project, or any malformed project file each
// surfaces as a 500 with a clear message — the endpoint never returns a silently
// partial list (issue 001). On success it returns the full list, which is how
// the module is verified against a real resume-variants checkout rather than
// only fixtures.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	variants, err := h.svc.ListVariants(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, listResponse{Variants: variants})
}
