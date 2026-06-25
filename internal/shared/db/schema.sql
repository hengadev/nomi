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

