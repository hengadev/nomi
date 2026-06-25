// Package article owns Article records — pieces of writing already published on
// the user's personal blog, referenced by their live URL.
//
// Nomi does not own an article's lifecycle; it deduplicates by URL so the same
// article is never recorded twice (the history view depends on this). Article
// content is immutable after creation — there is intentionally no update path.
//
// The package exports a Reader (GetByID, GetByURL) and a Writer (Upsert — the
// single find-or-create entry point and the dedup point for the whole system).
// Other modules depend only on these interfaces, never on the repository
// internals.
package article

import (
	"context"
	"errors"
	"time"
)

// Source labels record how an Article arrived in Nomi. They are set once at
// creation and never changed (first write wins, like content). See CONTEXT.md:
// Article Detection — a detected Article carries "rss", a manually-pasted one
// carries "manual". There are exactly two labels.
const (
	// SourceManual labels an Article the user pasted by hand (URL + content).
	SourceManual = "manual"
	// SourceRSS labels an Article discovered by the RSS poller (Article Detection).
	SourceRSS = "rss"
)

// Article is one already-published blog post Nomi has been asked to turn into
// social posts. Content is captured at first use and never edited thereafter.
// Source records how it arrived (manual paste vs. RSS detection) and, like
// content, is immutable after creation.
type Article struct {
	ID        int64
	URL       string
	Title     string
	Content   string
	Source    string
	CreatedAt time.Time
}

// Reader exposes lookups against stored articles.
type Reader interface {
	GetByID(ctx context.Context, id int64) (Article, error)
	GetByURL(ctx context.Context, url string) (Article, error)
}

// Writer exposes the single write operation: a find-or-create by URL.
type Writer interface {
	// Upsert finds an article by URL and returns it, or creates it if none
	// exists. Content is immutable: a second Upsert for the same URL returns
	// the original record unchanged — it never overwrites content or title.
	Upsert(ctx context.Context, in UpsertInput) (Article, error)
}

// UpsertInput is the argument to Writer.Upsert.
type UpsertInput struct {
	URL     string
	Title   string
	Content string
	// Source labels how the article arrived (SourceManual or SourceRSS). The zero
	// value is treated as SourceManual, so the manual creation path need not set
	// it. Source is written only on the INSERT path — a repeat Upsert for a URL
	// that already exists returns the original record's source unchanged.
	Source string
}

// ErrNotFound is returned by Reader lookups and by Writer.Upsert when an
// internal read fails to match a row that was expected to exist.
var ErrNotFound = errors.New("article: not found")
