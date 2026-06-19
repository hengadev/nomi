# 002 — Generate Post Suggestions for a new article

**Type:** AFK
**Status:** done
**Blocked by:** 001 — Project scaffolding & dev environment

## What to build

The core capability, end to end: the user pastes an article's URL and raw text into a form, picks one or both target Social Platforms, and submits. This creates the Article (deduplicated by URL — pasting the same URL again must not create a second record), creates a Content Generation Request against it, and triggers generation: for each requested platform, the self-hosted Ollama model is called (via structured outputs, with platform-specific constraints — short/punchy for X, longer/professional for LinkedIn) to produce several candidate Post Suggestions. All generated suggestions start in the "pending" approval state. On success, the user is taken to an article detail view showing the suggestions grouped by platform.

If the model returns a different number of candidates than expected, generation fails loudly with a clear error rather than silently padding or truncating the result.

This issue establishes the article module (Upsert/find-by-URL/find-by-ID), the suggestion module's write path (bulk-create), the generation module's orchestration and Ollama adapter, and the corresponding REST endpoint and frontend pages (new-request form, article detail view) for this flow specifically — the regeneration flow and the history list are separate, later issues.

## Acceptance criteria

- [x] Submitting the new-request form with a URL, article text, and one or more platforms produces the expected number of Post Suggestions per platform, all "pending"
- [x] Submitting the same article URL a second time (in a later request) reuses the existing Article record rather than duplicating it
- [x] Each Post Suggestion's text visibly respects its platform's constraints (X candidates are short/single-post; LinkedIn candidates are longer/professional in tone) — enforced via per-platform system prompts in the Ollama adapter; live verification needs a running Ollama (`NOMI_OLLAMA_HOST` smoke test)
- [x] If the Ollama call returns the wrong number of candidates, the request fails with a clear error and no partial/malformed suggestions are persisted
- [x] A service-level test (fake Ollama client, fake article/suggestion dependencies) verifies the new-article creation flow and platform validation
- [x] A repository-level test verifies that upserting the same URL twice returns the same article ID with no duplicate row
- [x] After submission, the user lands on an article detail page showing all generated suggestions grouped by platform

## Parent

docs/prd/content-suggestion-capability.md
