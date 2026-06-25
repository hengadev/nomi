package jobmatch

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"nomi/internal/shared/db"
)

// newDB opens a fresh SQLite file under the test temp dir and applies the
// canonical schema, so repository tests run against real tables (per the PRD
// testing decision: tempfile, not :memory:). It closes the connection when the
// test finishes. Mirrors internal/joboffer's repo-test helper.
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

// rankedCandidates builds a deterministic, ranked Candidate list of length n
// for repo tests: names v1..vN, cycling fit levels, one-line rationales. Rank
// is set 1..N so the Store stores a realistic ranked list.
func rankedCandidates(n int) []Candidate {
	levels := []FitLevel{FitStrong, FitModerate, FitWeak}
	out := make([]Candidate, n)
	for i := range out {
		out[i] = Candidate{
			Rank:      i + 1,
			Variant:   "v" + strconv.Itoa(i+1),
			FitLevel:  levels[i%len(levels)],
			Rationale: "why v" + strconv.Itoa(i+1),
		}
	}
	return out
}

// insertJobOffer writes a minimal job_offers row directly, so Match rows have a
// valid foreign key to attach to without depending on the joboffer module.
func insertJobOffer(t *testing.T, conn *sql.DB, url string) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRowContext(context.Background(),
		`INSERT INTO job_offers (url) VALUES (?) RETURNING id`, url,
	).Scan(&id); err != nil {
		t.Fatalf("insert job offer: %v", err)
	}
	return id
}

// TestCreatePersistsMatchAndCandidates is the persistence contract: Create
// inserts a Match row and every one of its Candidates inside one transaction,
// returning the persisted Match with assigned ids/timestamps and the Candidates
// in rank order carrying their DB ids.
func TestCreatePersistsMatchAndCandidates(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)

	result, err := repo.Create(ctx, insertJobOffer(t, conn, "https://j.example/persist"), rankedCandidates(3))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.Match.ID == 0 {
		t.Fatalf("match = %+v", result.Match)
	}
	if result.Match.CreatedAt.IsZero() {
		t.Error("expected a non-zero created_at")
	}
	if len(result.Candidates) != 3 {
		t.Fatalf("expected 3 candidates, got %d", len(result.Candidates))
	}
	for i, c := range result.Candidates {
		if c.ID == 0 || c.MatchID != result.Match.ID {
			t.Errorf("candidate %d not linked: %+v", i, c)
		}
		if c.Rank != i+1 {
			t.Errorf("candidate %d rank = %d, want %d", i, c.Rank, i+1)
		}
		if !c.FitLevel.Valid() {
			t.Errorf("candidate %d fit level %q invalid", i, c.FitLevel)
		}
		if c.CreatedAt.IsZero() {
			t.Errorf("candidate %d has no created_at", i)
		}
	}

	// Exactly one match row and three candidate rows on disk.
	var matchCount, candCount int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM job_offer_matches WHERE job_offer_id = ?`, result.Match.JobOfferID).Scan(&matchCount); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM job_offer_match_candidates WHERE match_id = ?`, result.Match.ID).Scan(&candCount); err != nil {
		t.Fatal(err)
	}
	if matchCount != 1 || candCount != 3 {
		t.Fatalf("on disk: matches=%d candidates=%d, want 1 and 3", matchCount, candCount)
	}
}

// TestCreateRejectsZeroCandidates confirms the all-or-nothing guard: a Match
// with no Candidates is not a meaningful record and is not persisted.
func TestCreateRejectsZeroCandidates(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))
	if _, err := repo.Create(ctx, 1, nil); err == nil {
		t.Fatal("expected an error creating a match with no candidates")
	}
}

