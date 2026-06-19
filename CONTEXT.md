# Nomi — Content Suggestion Capability

Nomi assists a single personal user in turning their own published writing into draft social media post ideas, which the user reviews before anything is ever posted. This context covers generation and review only — publication itself happens outside this context.

## Language

**Article**:
A piece of writing already published on the user's personal blog (external system, not owned by Nomi). Nomi references it by its live URL rather than owning its lifecycle; an Article must already be published before it can be used to trigger generation.
_Avoid_: Post (ambiguous with Post Suggestion), Draft (Nomi never operates on unpublished articles)

**Social Platform**:
The destination a Post Suggestion is written for — LinkedIn or X, at this scope. Drives constraints (length, tone, format) that shape how a suggestion is generated, but is not itself something Nomi publishes to (publication is out of scope for this context).
_Avoid_: Channel, network

**Content Generation Request**:
A single manual action by the user asking Nomi to produce Post Suggestions for one Article, across the targeted Social Platforms. One request can yield several Post Suggestions per platform (different candidates), not just one. An Article can have many Content Generation Requests over time (e.g., regenerations); all of their Post Suggestions coexist — none are discarded automatically.
_Avoid_: Generation job, generation run

**Review**:
The user's act of reading a Post Suggestion and deciding what to do with it. Resolves to an Approval status; has no effect outside this context (no publishing side effect).
_Avoid_: Moderation

**Approval**:
A status on a Post Suggestion recording the user's review decision — pending, approved, or rejected. Independent per suggestion: approving one Post Suggestion has no effect on others for the same Article or Social Platform, and more than one suggestion may be approved at once. Editing a Post Suggestion's text resets its Approval back to pending, since approval is a judgment about specific wording, not the suggestion slot itself.
_Avoid_: Publish, accept

**Regeneration**:
The act of creating a new Content Generation Request for an Article (or a subset of its Social Platforms) after an earlier request already produced Post Suggestions, because the user wants more/different candidates. Not a distinct entity — it is an ordinary Content Generation Request; the term just names the *intent* behind making another one. The earlier request's Post Suggestions are never deleted as a result.
_Avoid_: Retry, re-run

**Post Suggestion**:
One candidate post — a single body of text for one Social Platform, produced by a Content Generation Request — that the user will review before anything is published. Always a single post, never a thread, in this scope. Its body text is editable by the user; an edit overwrites the text in place, with no separate record kept of the original AI-generated wording.
_Avoid_: Content Variant (dropped as a duplicate of this term), Draft post

## Flagged ambiguities

- "Trigger": resolved as a manual user action — the user explicitly asks Nomi to generate suggestions for a specific (already published) Article. No automatic detection (polling/webhook) of new articles exists yet.
- "Content Variant" vs "Post Suggestion": these named the same thing. Resolved in favor of **Post Suggestion**; "Content Variant" should not appear elsewhere in this context.
- "Publishing Workflow": not a term in this context. Publication — actually posting to LinkedIn/X — happens entirely outside this bounded context, performed manually by the user with no system involvement. Nomi has no concept of "published" or "posted"; **Approval** is the final status a Post Suggestion ever reaches here.
