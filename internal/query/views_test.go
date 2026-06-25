package query

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"nomi/internal/article"
	"nomi/internal/generation"
	"nomi/internal/jobapplication"
	"nomi/internal/jobmatch"
	"nomi/internal/joboffer"
	"nomi/internal/shared/db"
	"nomi/internal/suggestion"
)

// These tests cover the Job Offer browse view (issue 007) — the cross-module
// join of every captured Job Offer to its most recent Match. They follow the
// repo/service test style established elsewhere: a real SQLite file under the
// test temp dir (per the PRD testing decision — tempfile, not :memory:), with
// the real job-offer and job-match repos, so the view's composition of the two
// modules' reader interfaces is exercised against actual tables rather than
// fakes. There is no external collaborator to stub (the view reads only repos).

// newDB opens a fresh SQLite file under the test temp dir and applies the
// canonical schema, then closes the connection when the test finishes. Mirrors
// internal/jobmatch's repo-test helper.
func newDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "nomi.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// newView wires the real repos for all five modules over a single connection,
// exactly as the composition root and the integration harness do. The Job
// Offer browse view touches only the job-offer reader and job-match store; the
// article/request/suggestion repos are real (not nil) to keep the view fully
// wired and to match the established harness shape, even though JobOfferHistory
// never calls them.
func newView(conn *sql.DB) *View {
	return New(
		article.NewRepo(conn),
		generation.NewRepo(conn),
		suggestion.NewRepo(conn),
		joboffer.NewRepo(conn),
		jobmatch.NewRepo(conn),
		jobapplication.NewRepo(conn),
	)
}

// seedOffer inserts a captured Job Offer and returns its id.
func seedOffer(t *testing.T, offers joboffer.Writer, url, title string) int64 {
	t.Helper()
	o, err := offers.Upsert(context.Background(), joboffer.UpsertInput{URL: url, Title: title})
	if err != nil {
		t.Fatalf("upsert offer %s: %v", url, err)
	}
	return o.ID
}

// seedMatch writes one Match for the offer whose top-ranked (rank 1) candidate
// is the given Variant/fit, plus a weaker second candidate so the ranking is
// realistic and the rank-1 selection is unambiguous.
func seedMatch(t *testing.T, matches jobmatch.Store, offerID int64, topVariant string, topFit jobmatch.FitLevel) {
	t.Helper()
	candidates := []jobmatch.Candidate{
		{Rank: 1, Variant: topVariant, FitLevel: topFit, Rationale: "top"},
		{Rank: 2, Variant: "other", FitLevel: jobmatch.FitWeak, Rationale: "not top"},
	}
	if _, err := matches.Create(context.Background(), offerID, candidates); err != nil {
		t.Fatalf("create match for offer %d: %v", offerID, err)
	}
}

// TestJobOfferHistoryNewestCapturedFirst is the ordering contract for the /jobs
// browse list: every captured Job Offer comes back most recently captured first.
// Inserted within the same second, the id DESC tiebreaker keeps the order
// deterministic (newest id first), so the list is stable.
func TestJobOfferHistoryNewestCapturedFirst(t *testing.T) {
	conn := newDB(t)
	offers := joboffer.NewRepo(conn)
	view := newView(conn)

	a := seedOffer(t, offers, "https://jobs.example.com/a", "A")
	b := seedOffer(t, offers, "https://jobs.example.com/b", "B")
	c := seedOffer(t, offers, "https://jobs.example.com/c", "C")

	got, err := view.JobOfferHistory(context.Background())
	if err != nil {
		t.Fatalf("JobOfferHistory: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 offers, got %d", len(got))
	}
	want := []int64{c, b, a}
	for i, s := range got {
		if s.Offer.ID != want[i] {
			t.Fatalf("position %d: got id %d, want %d", i, s.Offer.ID, want[i])
		}
	}
}

