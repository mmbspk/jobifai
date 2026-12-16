package applicationinput

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func listingJob(id, listing string) JobRef {
	return JobRef{JobID: id, AttemptID: "attempt-" + id, Title: "Commerce", Employer: "Example", Link: listing, Source: "bot", Platform: "linkedin"}
}

func TestReconcileSubmittedAcrossInternalJobIDs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	store := f.coord.Store
	item := f.review(t, "Accept Commerce terms?", "Example")
	old := listingJob("old-internal-id", "https://www.linkedin.com/jobs/view/4492110714/?trk=old")
	ids, err := store.Open(ctx, "candidate", []Item{item}, old, false, time.Time{})
	require.NoError(t, err)
	require.Len(t, ids, 1)

	n, err := store.ReconcileSubmitted(ctx, "candidate", "linkedin", "https://linkedin.com/jobs/view/4492110714/?trk=new")
	require.NoError(t, err)
	require.Equal(t, 1, n)
	requests, err := store.List(ctx, "candidate")
	require.NoError(t, err)
	require.Empty(t, requests)
	var state string
	var revision int
	require.NoError(t, f.db.QueryRow(`SELECT state FROM application_input_jobs WHERE request_id=? AND job_id=?`, ids[0], old.JobID).Scan(&state))
	require.Equal(t, linkSubmitted, state)
	require.NoError(t, f.db.QueryRow(`SELECT revision FROM application_input_requests WHERE id=? AND closed_at IS NOT NULL`, ids[0]).Scan(&revision))
	require.Equal(t, 2, revision)
	n, err = store.ReconcileSubmitted(ctx, "candidate", "linkedin", old.Link)
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestReconcileSubmittedPreservesOtherListingsAndUsers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	store := f.coord.Store
	item := f.review(t, "Accept Commerce terms?", "Example")
	first := listingJob("first", "https://www.linkedin.com/jobs/view/4492110714/")
	second := listingJob("second", "https://www.linkedin.com/jobs/view/4492110715/")
	ids, err := store.Open(ctx, "candidate", []Item{item}, first, false, time.Time{})
	require.NoError(t, err)
	otherIDs, err := store.Open(ctx, "candidate", []Item{item}, second, false, time.Time{})
	require.NoError(t, err)
	require.Equal(t, ids, otherIDs)
	n, err := store.ReconcileSubmitted(ctx, "other", "linkedin", first.Link)
	require.NoError(t, err)
	require.Zero(t, n)
	n, err = store.ReconcileSubmitted(ctx, "candidate", "linkedin", first.Link)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	requests, err := store.List(ctx, "candidate")
	require.NoError(t, err)
	require.Len(t, requests, 1)
	require.Len(t, requests[0].Jobs, 1)
	require.Equal(t, second.JobID, requests[0].Jobs[0].JobID)
	n, err = store.ReconcileSubmitted(ctx, "candidate", "linkedin", second.Link)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	requests, err = store.List(ctx, "candidate")
	require.NoError(t, err)
	require.Empty(t, requests)
}

func TestReconcileRecordedSubmissionsRepairsOldCards(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	store := f.coord.Store
	item := f.review(t, "Accept Commerce terms?", "Example")
	old := listingJob("old", "https://www.linkedin.com/jobs/view/4492110714/?trk=old")
	_, err := store.Open(ctx, "candidate", []Item{item}, old, false, time.Time{})
	require.NoError(t, err)
	_, err = f.db.Exec(`INSERT INTO jobs_applied(id,user_id,platform,company,role,link) VALUES(?,?,?,?,?,?)`, "new", "candidate", "linkedin", "Example", "Commerce", "https://www.linkedin.com/jobs/view/4492110714/?trk=new")
	require.NoError(t, err)
	n, err := store.ReconcileRecordedSubmissions(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	requests, err := store.List(ctx, "candidate")
	require.NoError(t, err)
	require.Empty(t, requests)
}

func TestReconcileRecordedAlreadyAppliedOutcome(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	store := f.coord.Store
	item := f.review(t, "Accept Commerce terms?", "Example")
	old := listingJob("old", "https://www.linkedin.com/jobs/view/4492110714/")
	_, err := store.Open(ctx, "candidate", []Item{item}, old, false, time.Time{})
	require.NoError(t, err)
	_, err = f.db.Exec(`INSERT INTO apply_attempts(id,user_id,platform,job_id,url,entry_point,engine,outcome,stage,started_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, "new-attempt", "candidate", "linkedin", "new", "https://www.linkedin.com/jobs/view/4492110714/?trk=new", "bot", "adaptive", "already_applied", "classification", time.Now().UTC().Format(time.RFC3339))
	require.NoError(t, err)
	n, err := store.ReconcileRecordedSubmissions(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
}

func TestReconcileSubmittedClosesEveryQuestionForListing(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	store := f.coord.Store
	items := []Item{
		f.review(t, "Accept Commerce terms?", "Example"),
		f.review(t, "Confirm your licence?", "Example"),
	}
	old := listingJob("old", "https://www.linkedin.com/jobs/view/4492110714/")
	ids, err := store.Open(ctx, "candidate", items, old, false, time.Time{})
	require.NoError(t, err)
	require.Len(t, ids, 2)
	n, err := store.ReconcileSubmitted(ctx, "candidate", "linkedin", old.Link)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	requests, err := store.List(ctx, "candidate")
	require.NoError(t, err)
	require.Empty(t, requests)
}
