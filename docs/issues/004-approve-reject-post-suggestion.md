# 004 — Approve / reject a Post Suggestion

**Type:** AFK
**Status:** done
**Blocked by:** 002 — Generate Post Suggestions for a new article

## What to build

Each Post Suggestion on the article detail view gets approve/reject controls and a visible status pill (pending / approved / rejected). Setting a suggestion's approval status only ever affects that one suggestion — there is no exclusivity rule preventing multiple suggestions for the same platform (or article) from being approved at the same time. Approval has no side effect outside this system: it never triggers any call to a social platform, since publishing stays entirely manual and out of scope.

## Acceptance criteria

- [x] Approving a suggestion updates only that suggestion's status; sibling suggestions for the same platform are unaffected
- [x] Two suggestions for the same platform on the same article can both be set to "approved" simultaneously without error
- [x] Setting approval status never modifies the suggestion's body text
- [x] The status pill in the UI reflects the current approval state and updates immediately after a change
- [x] A repository-level test verifies that setting approval status leaves the suggestion's body untouched

## Parent

docs/prd/content-suggestion-capability.md
