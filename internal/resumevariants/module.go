package resumevariants

// Module wires the read-only resume-variants service and the resume Builder,
// and exposes the collaborators the API composition root (main) needs. There
// is no repository and no database: this module parses sibling-project files
// on demand and persists nothing (issue 001). It is infrastructure consumed by
// Job Offer Match (issue 004, via Reader) and Job Application creation (issue
// 005, via Builder); its only own surface is a small read endpoint so it can
// be verified against a real checkout rather than only with fixtures.
type Module struct {
	service *Service
	builder *MakeBuilder
}

// New constructs the module from the resume-variants checkout root and the
// language subfolder to read role files from (and whose make target the Builder
// compiles). The same root backs both the Reader (role + project Metadata
// Headers) and the Builder (`make <lang>_<variant>`).
func New(root, lang string) *Module {
	return &Module{service: NewServiceLang(root, lang), builder: NewMakeBuilder(root, lang)}
}

// Service returns the read service used by the resume-variants HTTP handler.
func (m *Module) Service() *Service { return m.service }

// Reader returns the read interface Job Offer Match (issue 004) and Job
// Application creation (issue 005) depend on, so those modules program against
// the contract rather than the concrete filesystem-walking Service.
func (m *Module) Reader() Reader { return m.service }

// Builder returns the compile interface Job Application creation (issue 005)
// depends on to build the chosen Variant's resume PDF via the make target the
// Makefile defines for it (`make <lang>_<variant>`), so the jobapplication
// module programs against the contract rather than the concrete shell-out
// MakeBuilder.
func (m *Module) Builder() Builder { return m.builder }
