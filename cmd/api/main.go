// Command api is the Nomi backend. It loads config, opens (and migrates) the
// local SQLite database, wires the article / suggestion / generation modules
// together with the cross-module query view, and serves the HTTP API.
//
// Module wiring is the composition root: each module is constructed here and
// given only the exported interfaces it needs, so no module imports another
// module's internals.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"nomi/internal/article"
	"nomi/internal/generation"
	"nomi/internal/inspiration"
	"nomi/internal/jobapplication"
	"nomi/internal/jobmatch"
	"nomi/internal/joboffer"
	"nomi/internal/query"
	"nomi/internal/resumevariants"
	"nomi/internal/shared/config"
	"nomi/internal/shared/db"
	"nomi/internal/shared/httpx"
	"nomi/internal/suggestion"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	log.Printf("starting nomi api: %s", cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	defer database.Close()

	// --- Module wiring (composition root) ---------------------------------
	articleModule := article.New(database)
	suggestionModule := suggestion.New(database)
	ollama := generation.NewHTTPClient(cfg.OllamaHost, cfg.OllamaModel)
	generationModule := generation.New(
		database,
		articleModule.Writer(),
		articleModule.Reader(),
		suggestionModule.Store(),
		ollama,
	)
	// Content Suggestions share the same Ollama instance but are their own
	// module: they have no Article input and persist nothing, so the module
	// owns only an adapter and a validating service (no repository, no db).
	inspirationModule := inspiration.New(cfg.OllamaHost, cfg.OllamaModel)
	// resume-variants is read-only infrastructure: it parses the sibling
	// project's Metadata Headers off the filesystem on demand and persists
	// nothing. It is the single cross-project coupling point (CONTEXT.md Job
	// Application), consumed later by Job Offer Match (issue 004); the read
	// endpoint here lets it be verified against a real checkout.
	resumeVariantsModule := resumevariants.New(cfg.ResumeVariantsPath, cfg.ResumeVariantsLang)
	// Job Offer Capture owns its own module mirroring article: a Reader/Writer
	// over the repo plus a Capture service. Capture is a two-step pipeline —
	// fetch the posting's raw page via BrightData, then parse
	// title/company/location/description out of that text via Ollama — so the
	// module takes both a fetcher and an extractor. The fetcher is the
	// not-configured stub (NewDefaultClient) unless NOMI_BRIGHTDATA_API_KEY is
	// set, in which case the real Web Unlocker adapter (NewHTTPClient) takes
	// over and Capture can finally reach a live page. Either way the same clear
	// "not configured" error surfaces when the key is absent, never a panic.
	// The extractor always runs against the real Ollama instance, reusing the
	// same host/model the generation/inspiration modules already use.
	var brightData joboffer.BrightDataClient = joboffer.NewDefaultClient()
	if cfg.BrightDataAPIKey != "" {
		brightData = joboffer.NewHTTPClient(cfg.BrightDataCustomer, cfg.BrightDataZone, cfg.BrightDataAPIKey, cfg.BrightDataPort)
	}
	jobOfferExtractor := joboffer.NewHTTPExtractor(cfg.OllamaHost, cfg.OllamaModel)
	jobOfferModule := joboffer.New(database, brightData, jobOfferExtractor)
	// Job Offer Match (issue 004) ranks a Job Offer against every resume-variants
	// Variant in one Ollama structured-output call, persisting a Match record
	// (Strong/Moderate/Weak per Variant, never a score). It depends on the job
	// offer and resume-variants Readers by interface — never their internals —
	// and reuses the same Ollama host/model the other modules share. A re-Match
	// creates a new record; earlier Matches are kept.
	jobMatchModule := jobmatch.New(
		database,
		jobOfferModule.Reader(),
		resumeVariantsModule.Reader(),
		jobmatch.NewHTTPClient(cfg.OllamaHost, cfg.OllamaModel),
	)
	// Job Application (issue 005) is the commitment step: picking one Variant
	// out of a Match's ranked candidates creates a separate record at the
	// Drafted status, drafts a cover letter via one Ollama call, and builds the
	// resume PDF by shelling out to resume-variants' `make <variant>` via the
	// resume-variants Builder. It depends on the job offer and resume-variants
	// Readers by interface (re-checking the chosen Variant's exclusion itself,
	// independently of Match, per issue 009) and reuses the same Ollama
	// host/model the other modules share.
	jobApplicationModule := jobapplication.New(
		database,
		jobOfferModule.Reader(),
		resumeVariantsModule.Reader(),
		jobapplication.NewHTTPClient(cfg.OllamaHost, cfg.OllamaModel),
		resumeVariantsModule.Builder(),
	)
	view := query.New(
		articleModule.Reader(),
		generationModule.RequestReader(),
		suggestionModule.Store(),
		jobOfferModule.Reader(),
		jobMatchModule.Store(),
		jobApplicationModule.Store(),
	)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", healthHandler(database))
	generation.NewHandler(generationModule.Service()).Register(mux)
	inspiration.NewHandler(inspirationModule.Service()).Register(mux)
	query.NewHandler(view).Register(mux)
	suggestion.NewHandler(suggestionModule.Store()).Register(mux)
	resumevariants.NewHandler(resumeVariantsModule.Service()).Register(mux)
	joboffer.NewHandler(jobOfferModule.Service()).Register(mux)
	jobmatch.NewHandler(jobMatchModule.Service()).Register(mux)
	jobapplication.NewHandler(jobApplicationModule.Service()).Register(mux)

	server := &http.Server{
		Addr:              cfg.ServerAddr,
		Handler:           httpx.RequireToken(cfg.AuthToken, mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		log.Printf("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	log.Printf("listening on %s", cfg.ServerAddr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server: %v", err)
	}
}

// healthHandler reports process liveness and database reachability. The
// frontend dev server proxies GET /api/health to this route, so it doubles as
// the proof that the proxy wiring works.
func healthHandler(database *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		dbOk := true
		if err := database.PingContext(r.Context()); err != nil {
			dbOk = false
			log.Printf("health: db ping failed: %v", err)
		}

		status := http.StatusOK
		if !dbOk {
			status = http.StatusServiceUnavailable
		}
		w.WriteHeader(status)

		resp := map[string]any{
			"status": map[string]string{
				"server": "ok",
				"db":     ternary(dbOk, "ok", "degraded"),
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}
}

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