// TestJobOfferHistoryUnmatchedAppearClearly confirms offers with no Match yet
// are not omitted — they appear with Matched false — while matched offers carry
// their top-fit glance. This is the issue's defining scoping rule (a Job Offer
// can sit unreviewed indefinitely) and the contrast with the Content Inbox,
// which drops articles with nothing pending.
func TestJobOfferHistoryUnmatchedAppearClearly(t *testing.T) {
	conn := newDB(t)
	offers := joboffer.NewRepo(conn)
	matches := jobmatch.NewRepo(conn)
	view := newView(conn)

	matched := seedOffer(t, offers, "https://jobs.example.com/matched", "Matched role")
	seedOffer(t, offers, "https://jobs.example.com/bare", "Bare role")
	seedMatch(t, matches, matched, "backend_engineer", jobmatch.FitStrong)

	got, err := view.JobOfferHistory(context.Background())
	if err != nil {
		t.Fatalf("JobOfferHistory: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected both offers (matched + unmatched), got %d", len(got))
	}

	// Newest-captured first: the bare offer was captured second, so it leads.
	byID := map[int64]JobOfferSummary{}
	for _, s := range got {
		byID[s.Offer.ID] = s
	}

	bare := byID[got[0].Offer.ID] // captured last → first in the list
	if bare.Matched {
		t.Fatalf("bare offer should be unmatched, got matched with topFit %q", bare.TopFitLevel)
	}
	if bare.TopVariant != "" || bare.TopFitLevel != "" {
		t.Fatalf("unmatched offer should carry no match glance, got variant %q fit %q", bare.TopVariant, bare.TopFitLevel)
	}

	m := byID[matched]
	if !m.Matched {
		t.Fatal("matched offer should report Matched=true")
	}
	if m.TopVariant != "backend_engineer" {
		t.Errorf("matched offer topVariant = %q, want backend_engineer", m.TopVariant)
	}
	if m.TopFitLevel != jobmatch.FitStrong {
		t.Errorf("matched offer topFitLevel = %q, want strong", m.TopFitLevel)
	}
	if m.MatchedAt.IsZero() {
		t.Error("matched offer should carry the Match timestamp")
	}
}

// TestJobOfferHistoryUsesMostRecentMatch confirms the glance reflects the MOST
// RECENT Match's top fit, not an earlier one: a re-Match with a different
// top Variant must win, keeping history honest (the older Match is untouched on
// disk but the browse list leads with the latest judgment).
func TestJobOfferHistoryUsesMostRecentMatch(t *testing.T) {
	conn := newDB(t)
	offers := joboffer.NewRepo(conn)
	matches := jobmatch.NewRepo(conn)
	view := newView(conn)

	offer := seedOffer(t, offers, "https://jobs.example.com/rerun", "Re-matched role")
	// First Match ranks backend #1 (strong); a later Match flips the top to
	// platform (weak). Both run within the same second, so the store's id DESC
	// tiebreaker makes the second Match the "most recent" — exactly the ordering
	// the view relies on.
	seedMatch(t, matches, offer, "backend_engineer", jobmatch.FitStrong)
	seedMatch(t, matches, offer, "platform_engineer", jobmatch.FitWeak)

	got, err := view.JobOfferHistory(context.Background())
	if err != nil {
		t.Fatalf("JobOfferHistory: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 offer, got %d", len(got))
	}
	s := got[0]
	if !s.Matched {
		t.Fatal("expected the offer to be matched")
	}
	if s.TopVariant != "platform_engineer" {
		t.Errorf("topVariant = %q, want platform_engineer (most recent match)", s.TopVariant)
	}
	if s.TopFitLevel != jobmatch.FitWeak {
		t.Errorf("topFitLevel = %q, want weak (most recent match)", s.TopFitLevel)
	}
}

// TestJobOfferHistoryEmptyReturnsNonNil confirms an empty store yields an empty
// (non-nil) slice, so the handler serializes a JSON array, not null — the same
// guarantee the other list reads give.
func TestJobOfferHistoryEmptyReturnsNonNil(t *testing.T) {
	view := newView(newDB(t))
	got, err := view.JobOfferHistory(context.Background())
	if err != nil {
		t.Fatalf("JobOfferHistory: %v", err)
	}
	if got == nil {
		t.Fatal("expected a non-nil empty slice, got nil")
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 offers, got %d", len(got))
	}
}

