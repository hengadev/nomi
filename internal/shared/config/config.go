package config

import (
	"fmt"
	"os"
)

// Config holds everything the API process needs to start. Every field has a
// sensible local default so that `go run ./cmd/api` works with no environment
// set at all; real deployments override via environment variables.
type Config struct {
	// DBPath is the filesystem path to the SQLite database file. The file (and
	// its parent directory) are created on startup if they do not yet exist.
	DBPath string

	// ServerAddr is the host:port the HTTP server listens on.
	ServerAddr string

	// OllamaHost is the base URL of the self-hosted Ollama instance used for
	// generation. Wired through here during scaffolding; the generation module
	// consumes it in a later issue.
	OllamaHost string

	// OllamaModel is the model identifier to request from Ollama.
	OllamaModel string

	// ResumeVariantsPath is the filesystem path to the sibling resume-variants
	// checkout root (the directory containing resume/). Nomi reads role + project
	// Metadata Headers straight off this path (resume/Makefile's ROLES, the
	// role .tex files, and the project headers they \input) — it is the single
	// cross-project coupling point agreed in CONTEXT.md's Job Application
	// section, so nothing else in Nomi touches this path directly. Same pattern
	// as OllamaHost: an env var with a sensible local default pointing at the
	// sibling checkout.
	ResumeVariantsPath string

	// ResumeVariantsLang is the language subfolder (en, fr, ...) Nomi reads
	// role files from (resume/<lang>/gary_henry_<role>_resume.tex). resume-
	// variants files each role and project once per language; a role file's
	// \input paths carry their own language, so reading one role-file subfolder
	// yields exactly one complete record per Variant with no duplicates and no
	// half-translated headers. English by default.
	ResumeVariantsLang string
}

// Load reads configuration from the environment, applying local defaults for
// anything that is unset. It does not return an error today — every field has
// a default — but returns one to keep the signature stable as validation is
// added in later issues.
func Load() (Config, error) {
	cfg := Config{
		DBPath:             getenv("NOMI_DB_PATH", "./data/nomi.db"),
		ServerAddr:         getenv("NOMI_SERVER_ADDR", ":8080"),
		OllamaHost:         getenv("NOMI_OLLAMA_HOST", "http://localhost:11434"),
		OllamaModel:        getenv("NOMI_OLLAMA_MODEL", "qwen2.5:3b"),
		ResumeVariantsPath: getenv("NOMI_RESUME_VARIANTS_PATH", "../resume-variants"),
		ResumeVariantsLang: getenv("NOMI_RESUME_VARIANTS_LANG", "en"),
	}
	return cfg, nil
}

// String renders the config for a startup log line. Secrets would need handling
// before this becomes anything other than a local single-user tool.
func (c Config) String() string {
	return fmt.Sprintf(
		"config{db=%s addr=%s ollama=%s model=%s resume-variants=%s}",
		c.DBPath, c.ServerAddr, c.OllamaHost, c.OllamaModel, c.ResumeVariantsPath,
	)
}

func getenv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
