# 003 — Edit a Post Suggestion's text

**Type:** AFK
**Status:** done
**Blocked by:** 002 — Generate Post Suggestions for a new article

## What to build

On the article detail view, each Post Suggestion's body text becomes editable in place. Saving an edit overwrites the suggestion's text (no separate copy of the original AI-generated wording is kept) and, critically, resets the suggestion's approval status back to "pending" — even if it had previously been approved or rejected. This reflects the rule that approval is a judgment about specific wording, not about the suggestion slot in the abstract.

## Acceptance criteria

- [x] Editing a suggestion's text and saving persists the new text
- [x] Editing a suggestion that was previously "approved" resets its status to "pending" after the save
- [x] Editing a suggestion that was previously "rejected" also resets its status to "pending" after the save
- [x] The UI reflects the reset status immediately after a successful edit
- [x] A repository-level test verifies that the edit operation always resets approval status to pending regardless of its prior value

## Parent

docs/prd/content-suggestion-capability.md
