# Nomi

A single-user, local-first personal companion app. Each capability below has its own language; terms are not shared across capabilities unless explicitly noted.

## Language — Content Suggestion

Nomi assists a single personal user with social media content in two ways: turning their own published writing into draft post ideas, and proposing topics to write about before anything is published. Either way, the user reviews everything before anything is ever posted. This capability covers generation, inspiration, and review only — publication itself happens outside it.

**Article**:
A piece of writing already published on the user's personal blog (external system, not owned by Nomi). Nomi references it by its live URL rather than owning its lifecycle; an Article must already be published before it can be used to trigger generation. Its record can be created either manually (the user pastes the URL and content) or automatically via Article Detection — the creation path does not change what an Article is or how it can be used afterward.
_Avoid_: Post (ambiguous with Post Suggestion), Draft (Nomi never operates on unpublished articles)

**Article Detection**:
An automated process — an RSS feed check against the blog — that discovers a newly published Article and creates its record in Nomi. Detection only ever produces an Article; it never creates a Content Generation Request on its own. Generation for a detected Article still requires the same manual Trigger as a manually-pasted one. A detected Article carries the source label "rss"; a manually-pasted one carries "manual". The label is set at creation and never changed — first write wins, exactly like content.
_Avoid_: Auto-generation, Trigger (Trigger names the manual act of requesting generation, never the act of discovering an Article), webhook (not in scope — the blog is a markdown-file SvelteKit app with no CMS publish event)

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

## Language — Job Application

Nomi helps the user discover, track, and pursue job openings: autonomously scouting postings via BrightData, surfacing leads for the user to validate, capturing manually-found postings, matching against resume-variants, drafting cover letters, and tracking real-world progress through to a hiring outcome. The user reviews and decides at every step — Nomi never submits an application on the user's behalf.

**Variant**, **Project**, and **Metadata Header** are owned by resume-variants' own glossary (a separate sibling project), not by Nomi. Nomi reads them directly from resume-variants' filesystem path at Match and Build time; it does not redefine or duplicate them here.

**Scout Profile**:
A saved set of search criteria — job titles/keywords, locations, and target platforms — that Job Scouting runs against BrightData to discover Job Leads. Multiple Scout Profiles can exist (e.g. one for Go backend roles, another for SRE roles). A Scout Profile defines what to search for, not which Variants to compare against; matching always runs against every Variant. Does not carry seniority, remote preference, salary floor, or company size — those are not filtering criteria in this context.
_Avoid_: Search Config, Job Search, Search Profile

**Job Scouting**:
The periodic automated process that runs every active Scout Profile against BrightData, pre-matches every discovered posting against all Variants, and surfaces only those with at least one Strong or Moderate fit as Job Leads. Postings where every Variant scores Weak are silently dropped — they never appear in the inbox. Runs on a schedule without user intervention. Never promotes a Job Lead to a Job Offer on its own — that step always requires user action.
_Avoid_: Auto-detection (reserved for Article Detection), Crawling, Scraping

**Job Lead**:
A job posting discovered autonomously by Job Scouting, surfaced to the user for validation before any further action is taken. Carries the posting URL, a title/company preview, and a pre-computed best-fit Variant with its fit level. Two actions only: **Promote** (triggers a Job Offer Capture for that URL, producing a full Job Offer) or **Dismiss** (permanently suppresses the Lead — its URL is remembered so the same posting never resurfaces in a future scout run). A Job Lead never becomes a Job Offer automatically — user validation is always required.
_Avoid_: Scouted Offer, Prospect, Candidate (taken by Job Offer Match)

**Job Offer**:
A job posting the user has consciously brought into their pipeline — either promoted from a Job Lead or captured directly from a manually-pasted URL. Matched against the user's resume-variants, drafted against, and tracked through to a hiring outcome. The two entry paths (scouting and manual) produce the same record; only the origin differs.
_Avoid_: Job Posting, Listing, Vacancy

