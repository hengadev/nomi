-- Nomi schema. Applied verbatim on every API startup.
--
-- Every statement is idempotent (CREATE TABLE IF NOT EXISTS / CREATE INDEX IF
-- NOT EXISTS), so running this against an already-initialized database is a
-- no-op. This is intentional: the startup migration step must be safe to run
-- repeatedly, including back-to-back process starts (see
-- docs/issues/001-project-scaffolding-dev-environment.md).
--
-- Nothing in this domain is ever deleted (see docs/prd/content-suggestion-capability.md),
-- so there are no cascading deletes and no delete endpoints anywhere.

-- Connection-level pragmas. These are applied by the db package after opening
-- each connection rather than here, since pragmas are per-connection and the
-- schema file is executed within a single connection's lifetime.

-- Articles: a piece of writing already published on the user's personal blog.
-- Nomi references an article by its live URL; the URL is the dedup point, so it
-- has a UNIQUE constraint — upserting the same URL twice must reuse the row.
-- Content is immutable after creation, so there is intentionally no update path
-- here (the article module exposes only a Reader and an Upsert Writer).
CREATE TABLE IF NOT EXISTS articles (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    url        TEXT    NOT NULL UNIQUE,
    title      TEXT    NOT NULL DEFAULT '',
    content    TEXT    NOT NULL DEFAULT '',
    -- source records how this article arrived: "manual" (the user pasted the URL
    -- and content) or "rss" (Article Detection discovered it via the RSS
    -- poller). Set at creation and never changed — first write wins, exactly
    -- like content. The default "manual" covers the manual creation path (which
    -- may omit the field) and any pre-existing rows, with no caller change.
    source     TEXT    NOT NULL DEFAULT 'manual',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Content Generation Requests: one manual action asking Nomi to produce Post
-- Suggestions for one Article across one or more Social Platforms. Target
-- platforms are stored as a JSON array on the row (not a join table) because
-- they are fixed at creation and never queried independently of their parent
-- request.
CREATE TABLE IF NOT EXISTS content_generation_requests (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    article_id INTEGER NOT NULL,
    platforms  TEXT    NOT NULL, -- JSON array of platform names, e.g. ["linkedin","x"]
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (article_id) REFERENCES articles(id)
);

-- Post Suggestions: one candidate post for one Social Platform, produced by a
-- Content Generation Request. Always a single post, never a thread. The body is
-- editable in place; editing resets approval back to pending (enforced in the
-- suggestion module's UpdateText, not by a trigger, so the rule lives with the
-- domain code). Approval is independent per suggestion.
CREATE TABLE IF NOT EXISTS post_suggestions (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    request_id INTEGER NOT NULL,
    platform   TEXT    NOT NULL,
    body       TEXT    NOT NULL DEFAULT '',
    approval   TEXT    NOT NULL DEFAULT 'pending', -- pending | approved | rejected
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (request_id) REFERENCES content_generation_requests(id)
);

CREATE INDEX IF NOT EXISTS idx_content_generation_requests_article_id
    ON content_generation_requests(article_id);

CREATE INDEX IF NOT EXISTS idx_post_suggestions_request_id
    ON post_suggestions(request_id);

-- Job Offers: a job posting from an external job board (LinkedIn, Indeed, ...),
-- captured into Nomi by the user pasting its source URL. The URL is the dedup
-- point, so it has a UNIQUE constraint — capturing the same URL twice must reuse
-- the row. A failed Capture persists nothing (see CONTEXT.md: Job Offer
-- Capture), so a row only ever exists once Capture succeeded. The captured
-- fields (title/company/location/description) are immutable after capture, so
-- there is intentionally no update path here, mirroring articles.
CREATE TABLE IF NOT EXISTS job_offers (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    url         TEXT    NOT NULL UNIQUE,
    title       TEXT    NOT NULL DEFAULT '',
    company     TEXT    NOT NULL DEFAULT '',
    location    TEXT    NOT NULL DEFAULT '',
    description TEXT    NOT NULL DEFAULT '',
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Job Offer Matches: one Job Offer Match run (CONTEXT.md) for one Job Offer — a
-- single Ollama structured-output call that ranked every eligible
-- resume-variants Variant against the offer's requirements. A Job Offer can be
-- re-matched at any time, and each Match is its own record: old ones are kept,
-- not deleted or overwritten, exactly like Content Generation Request
-- regenerations (see CONTEXT.md). The ranked Candidates live in the child
-- table below; this row is just the run's identity + timestamp. Nothing here is
-- ever deleted (the same nothing-is-deleted invariant the rest of the schema
-- holds).
CREATE TABLE IF NOT EXISTS job_offer_matches (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    job_offer_id INTEGER NOT NULL,
    created_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (job_offer_id) REFERENCES job_offers(id)
);

CREATE INDEX IF NOT EXISTS idx_job_offer_matches_job_offer_id
    ON job_offer_matches(job_offer_id);

-- Job Offer Match Candidates: one entry in a Match's ranked list — one Variant's
-- qualitative fit against the Job Offer. fit_level is one of strong/moderate/
-- weak (never a numeric score — fit is qualitative by design, per CONTEXT.md);
-- rank is the 1-based position in the order the model returned (best-fit first),
-- preserved verbatim rather than re-derived. variant is the resume-variants
-- project name. rationale is the model's short written justification. Rows are
-- immutable after the Match that created them, so there is no update path.
CREATE TABLE IF NOT EXISTS job_offer_match_candidates (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    match_id   INTEGER NOT NULL,
    rank       INTEGER NOT NULL,
    variant    TEXT    NOT NULL,
    fit_level  TEXT    NOT NULL, -- strong | moderate | weak
    rationale  TEXT    NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (match_id) REFERENCES job_offer_matches(id)
);

CREATE INDEX IF NOT EXISTS idx_job_offer_match_candidates_match_id
    ON job_offer_match_candidates(match_id);

-- Job Applications: the commitment record (CONTEXT.md, ADR 0003), created only
-- when the user picks one Variant out of a Job Offer Match's ranked candidates
-- and starts to draft. It is a separate record from its Job Offer — a Job Offer
-- can exist, sit unreviewed, or be Matched several times without ever having a
-- Job Application. variant is the chosen resume-variants project name;
-- cover_letter is the Ollama-drafted letter (editable in place while status is
-- drafted, then locked); resume_pdf_path is the compiled resume PDF produced by
-- `make <variant>`; status tracks real-world progress (drafted -> applied ->
-- [interviewing] -> hired | rejected | withdrawn). This issue only ever writes
-- 'drafted' (creation) and edits the cover letter; the forward transitions are
-- a later issue. Nothing is ever deleted.
CREATE TABLE IF NOT EXISTS job_applications (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    job_offer_id    INTEGER NOT NULL,
    variant         TEXT    NOT NULL,
    cover_letter    TEXT    NOT NULL DEFAULT '',
    resume_pdf_path TEXT    NOT NULL DEFAULT '',
    status          TEXT    NOT NULL DEFAULT 'drafted', -- drafted | applied | interviewing | hired | rejected | withdrawn
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (job_offer_id) REFERENCES job_offers(id)
);

CREATE INDEX IF NOT EXISTS idx_job_applications_job_offer_id
    ON job_applications(job_offer_id);