// TestListByJobOfferNewestFirst is the ordering contract for the matches-list
// endpoint: Matches come back most-recent first, each with its Candidates
// nested in rank order. Created with the same second-level timestamp, the id
// DESC tiebreaker keeps the order deterministic.
func TestListByJobOfferNewestFirst(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)

	offr := insertJobOffer(t, conn, "https://j.example/list")
	first, err := repo.Create(ctx, offr, rankedCandidates(2))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // advance CURRENT_TIMESTAMP's 1s resolution
	second, err := repo.Create(ctx, offr, rankedCandidates(3))
	if err != nil {
		t.Fatal(err)
	}

	got, err := repo.ListByJobOffer(ctx, offr)
	if err != nil {
		t.Fatalf("ListByJobOffer: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 matches, got %d", len(got))
	}
	if got[0].Match.ID != second.Match.ID {
		t.Errorf("expected newest match (id %d) first, got id %d", second.Match.ID, got[0].Match.ID)
	}
	if got[1].Match.ID != first.Match.ID {
		t.Errorf("expected older match (id %d) second, got id %d", first.Match.ID, got[1].Match.ID)
	}
	// Each match's candidates are nested in rank order.
	if len(got[0].Candidates) != 3 {
		t.Fatalf("newest match candidates = %d, want 3", len(got[0].Candidates))
	}
	for i, c := range got[0].Candidates {
		if c.Rank != i+1 {
			t.Errorf("newest match candidate %d rank = %d, want %d", i, c.Rank, i+1)
		}
	}
}

// TestListByJobOfferEmptyReturnsNonNil confirms a Job Offer with no Matches
// yields an empty (non-nil) slice, so the handler serializes [] not null.
func TestListByJobOfferEmptyReturnsNonNil(t *testing.T) {
	ctx := context.Background()
	repo := NewRepo(newDB(t))
	got, err := repo.ListByJobOffer(ctx, 42)
	if err != nil {
		t.Fatalf("ListByJobOffer: %v", err)
	}
	if got == nil {
		t.Fatal("expected a non-nil empty slice, got nil")
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 matches, got %d", len(got))
	}
}

// TestListByJobOfferIsolatesByOffer confirms Matches are scoped to their Job
// Offer: a Match created for offer A never appears when listing offer B.
func TestListByJobOfferIsolatesByOffer(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)
	offerA := insertJobOffer(t, conn, "https://j.example/iso-a")
	offerB := insertJobOffer(t, conn, "https://j.example/iso-b")
	if _, err := repo.Create(ctx, offerA, rankedCandidates(2)); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, offerB, rankedCandidates(1)); err != nil {
		t.Fatal(err)
	}
	a, err := repo.ListByJobOffer(ctx, offerA)
	if err != nil {
		t.Fatal(err)
	}
	b, err := repo.ListByJobOffer(ctx, offerB)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 1 || a[0].Match.JobOfferID != offerA {
		t.Fatalf("offer A matches = %+v", a)
	}
	if len(b) != 1 || b[0].Match.JobOfferID != offerB {
		t.Fatalf("offer B matches = %+v", b)
	}
}

// TestRerunCandidatesCoexist is the data-level half of the "re-Match coexists"
// acceptance criterion: two Creates for the same Job Offer produce two Match
// rows whose Candidate rows are all distinct and independently retrievable —
// nothing overwrites or deletes the first run's candidates.
func TestRerunCandidatesCoexist(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	repo := NewRepo(conn)

	offr := insertJobOffer(t, conn, "https://j.example/coexist")
	first, err := repo.Create(ctx, offr, rankedCandidates(3))
	if err != nil {
		t.Fatal(err)
	}
	second, err := repo.Create(ctx, offr, rankedCandidates(3))
	if err != nil {
		t.Fatal(err)
	}
	if first.Match.ID == second.Match.ID {
		t.Fatal("two creates must produce distinct match ids")
	}

	// All six candidate rows are present, partitioned by match_id.
	var total, firstCount, secondCount int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM job_offer_match_candidates`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM job_offer_match_candidates WHERE match_id = ?`, first.Match.ID).Scan(&firstCount); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM job_offer_match_candidates WHERE match_id = ?`, second.Match.ID).Scan(&secondCount); err != nil {
		t.Fatal(err)
	}
	if total != 6 || firstCount != 3 || secondCount != 3 {
		t.Fatalf("candidate rows: total=%d first=%d second=%d, want 6/3/3", total, firstCount, secondCount)
	}
}
