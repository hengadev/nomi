# Nomi — Content Suggestion Capability

Nomi assists a single personal user with social media content in two ways: turning their own published writing into draft post ideas, and proposing topics to write about before anything is published. Either way, the user reviews everything before anything is ever posted. This context covers generation, inspiration, and review only — publication itself happens outside this context.

## Language

**Article**:
A piece of writing already published on the user's personal blog (external system, not owned by Nomi). Nomi references it by its live URL rather than owning its lifecycle; an Article must already be published before it can be used to trigger generation. Its record can be created either manually (the user pastes the URL and content) or automatically via Article Detection — the creation path does not change what an Article is or how it can be used afterward.
_Avoid_: Post (ambiguous with Post Suggestion), Draft (Nomi never operates on unpublished articles)

**Article Detection**:
An automated process — an RSS feed check or a webhook delivery from the blog — that discovers a newly published Article and creates its record in Nomi. Detection only ever produces an Article; it never creates a Content Generation Request on its own. Generation for a detected Article still requires the same manual Trigger as a manually-pasted one.
_Avoid_: Auto-generation, Trigger (Trigger names the manual act of requesting generation, never the act of discovering an Article)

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

**Content Inbox**:
A cross-Article worklist surfacing every Post Suggestion still pending Review, newest first, so the user doesn't have to open each Article individually to find what's left to review. It is a view over existing Post Suggestions, not a new store or status — opening one from the Inbox leads to the same per-Article review/edit/approve actions that already exist.
_Avoid_: Queue (implies an enforced FIFO processing order Nomi doesn't impose), Drafts (Post Suggestions aren't drafts of something else)

**Content Suggestion**:
A topic, hook, angle, or question Nomi proposes for the user to consider writing about next, generated independently of any Article — there is no Article yet when a Content Suggestion is shown. Pure inspiration: Nomi keeps no record linking a Content Suggestion to whatever the user eventually writes, and it has no Approval, Review, or other lifecycle of its own.
_Avoid_: Post Suggestion (reserved for the Article-derived candidate, never for a pre-writing idea), Idea, Draft

## Flagged ambiguities

- "Social Discovery" (finding/suggesting discussions and comments on X): deferred, not in scope. It is the only proposed capability with a hard external dependency (X API access/cost, or scraping with ToS risk) rather than being buildable on what Nomi already has (Ollama plus the user's own content). Revisit only once X access is actually sorted; until then it should not appear as a planned near-term feature.
- "Thread" (X): reconsidered and reaffirmed — Post Suggestion stays single-post-only, including for X, despite later product brainstorming proposing X thread generation. A thread is a sequence of posts that would need its own unit of Approval (whole-thread vs per-tweet), which doesn't fit Post Suggestion's current shape. Deferred as a deliberate, separate piece of design work, not silently dropped.
- "Trigger": resolved as a manual user action — the user explicitly asks Nomi to generate suggestions for a specific (already published) Article. Automatic discovery of new Articles (RSS/webhook) is in scope as Article Detection, but detection only ever creates the Article record; it never itself creates a Content Generation Request. Generation stays gated behind an explicit user action even when the Article arrived via Detection.
- "Content Variant" vs "Post Suggestion": these named the same thing. Resolved in favor of **Post Suggestion**; "Content Variant" should not appear elsewhere in this context.
- "Publishing Workflow": not a term in this context. Publication — actually posting to LinkedIn/X — happens entirely outside this bounded context, performed manually by the user with no system involvement. Nomi has no concept of "published" or "posted"; **Approval** is the final status a Post Suggestion ever reaches here.
