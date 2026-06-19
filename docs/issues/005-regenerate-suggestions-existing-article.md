# 005 — Regenerate suggestions for an existing article

**Type:** AFK
**Status:** done
**Blocked by:** 002 — Generate Post Suggestions for a new article

## What to build

From the article detail view, the user can trigger a new Content Generation Request against the same, already-known Article — optionally scoped to a subset of platforms (e.g. regenerate just the X candidates, leave LinkedIn alone). This is not a special "regeneration" entity — it's an ordinary Content Generation Request that happens to reference an existing article ID instead of new URL/content. The new request's suggestions are added to the article's detail view as their own group; nothing from earlier requests is modified, hidden, or deleted.

Requesting regeneration against an article ID that doesn't exist must fail with a clear error.

## Acceptance criteria

- [x] Triggering regeneration with a subset of platforms creates a new Content Generation Request containing only suggestions for those platforms
- [x] After regeneration, suggestions from the original request remain visible and unchanged (including their approval statuses)
- [x] The article detail view visually distinguishes between the multiple Content Generation Requests for the same article (e.g. grouped by request)
- [x] Triggering a request against a non-existent article ID returns a clear error and creates nothing
- [x] A service-level test verifies the regeneration flow (existing article ID, no new article created) and the unknown-article-id error path

## Parent

docs/prd/content-suggestion-capability.md