// --- Job Application tracker (issue 008) --------------------------------
//
// These tests cover the cross-module join the tracker is built over: every Job
// Application, most recently active first, each paired with its parent Job
// Offer's identity. They reuse the same real-repo harness as the Job Offer
// browse tests, now exercising the job-application store's ListAll joined to
// the job-offer reader through the view.

// seedApplication captures a Job Offer (title/company set) and creates a Job
// Application for the chosen Variant, returning both so a test can assert the
// join. It is the tracker test's counterpart to the browse tests' seedOffer.
func seedApplication(
	t *testing.T,
	offers joboffer.Writer,
	apps jobapplication.Store,
	url, title, company, variant string,
) (jobapplication.JobApplication, joboffer.JobOffer) {
	t.Helper()
	o, err := offers.Upsert(context.Background(), joboffer.UpsertInput{URL: url, Title: title, Company: company})
	if err != nil {
		t.Fatalf("upsert offer %s: %v", url, err)
	}
	app, err := apps.Create(context.Background(), o.ID, variant, "Drafted cover letter.", "/fake/"+variant+".pdf")
	if err != nil {
		t.Fatalf("create application for offer %d: %v", o.ID, err)
	}
	return app, o
}

// TestJobApplicationsJoinsParentOfferIdentity is the headline tracker contract:
// every Job Application is paired with its parent Job Offer's identity
// (title/company), the chosen Variant, and the current Status. Each row is the
// join of two modules' reader interfaces through the view, so this proves the
// composition seam end to end against real tables.
func TestJobApplicationsJoinsParentOfferIdentity(t *testing.T) {
	conn := newDB(t)
	offers := joboffer.NewRepo(conn)
	apps := jobapplication.NewRepo(conn)
	view := newView(conn)

	seedApplication(t, offers, apps, "https://jobs.example.com/a", "Senior Backend Engineer", "Acme", "backend_engineer")
	seedApplication(t, offers, apps, "https://jobs.example.com/b", "Staff Platform Engineer", "Globex", "platform_engineer")

	got, err := view.JobApplications(context.Background())
	if err != nil {
		t.Fatalf("JobApplications: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 applications, got %d", len(got))
	}

	byVariant := map[string]JobApplicationSummary{}
	for _, s := range got {
		byVariant[s.Application.Variant] = s
	}

	be := byVariant["backend_engineer"]
	if be.Offer.Title != "Senior Backend Engineer" {
		t.Errorf("backend application offer title = %q, want Senior Backend Engineer", be.Offer.Title)
	}
	if be.Offer.Company != "Acme" {
		t.Errorf("backend application offer company = %q, want Acme", be.Offer.Company)
	}
	if be.Application.Status != jobapplication.StatusDrafted {
		t.Errorf("backend application status = %q, want drafted", be.Application.Status)
	}

	pe := byVariant["platform_engineer"]
	if pe.Offer.Title != "Staff Platform Engineer" || pe.Offer.Company != "Globex" {
		t.Errorf("platform application joined wrong offer identity: title=%q company=%q", pe.Offer.Title, pe.Offer.Company)
	}
	// The join wires the right offer to the right application (no cross-wiring):
	// the platform application's parent is its own offer, not the backend one.
	if pe.Application.JobOfferID == be.Application.JobOfferID {
		t.Fatal("the two applications should attach to distinct job offers")
	}
	if pe.Offer.ID != pe.Application.JobOfferID {
		t.Errorf("platform application joined offer id %d but its application references %d", pe.Offer.ID, pe.Application.JobOfferID)
	}
}

