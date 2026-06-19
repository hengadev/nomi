# Content Suggestion Capability

**Status:** Draft
**Date:** 2026-06-19

## Problem Statement

The user (Gary, a solo developer) publishes articles on his personal blog. After publishing, turning an article into a good LinkedIn or X post is manual, repetitive work: re-reading the piece, figuring out an angle, writing platform-appropriate copy, doing this separately for each platform. He wants a personal tool that does the first draft of this for him, while keeping full editorial control — he reviews, edits, and approves before anything is ever posted, and posting itself stays entirely manual and outside this tool.

## Solution

Nomi gains a capability where the user pastes a published article's URL and text into a form, picks which Social Platforms to target (LinkedIn, X), and triggers a Content Generation Request. Nomi calls a self-hosted Ollama model to produce several candidate Post Suggestions per platform. The user reviews them in a web UI: editing text inline, approving or rejecting each suggestion independently. Suggestions and requests are never deleted — regenerating just creates a new Content Generation Request whose results coexist with prior ones, so the user can always go back to an earlier candidate.

## User Stories

1. As the user, I want to paste an article's URL and raw text into a form, so that I can start generating post ideas without Nomi needing any integration with my blog.
2. As the user, I want to pick one or both target Social Platforms (LinkedIn, X) when creating a Content Generation Request, so that I only generate suggestions for the platforms I actually plan to post to.
3. As the user, I want to receive multiple candidate Post Suggestions per platform (not just one), so that I have real options to choose between rather than a single take-it-or-leave-it draft.
4. As the user, I want each Post Suggestion to respect its platform's natural constraints (X: short, single post, punchy; LinkedIn: longer, professional tone), so that the drafts are usable without heavy rewriting.
5. As the user, I want to edit a Post Suggestion's text before approving it, so that I can fix phrasing or tighten the hook without starting over.
6. As the user, when I edit an already-approved suggestion, I want its approval to reset to pending, so that "approved" always means I approved the text that's actually there right now.
7. As the user, I want to approve or reject each Post Suggestion independently, so that I can approve more than one for the same platform if I genuinely want to post multiple things from one article.
8. As the user, I want to regenerate suggestions for an article (optionally scoped to specific platforms), so that I can get a new batch of candidates if I don't like what I have.
9. As the user, I want regeneration to create new suggestions alongside the old ones rather than replacing them, so that I never lose a candidate I might still want.
10. As the user, I want to see a history of all articles I've run through Nomi, with all their Content Generation Requests and Post Suggestions, so that I can revisit past work.
11. As the user, I want the same article (same URL) to be recognized across multiple requests rather than duplicated, so that my history stays organized by article.
12. As the user, I want Nomi to never call any social platform's API or track whether something was actually posted, so that publishing stays entirely my manual decision and Nomi's scope stays bounded to drafting and review.

## Implementation Decisions

**Modules** (Go modular monolith — `internal/<name>/`, each with `handler.go`/`service.go`/`repo.go`/`module.go`, communicating only through exported interfaces, never through direct cross-module imports):

