package inspiration

// Module wires the Content Suggestion service with its Ollama adapter, and
// exposes the collaborator the API composition root (main) needs. Unlike
// internal/generation there is no repository and no database: Content
// Suggestions are not persisted, so the module owns only the adapter and the
// service.
type Module struct {
	service *Service
}

// New constructs the inspiration module from the Ollama host and model. It
// builds the HTTP adapter and the service that validates the model's output.
func New(host, model string) *Module {
	ollama := NewHTTPClient(host, model)
	return &Module{service: NewService(ollama)}
}

// Service returns the orchestrator used by the Content Suggestion HTTP handler.
func (m *Module) Service() *Service { return m.service }
