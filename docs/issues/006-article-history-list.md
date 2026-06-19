# 006 — Article history list

**Type:** AFK
**Status:** open
**Blocked by:** 002 — Generate Post Suggestions for a new article

## What to build

A history page listing every Article that has ever had a Content Generation Request run against it, each with a summary (e.g. total suggestion count, approved count) linking into its existing detail view. This is purely a read-side aggregation over data already created in issue 002 (and extended by issues 003–005) — no new write behavior.

## Acceptance criteria

- [ ] The history page lists every distinct article that has at least one Content Generation Request, with no duplicates even if multiple requests exist for the same article
- [ ] Each list entry shows a meaningful summary (e.g. suggestion counts) and links to that article's detail view
- [ ] An article that has been the target of multiple Content Generation Requests (including regenerations) still appears exactly once in the list
- [ ] The list reflects newly created articles/requests without requiring a server restart

## Parent

docs/prd/content-suggestion-capability.md