- **article**: owns Article records (URL, title, content). Exports a `Reader` (`GetByID`, `GetByURL`) and a `Writer` (`Upsert` — find-or-create by URL, dedup point). Content is immutable after creation; no update path.
- **suggestion**: owns Post Suggestion records and their Approval status. Exports a `Store` interface: `CreateMany` (bulk-insert candidates for one request+platform), `UpdateText` (edits body **and** resets approval to pending — single SQL statement, not two separate calls, so this rule can't be bypassed), `SetApproval`, `ListByRequest`.
- **generation**: the orchestrator. Owns Content Generation Request records and the Ollama adapter. Depends on `article.Reader`/`Writer` and `suggestion.Store` — never on their internals. `CreateRequest` handles two flows from one input shape: a brand-new article (URL + content provided, upserted) or a regeneration against a known article (article ID provided, validated to exist). For each requested platform, calls the Ollama adapter for N candidates, then writes them via `suggestion.Store.CreateMany`.
- Read-aggregation for the history views (list all articles with nested requests/suggestions) lives outside any single module — it takes each module's reader interface as a parameter rather than forcing an artificial dependency direction between modules that don't otherwise need one.

**AI generation**: self-hosted Ollama (model: `mistral-nemo`), called via Ollama's structured-outputs feature (a JSON Schema passed as the `format` field on a chat request) rather than tool-calling — this keeps the integration independent of whether a future model swap supports tool use. One call generates all N candidates for one platform at a time, so platform-specific constraints (length, tone) are injected per call rather than crammed into one multi-platform prompt. The expected candidate count (default: 3 per platform) is a single named constant, not duplicated across the prompt-building and schema-building code. If the model returns a different count than expected, the call fails loudly rather than silently padding or truncating — acceptable for a single-user tool where a clear error and retry beats a malformed batch.

**Persistence**: SQLite (pure-Go driver, no CGO). Three tables: articles, content_generation_requests, post_suggestions — standard FK relationships, no cascading deletes and no delete endpoints anywhere, since nothing in this domain is ever removed. A request's target platforms are stored as a JSON array on the request row (not a join table), since they're fixed at creation and never queried independently of their parent request.

**API contract** (REST, JSON):
- Create a Content Generation Request — accepts either `{articleUrl, articleContent, platforms}` (new article) or `{articleId, platforms}` (regeneration); returns the created request with its newly generated suggestions.
- List articles (history view) / get one article — both return nested requests, each with nested suggestions.
- Edit a Post Suggestion's text — returns the updated suggestion with approval forced back to pending.
- Set a Post Suggestion's approval status (pending/approved/rejected) — independent per suggestion, no exclusivity constraint enforced.

**Frontend**: SvelteKit, Tailwind CSS, shadcn-svelte component primitives. Pages: a new-request form (URL + content + platform picklist), an article detail view (requests grouped, suggestions grouped by platform within each, inline-editable cards with approve/reject controls and a regenerate action scoped to chosen platforms), and a history list of all articles. Visual design follows a Notion-style token set (color palette, Inter/JetBrains Mono fonts, focus-ring spec) applied as Tailwind CSS variables for both light and dark mode.

**Explicit non-goals carried over from the domain model**: no scraping or filesystem coupling to the blog repo (article content is always pasted manually); no "posted" status or any platform API integration (this is a deliberate bounded-context boundary, recorded in `docs/adr/0001-publication-excluded-from-context.md`); no auth/multi-tenancy (single personal user, runs locally); no thread support (every Post Suggestion is a single post on its platform).

## Testing Decisions

All three Go modules get real automated coverage; no frontend test suite at this scope (single-user tool, manual verification is proportionate).

- **generation service**: tested with a fake Ollama client (returns canned candidate lists) and fake `article`/`suggestion` interfaces (in-memory). Covers both creation flows (new article vs. regeneration), the unknown-article-id error path, and platform-list validation.
- **suggestion repo**: tested against a real SQLite file (tempfile, not `:memory:`, to avoid per-connection memory-DB semantics). The two rules CONTEXT.md is explicit about are the highest-value tests here: editing a suggestion resets its approval from `approved` back to `pending`; setting approval never touches the suggestion's body text.
- **article repo**: `Upsert` called twice with the same URL must return the same article ID and must not create a duplicate row — this is the dedup guarantee the whole history view depends on.
- **schema**: applying `schema.sql` twice in a row must succeed cleanly (idempotency of the startup migration step).
- **Ollama client**: a real-network smoke test exists but is skipped unless an Ollama host is actually configured in the environment — not part of the default test run, since it depends on external infrastructure.

## Out of Scope

- Scheduling or automated triggering of generation (e.g. polling the blog for new articles, webhooks) — generation is always a manual user action in this capability.
- Analytics or engagement metrics on published posts.
- Automatic publishing to any platform, or tracking whether a suggestion was actually posted.
- Multi-tenancy or authentication — this is a personal, single-user, locally-run tool.
- Thread/multi-post suggestions (e.g. X threads) — every suggestion is exactly one post.
- A configurable candidate count per request (it's a fixed default for v1).

## Further Notes

This PRD formalizes the domain model and decisions established during a terminology-grilling session, recorded as the canonical glossary in `/home/henga/Documents/projects/nomi/CONTEXT.md`. That file remains the source of truth for terminology (Article, Content Generation Request, Post Suggestion, Social Platform, Approval, Regeneration) — implementers should resolve any ambiguity by deferring to it. The one ADR so far, `docs/adr/0001-publication-excluded-from-context.md`, records why publishing is permanently out of scope rather than just "not built yet."