// TestJobApplicationsIncludesDrafted confirms applications still at Drafted are
// not filtered out — they are real commitments being tracked, the issue's
// defining scoping rule. Contrast with the Content Inbox, which drops articles
// with no pending work; the tracker keeps every application regardless of
// status, including the just-created Drafted one.
func TestJobApplicationsIncludesDrafted(t *testing.T) {
	conn := newDB(t)
	offers := joboffer.NewRepo(conn)
	apps := jobapplication.NewRepo(conn)
	view := newView(conn)

	app, _ := seedApplication(t, offers, apps, "https://jobs.example.com/drafted", "Role", "Co", "backend_engineer")

	got, err := view.JobApplications(context.Background())
	if err != nil {
		t.Fatalf("JobApplications: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected the Drafted application to appear, got %d rows", len(got))
	}
	if got[0].Application.ID != app.ID {
		t.Errorf("id = %d, want %d", got[0].Application.ID, app.ID)
	}
	if got[0].Application.Status != jobapplication.StatusDrafted {
		t.Errorf("status = %q, want drafted", got[0].Application.Status)
	}
}

// TestJobApplicationsMostRecentActivityFirst confirms the tracker orders by
// most recent activity: created within the same second, the id DESC tiebreaker
// yields newest id first (C, B, A). Advancing an older application's status
// bumps its updated_at past the newer ones, moving it to the front on the next
// read — the recency-of-progress ordering the worklist is built over.
func TestJobApplicationsMostRecentActivityFirst(t *testing.T) {
	conn := newDB(t)
	offers := joboffer.NewRepo(conn)
	apps := jobapplication.NewRepo(conn)
	view := newView(conn)

	a, _ := seedApplication(t, offers, apps, "https://jobs.example.com/o1", "A", "CoA", "backend_engineer")
	b, _ := seedApplication(t, offers, apps, "https://jobs.example.com/o2", "B", "CoB", "platform_engineer")
	c, _ := seedApplication(t, offers, apps, "https://jobs.example.com/o3", "C", "CoC", "backend_engineer")

	// All created within the same second → id DESC: c, b, a.
	got, err := view.JobApplications(context.Background())
	if err != nil {
		t.Fatalf("JobApplications: %v", err)
	}
	want := []int64{c.ID, b.ID, a.ID}
	for i, s := range got {
		if s.Application.ID != want[i] {
			t.Fatalf("position %d: got id %d, want %d", i, s.Application.ID, want[i])
		}
	}

	// Advance the OLDEST application's status and force a strictly-later timestamp
	// (CURRENT_TIMESTAMP has second granularity) so it must lead the next read.
	if _, err := apps.UpdateStatus(context.Background(), a.ID, jobapplication.StatusApplied); err != nil {
		t.Fatalf("advance status: %v", err)
	}
	if _, err := conn.ExecContext(context.Background(),
		`UPDATE job_applications SET updated_at = datetime('now', '+2 seconds') WHERE id = ?`,
		a.ID,
	); err != nil {
		t.Fatalf("bump timestamp: %v", err)
	}

	got, err = view.JobApplications(context.Background())
	if err != nil {
		t.Fatalf("JobApplications after status change: %v", err)
	}
	if got[0].Application.ID != a.ID {
		t.Fatalf("expected the status-advanced application (id %d) first, got id %d", a.ID, got[0].Application.ID)
	}
	if got[0].Application.Status != jobapplication.StatusApplied {
		t.Errorf("leading application status = %q, want applied", got[0].Application.Status)
	}
}

// TestJobApplicationsEmptyReturnsNonNil confirms an empty store yields an empty
// (non-nil) slice, so the handler serializes a JSON array, not null — the same
// guarantee the other list reads give.
func TestJobApplicationsEmptyReturnsNonNil(t *testing.T) {
	view := newView(newDB(t))
	got, err := view.JobApplications(context.Background())
	if err != nil {
		t.Fatalf("JobApplications: %v", err)
	}
	if got == nil {
		t.Fatal("expected a non-nil empty slice, got nil")
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 applications, got %d", len(got))
	}
}
