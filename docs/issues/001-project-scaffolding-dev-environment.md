# 001 — Project scaffolding & dev environment

**Type:** AFK
**Status:** done
**Blocked by:** None

## What to build

The runnable skeleton for both halves of Nomi, with no business logic yet.

Backend: a Go module with the modular-monolith layout (`cmd/api`, `internal/shared/db`, `internal/shared/config`). On startup, the API connects to a local SQLite file, applies the schema (idempotently — safe to run on every start), and serves a health-check route. Config (DB path, server port, Ollama host/model) comes from environment variables with sensible local defaults.

Frontend: a SvelteKit app with Tailwind CSS and shadcn-svelte wired in, styled with the Notion-style design tokens (color palette for light and dark mode, font families, border radius, focus-ring spec) established during design. The dev server proxies API requests through to the Go backend. A placeholder page exists just to prove the styling and proxy work.

## Acceptance criteria

- [x] `go run ./cmd/api` starts, creates/opens the SQLite database file, applies the schema, and serves a health-check endpoint
- [x] Running the schema application twice in a row (e.g. two consecutive process starts) does not error or duplicate anything
- [x] `npm run dev` (or equivalent) starts the SvelteKit app and a placeholder page renders using the shadcn-svelte primitives and the design tokens
- [x] The placeholder page is visibly correct in both light and dark mode
- [x] A frontend request to a proxied `/api/*` path reaches the Go backend's health-check route

## Parent

docs/prd/content-suggestion-capability.md