**Job Offer Capture**:
The act of fetching and parsing a Job Offer's page via BrightData, given its source URL. Triggered either by the user pasting a URL directly, or by promoting a Job Lead. A successful Capture produces the Job Offer record; a failed one (BrightData can't unlock or fetch the page) produces nothing — no record is persisted.
_Avoid_: Fetch, Import, Detection (reserved for Article Detection's automated-discovery meaning)

**Job Offer Match**:
The act of comparing a Job Offer's requirements against every resume-variants Variant (its stack/signals/summary metadata), producing a ranked list of Variants each carrying a qualitative fit level (Strong, Moderate, Weak) and a short written rationale. Never blocks anything that follows it — the user picks whichever Variant to proceed with, regardless of its fit level. A Job Offer can be re-matched at any time (e.g. after a new project is added to resume-variants); the new Match does not delete the previous one.
_Avoid_: Match Score, Fit Score (no numeric score is computed — fit is qualitative by design)

**Job Application**:
A separate record from its Job Offer, created only when the user commits to pursuing it — picking a Variant out of a Job Offer Match's ranked list and starting to draft. Carries the chosen Variant, the Cover Letter, the compiled resume PDF, and the Job Application Status. A Job Offer can exist, sit unreviewed, or even be Matched several times without ever having a Job Application — Matching is exploration, a Job Application is commitment.
_Avoid_: Application (ambiguous with Nomi itself)

**Job Application Status**:
Tracks real-world progress, not Nomi's internal opinion (contrast with Approval, which is purely internal review state). Starts at Drafted when the Job Application is created. Moves forward to Applied, then optionally Interviewing. Ends at exactly one of: Hired, Rejected (the employer said no), or Withdrawn (the user stopped pursuing it, for their own reasons — a different fact from Rejected, kept separate so history stays honest about who ended things). Rejected and Withdrawn are both reachable from Applied or Interviewing directly; Hired is reachable from either as well, since not every hire involves a tracked Interviewing step.
_Avoid_: Approval (reserved for Post Suggestion's binary pending/approved/rejected review state — a fundamentally different shape from this multi-stage, real-world progress tracker)

## Flagged ambiguities

- "Social Discovery" (finding/suggesting discussions and comments on X): deferred, not in scope. It is the only proposed capability with a hard external dependency (X API access/cost, or scraping with ToS risk) rather than being buildable on what Nomi already has (Ollama plus the user's own content). Revisit only once X access is actually sorted; until then it should not appear as a planned near-term feature.
- "Thread" (X): reconsidered and reaffirmed — Post Suggestion stays single-post-only, including for X, despite later product brainstorming proposing X thread generation. A thread is a sequence of posts that would need its own unit of Approval (whole-thread vs per-tweet), which doesn't fit Post Suggestion's current shape. Deferred as a deliberate, separate piece of design work, not silently dropped.
- "Trigger": resolved as a manual user action — the user explicitly asks Nomi to generate suggestions for a specific (already published) Article. Automatic discovery of new Articles (RSS/webhook) is in scope as Article Detection, but detection only ever creates the Article record; it never itself creates a Content Generation Request. Generation stays gated behind an explicit user action even when the Article arrived via Detection.
- "Content Variant" vs "Post Suggestion": these named the same thing. Resolved in favor of **Post Suggestion**; "Content Variant" should not appear elsewhere in this context.
- "Publishing Workflow": not a term in this context. Publication — actually posting to LinkedIn/X — happens entirely outside this bounded context, performed manually by the user with no system involvement. Nomi has no concept of "published" or "posted"; **Approval** is the final status a Post Suggestion ever reaches here.
- "Offer": ambiguous between the job posting itself and the outcome of being hired for it. Resolved in favor of **Job Offer** for the posting; the hired outcome is named **Hired** (see Job Application Status below) so the word "Offer" never refers to two different things in this glossary.
- BrightData (Job Offer Capture's dependency): unlike the rest of Job Application, which is buildable entirely on what Nomi already has (Ollama, the filesystem, the user's own resume-variants), Capture has a real external blocker — no BrightData account/API key exists yet. The integration point can be designed and built now, but it cannot be exercised end-to-end until that's set up. Same caution as the Veille/"Social Discovery" entry above: don't treat this as "just another feature" until the dependency is actually sorted.

## Example dialogue — Job Application

> **User**: I found a role, here's the URL. [pastes URL]
> **Nomi**: Captured it — "Senior Backend Engineer" at Acme. Want me to match it against your resume-variants?
> **User**: Yes.
> **Nomi**: Match done. `backend_engineer` is a Strong fit (your production project metadata covers most of the stack they list). `platform_engineer` is Moderate. The rest are Weak.
> **User**: Use `backend_engineer`. Draft a cover letter and build the resume.
> **Nomi**: Cover letter drafted, resume PDF built. This created a Job Application — status is Drafted. Let me know once you've actually sent it.
> **User**: Sent it.
> **Nomi**: Status updated to Applied. The cover letter is now locked — further changes would need a new Job Application.
> **User**: They want a call next week.
> **Nomi**: Status updated to Interviewing.
