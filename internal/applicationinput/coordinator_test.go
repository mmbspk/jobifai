package applicationinput

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/config"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
)

type fixture struct {
	db      *sql.DB
	answers *applicationanswers.Service
	cfg     *config.Store
	coord   *Coordinator
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	database, err := appdb.Open(filepath.Join(t.TempDir(), "input.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	_, err = database.Exec(`INSERT INTO users(id,email,password_hash) VALUES('candidate','candidate@fixture.test','fixture'),('other','other@fixture.test','fixture')`)
	require.NoError(t, err)
	cfg := config.NewStore(database)
	answers := applicationanswers.NewService(database, cfg)
	answers.Knowledge = nil
	coord := NewCoordinator(&Store{DB: database}, answers, cfg)
	coord.window = time.Minute
	return &fixture{db: database, answers: answers, cfg: cfg, coord: coord}
}

// review records a required question like the bot does and returns its item.
func (f *fixture) review(t *testing.T, question, employer string) Item {
	t.Helper()
	user := "candidate"
	var profile domain.ResumeProfile
	if err := f.cfg.Get(user, "resume_profile", &profile); err != nil {
		require.ErrorIs(t, err, domain.ErrNotFound)
	}
	field := &domain.ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}, Required: true}
	e := domain.ApplicationAnswerEncounter{ID: uuid.NewString(), Question: question, Status: "required", FieldSignature: "sig:" + question, Platform: "linkedin", Employer: employer, ProfileRevision: applicationanswers.ProfileRevision(&profile), UseStatus: "not_used", Reason: domain.ApplicationAnswerMissingFactReason, Field: field, Evidence: []string{"Saved: works in the field"}}
	id, err := f.answers.RecordEncounter(context.Background(), user, e)
	require.NoError(t, err)
	return Item{ReviewID: id, Kind: domain.ApplicationInputMissingInformation, Question: question, Reason: "This application needs information that is not in your profile yet.", Field: field, EmployerScope: employer, Platform: "linkedin"}
}

func job(id string) JobRef {
	return JobRef{JobID: id, AttemptID: "attempt-" + id, Title: "Role " + id, Employer: "Acme Ltd", Link: "https://example.test/" + id, Source: domain.ApplicationInputSourceBot, Platform: "linkedin"}
}

type awaited struct {
	result WaitResult
	err    error
}

func (f *fixture) await(ctx context.Context, user string, j JobRef, items ...Item) <-chan awaited {
	out := make(chan awaited, 1)
	go func() {
		r, err := f.coord.Await(ctx, WaitRequest{UserID: user, Job: j, Items: items, Live: true})
		out <- awaited{r, err}
	}()
	return out
}

func (f *fixture) waitLive(t *testing.T, user string, n int) {
	t.Helper()
	require.Eventually(t, func() bool {
		if f.coord.LiveCount(user) != n {
			return false
		}
		var persisted int
		err := f.db.QueryRow(`SELECT COUNT(DISTINCT job_id) FROM application_input_jobs WHERE user_id=? AND live=1`, user).Scan(&persisted)
		return err == nil && persisted >= n
	}, 5*time.Second, 5*time.Millisecond)
}

func (f *fixture) only(t *testing.T, user string) domain.ApplicationInputRequest {
	t.Helper()
	items, err := f.coord.List(context.Background(), user)
	require.NoError(t, err)
	require.Len(t, items, 1)
	return items[0]
}

func receive(t *testing.T, ch <-chan awaited) awaited {
	t.Helper()
	select {
	case got := <-ch:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not end")
	}
	return awaited{}
}

func TestAnswerResumesTheWaitingApplication(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Do you hold a current licence?", "Acme")
	done := f.await(context.Background(), "candidate", job("j1"), item)
	f.waitLive(t, "candidate", 1)

	summary, err := f.coord.Summary(context.Background(), "candidate")
	require.NoError(t, err)
	require.Equal(t, domain.ApplicationInputSummary{Waiting: 1}, summary)
	req := f.only(t, "candidate")
	require.Equal(t, domain.ApplicationInputWaiting, req.State)
	require.True(t, req.Live)
	require.NotEmpty(t, req.Deadline)
	require.NotNil(t, req.SecondsLeft)
	require.Greater(t, *req.SecondsLeft, 0)
	require.LessOrEqual(t, *req.SecondsLeft, 60)
	require.Equal(t, []string{"Yes", "No"}, req.Field.Options)
	require.Equal(t, []string{"Saved: works in the field"}, req.Evidence)
	require.Len(t, req.Jobs, 1)
	require.Equal(t, "Acme Ltd", req.Jobs[0].Employer)

	answered, err := f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision})
	require.NoError(t, err)
	require.Equal(t, domain.ApplicationInputAnswered, answered.State)
	got := receive(t, done)
	require.NoError(t, got.err)
	require.Equal(t, Resume, got.result.Outcome)
	require.NoError(t, f.coord.Resumed(context.Background(), "candidate", "j1", got.result.RequestIDs))

	items, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Empty(t, items)
	var lifecycle string
	require.NoError(t, f.db.QueryRow(`SELECT lifecycle FROM application_answer_reviews WHERE id=?`, item.ReviewID).Scan(&lifecycle))
	require.Equal(t, "resolved", lifecycle)
	require.Equal(t, 0, f.coord.LiveCount("candidate"))
}

func TestAnswerValidationAndRevision(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Are you able to work weekends?", "Acme")
	_, err := f.coord.Await(context.Background(), WaitRequest{UserID: "candidate", Job: job("j1"), Items: []Item{item}})
	require.NoError(t, err)
	req := f.only(t, "candidate")
	require.Equal(t, domain.ApplicationInputDeferred, req.State)
	require.False(t, req.Live)
	require.Nil(t, req.SecondsLeft)

	_, err = f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Maybe", Revision: req.Revision})
	require.ErrorIs(t, err, domain.ErrInvalidAnswerField)
	_, err = f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision + 1})
	require.ErrorIs(t, err, ErrConflict)
	_, err = f.coord.Answer(context.Background(), "other", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision})
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = f.coord.Skip(context.Background(), "other", req.ID, req.Revision)
	require.ErrorIs(t, err, domain.ErrNotFound)
	// Nothing changed after the rejected answers.
	require.Equal(t, req.Revision, f.only(t, "candidate").Revision)

	out, err := f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision})
	require.NoError(t, err)
	require.Equal(t, domain.ApplicationInputAnswered, out.State)
	// Answered and not retried: listed as ready to retry, not counted as blocking.
	require.Equal(t, domain.ApplicationInputAnswered, f.only(t, "candidate").State)
	summary, err := f.coord.Summary(context.Background(), "candidate")
	require.NoError(t, err)
	require.Equal(t, 0, summary.Deferred)
	_, err = f.coord.Skip(context.Background(), "candidate", out.ID, out.Revision)
	require.ErrorIs(t, err, ErrConflict)
}

func TestTimeoutDefersAndAnswerAfterwardWaitsForRetry(t *testing.T) {
	f := newFixture(t)
	f.coord.window = 30 * time.Millisecond
	item := f.review(t, "Can you travel overnight?", "Acme")
	got := receive(t, f.await(context.Background(), "candidate", job("j1"), item))
	require.NoError(t, got.err)
	require.Equal(t, Deferred, got.result.Outcome)
	require.Equal(t, ReasonTimeout, got.result.Reason)
	req := f.only(t, "candidate")
	require.Equal(t, domain.ApplicationInputDeferred, req.State)
	require.False(t, req.Live)
	require.Empty(t, req.Deadline)
	summary, err := f.coord.Summary(context.Background(), "candidate")
	require.NoError(t, err)
	require.Equal(t, domain.ApplicationInputSummary{Deferred: 1}, summary)

	// The timer ends the live slot, not the saved question: the same revision answers it.
	out, err := f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "No", Revision: req.Revision})
	require.NoError(t, err)
	require.Equal(t, domain.ApplicationInputAnswered, out.State)

	var queued []string
	n, err := f.coord.Retry(context.Background(), "candidate", out.ID, out.Revision, func(_ context.Context, _ *sql.Tx, _ string, jobID string) error {
		queued = append(queued, jobID)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []string{"j1"}, queued)
	items, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Empty(t, items)
}

func TestRetryNeedsSavedInformationAndAQueuedJob(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Do you have a vehicle?", "Acme")
	_, err := f.coord.Await(context.Background(), WaitRequest{UserID: "candidate", Job: job("j1"), Items: []Item{item}})
	require.NoError(t, err)
	req := f.only(t, "candidate")
	_, err = f.coord.Retry(context.Background(), "candidate", req.ID, req.Revision, nil)
	require.ErrorIs(t, err, ErrConflict)

	out, err := f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision})
	require.NoError(t, err)
	_, err = f.coord.Retry(context.Background(), "candidate", out.ID, out.Revision, func(context.Context, *sql.Tx, string, string) error { return ErrNotQueued })
	require.ErrorIs(t, err, ErrNotQueued)
	// Rolled back: still listed with the same revision.
	require.Equal(t, out.Revision, f.only(t, "candidate").Revision)
}

func TestRetryQueuesOneApplicationAfterAllQuestionsAreAnswered(t *testing.T) {
	f := newFixture(t)
	items := []Item{
		f.review(t, "How many years with JavaScript?", "Acme"),
		f.review(t, "How many years with Node.js?", "Acme"),
		f.review(t, "How many years with Python?", "Acme"),
	}
	_, err := f.coord.Await(context.Background(), WaitRequest{UserID: "candidate", Job: job("j1"), Items: items})
	require.NoError(t, err)
	requests, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Len(t, requests, 3)
	first, err := f.coord.Answer(context.Background(), "candidate", requests[0].ID, AnswerRequest{Answer: "Yes", Revision: requests[0].Revision})
	require.NoError(t, err)
	_, err = f.coord.Retry(context.Background(), "candidate", first.ID, first.Revision, nil)
	require.ErrorIs(t, err, ErrAnswersPending)

	for _, req := range requests[1:] {
		_, err = f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision})
		require.NoError(t, err)
	}
	queued := 0
	enqueue := func(_ context.Context, tx *sql.Tx, _ string, jobID string) error {
		require.Equal(t, "j1", jobID)
		queued++
		_, err := tx.Exec(`INSERT INTO jobs_approved_queue(job_id,user_id,company,role,platform,link) VALUES('j1','candidate','Acme','Role','linkedin','https://example.test/j1')`)
		return err
	}
	n, err := f.coord.Retry(context.Background(), "candidate", first.ID, first.Revision, enqueue)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, 1, queued)
	open, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Empty(t, open, "one queued job closes all three question cards")
	var retried int
	require.NoError(t, f.db.QueryRow(`SELECT COUNT(*) FROM application_input_jobs WHERE user_id='candidate' AND job_id='j1' AND state='retried'`).Scan(&retried))
	require.Equal(t, 3, retried)
	// A second click from a stale card acknowledges the existing queue entry.
	n, err = f.coord.Retry(context.Background(), "candidate", requests[1].ID, requests[1].Revision+1, enqueue)
	require.NoError(t, err)
	require.Zero(t, n)
	require.Equal(t, 1, queued)
}

func TestRetryQueuesOneInternalJobForDuplicateListingIDs(t *testing.T) {
	f := newFixture(t)
	items := []Item{
		f.review(t, "How many years of experience do you have?", "Acme"),
		f.review(t, "Do you accept the role requirements?", "Acme"),
	}
	listing := "https://www.linkedin.com/jobs/view/4492110714/"
	oldJob := JobRef{JobID: "old-internal-id", Title: "Role", Employer: "Acme", Link: listing + "?trk=old", Source: "bot", Platform: "linkedin"}
	newJob := JobRef{JobID: "new-internal-id", Title: "Role", Employer: "Acme", Link: listing + "?trk=new", Source: "bot", Platform: "linkedin"}

	oldIDs, err := f.coord.Store.Open(context.Background(), "candidate", items, oldJob, false, time.Time{})
	require.NoError(t, err)
	newIDs, err := f.coord.Store.Open(context.Background(), "candidate", items, newJob, false, time.Time{})
	require.NoError(t, err)
	require.Equal(t, oldIDs, newIDs)

	requests, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Len(t, requests, 2)
	answered, err := f.coord.Answer(context.Background(), "candidate", requests[0].ID, AnswerRequest{Answer: "Yes", Revision: requests[0].Revision})
	require.NoError(t, err)
	for _, request := range requests[1:] {
		_, err = f.coord.Answer(context.Background(), "candidate", request.ID, AnswerRequest{Answer: "Yes", Revision: request.Revision})
		require.NoError(t, err)
	}

	var queuedIDs []string
	enqueue := func(_ context.Context, tx *sql.Tx, userID, jobID string) error {
		queuedIDs = append(queuedIDs, jobID)
		_, err := tx.Exec(`INSERT INTO jobs_approved_queue(job_id,user_id,company,role,platform,link) VALUES(?,?,?,?,?,?)`,
			jobID, userID, "Acme", "Role", "linkedin", listing)
		return err
	}
	n, err := f.coord.Retry(context.Background(), "candidate", answered.ID, answered.Revision, enqueue)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Len(t, queuedIDs, 1, "one internal ID should represent this verified listing")

	open, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Empty(t, open, "all question cards for both internal IDs should close")

	var retried int
	require.NoError(t, f.db.QueryRow(`SELECT COUNT(*) FROM application_input_jobs WHERE user_id='candidate' AND job_id IN ('old-internal-id','new-internal-id') AND state='retried'`).Scan(&retried))
	require.Equal(t, 4, retried, "both listing IDs should be reconciled across both questions")
}

func TestRetryReusesQueueEntryForDuplicateListingID(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Do you accept the role requirements?", "Acme")
	listing := "https://www.linkedin.com/jobs/view/4492110714/"
	oldJob := JobRef{JobID: "old-internal-id", Title: "Role", Employer: "Acme", Link: listing + "?trk=old", Source: "bot", Platform: "linkedin"}
	newJob := JobRef{JobID: "new-internal-id", Title: "Role", Employer: "Acme", Link: listing + "?trk=new", Source: "bot", Platform: "linkedin"}

	oldIDs, err := f.coord.Store.Open(context.Background(), "candidate", []Item{item}, oldJob, false, time.Time{})
	require.NoError(t, err)
	newIDs, err := f.coord.Store.Open(context.Background(), "candidate", []Item{item}, newJob, false, time.Time{})
	require.NoError(t, err)
	require.Equal(t, oldIDs, newIDs)
	request := f.only(t, "candidate")
	answered, err := f.coord.Answer(context.Background(), "candidate", request.ID, AnswerRequest{Answer: "Yes", Revision: request.Revision})
	require.NoError(t, err)

	_, err = f.db.Exec(`INSERT INTO jobs_approved_queue(job_id,user_id,company,role,platform,link) VALUES(?,?,?,?,?,?)`,
		oldJob.JobID, "candidate", "Acme", "Role", "linkedin", oldJob.Link)
	require.NoError(t, err)
	enqueueCalls := 0
	n, err := f.coord.Retry(context.Background(), "candidate", answered.ID, answered.Revision, func(context.Context, *sql.Tx, string, string) error {
		enqueueCalls++
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Zero(t, enqueueCalls, "the matching listing is already queued under its previous internal ID")

	open, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Empty(t, open)
	var queueCount int
	require.NoError(t, f.db.QueryRow(`SELECT COUNT(*) FROM jobs_approved_queue WHERE user_id='candidate'`).Scan(&queueCount))
	require.Equal(t, 1, queueCount)
}

func TestLaterAndSkip(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Will you consent to a background check?", "Acme")
	done := f.await(context.Background(), "candidate", job("j1"), item)
	f.waitLive(t, "candidate", 1)
	req := f.only(t, "candidate")
	later, err := f.coord.Later(context.Background(), "candidate", req.ID, req.Revision)
	require.NoError(t, err)
	require.Equal(t, domain.ApplicationInputDeferred, later.State)
	got := receive(t, done)
	require.Equal(t, Deferred, got.result.Outcome)
	require.Equal(t, ReasonLater, got.result.Reason)
	require.Equal(t, 0, f.coord.LiveCount("candidate"))

	// A later job links to the same deferred request, and skip works while waiting.
	done = f.await(context.Background(), "candidate", job("j2"), item)
	f.waitLive(t, "candidate", 1)
	req = f.only(t, "candidate")
	require.Equal(t, later.ID, req.ID)
	require.Len(t, req.Jobs, 2)
	_, err = f.coord.Skip(context.Background(), "candidate", req.ID, req.Revision)
	require.NoError(t, err)
	got = receive(t, done)
	require.Equal(t, Skipped, got.result.Outcome)
	items, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Empty(t, items)
	var states int
	require.NoError(t, f.db.QueryRow(`SELECT COUNT(*) FROM application_input_jobs WHERE request_id=? AND state='skipped' AND live=0`, req.ID).Scan(&states))
	require.Equal(t, 2, states)
}

func TestOneAnswerResumesEveryLinkedApplication(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Are you available for shift work?", "Acme")
	first := f.await(context.Background(), "candidate", job("j1"), item)
	f.waitLive(t, "candidate", 1)
	before := f.only(t, "candidate")
	second := f.await(context.Background(), "candidate", job("j2"), item)
	f.waitLive(t, "candidate", 2)
	_, stale := f.coord.Answer(t.Context(), "candidate", before.ID, AnswerRequest{Answer: "Yes", Revision: before.Revision})
	require.ErrorIs(t, stale, ErrConflict)
	req := f.only(t, "candidate")
	require.Len(t, req.Jobs, 2)
	_, err := f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision})
	require.NoError(t, err)
	for _, ch := range []<-chan awaited{first, second} {
		got := receive(t, ch)
		require.Equal(t, Resume, got.result.Outcome)
	}
	require.NoError(t, f.coord.Resumed(context.Background(), "candidate", "j1", []string{req.ID}))
	require.Len(t, f.only(t, "candidate").Jobs, 1, "still open until the second application resumes")
	require.NoError(t, f.coord.Resumed(context.Background(), "candidate", "j2", []string{req.ID}))
	items, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Empty(t, items)
}

func TestIncompatibleScopesStaySeparate(t *testing.T) {
	f := newFixture(t)
	acme := f.review(t, "Do you consent to a recorded interview?", "Acme")
	globex := f.review(t, "Do you consent to a recorded interview?", "Globex")
	require.NotEqual(t, acme.ReviewID, globex.ReviewID)
	_, err := f.coord.Await(context.Background(), WaitRequest{UserID: "candidate", Job: job("j1"), Items: []Item{acme}})
	require.NoError(t, err)
	_, err = f.coord.Await(context.Background(), WaitRequest{UserID: "candidate", Job: job("j2"), Items: []Item{globex}})
	require.NoError(t, err)
	items, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.Len(t, items, 2)
	out, err := f.coord.Answer(context.Background(), "candidate", items[0].ID, AnswerRequest{Answer: "Yes", Revision: items[0].Revision})
	require.NoError(t, err)
	require.Equal(t, domain.ApplicationInputAnswered, out.State)
	other, err := f.coord.Store.Get(context.Background(), "candidate", items[1].ID)
	require.NoError(t, err)
	require.Equal(t, domain.ApplicationInputDeferred, other.State, "answering one employer's permission never answers another's")
}

func TestCeilingPausesIntakeAndResumesWhenASlotFrees(t *testing.T) {
	f := newFixture(t)
	var waits []<-chan awaited
	var items []Item
	for i := 0; i < 3; i++ {
		item := f.review(t, fmt.Sprintf("Question %d?", i), "Acme")
		items = append(items, item)
		waits = append(waits, f.await(context.Background(), "candidate", job(fmt.Sprintf("j%d", i)), item))
	}
	f.waitLive(t, "candidate", 3)
	require.True(t, f.coord.IntakePaused("candidate"))
	require.False(t, f.coord.IntakePaused("other"), "the ceiling is per user")
	summary, err := f.coord.Summary(context.Background(), "candidate")
	require.NoError(t, err)
	require.True(t, summary.IntakePaused)

	// A fourth application found while at the ceiling is deferred, not held.
	extra := f.review(t, "Question extra?", "Acme")
	got, err := f.coord.Await(context.Background(), WaitRequest{UserID: "candidate", Job: job("j9"), Items: []Item{extra}, Live: true})
	require.NoError(t, err)
	require.Equal(t, Deferred, got.Outcome)
	require.Equal(t, ReasonCapacity, got.Reason)

	admitted := make(chan error, 1)
	go func() { admitted <- f.coord.AwaitIntake(context.Background(), "candidate") }()
	select {
	case <-admitted:
		t.Fatal("intake must wait at the ceiling")
	case <-time.After(50 * time.Millisecond):
	}
	list, err := f.coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	var target domain.ApplicationInputRequest
	for _, r := range list {
		if r.ReviewID == items[0].ReviewID {
			target = r
		}
	}
	_, err = f.coord.Answer(context.Background(), "candidate", target.ID, AnswerRequest{Answer: "Yes", Revision: target.Revision})
	require.NoError(t, err)
	select {
	case err := <-admitted:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("intake did not resume after a slot freed")
	}
	require.Equal(t, Resume, receive(t, waits[0]).result.Outcome)
	f.coord.ReleaseUser("candidate")
	for _, ch := range waits[1:] {
		got := receive(t, ch)
		require.Equal(t, Deferred, got.result.Outcome)
		require.Equal(t, ReasonStopped, got.result.Reason)
	}
	require.Equal(t, 0, f.coord.LiveCount("candidate"))
}

func TestCapacityBoundsTheCeiling(t *testing.T) {
	f := newFixture(t)
	f.coord.Capacity = 1
	item := f.review(t, "Question?", "Acme")
	done := f.await(context.Background(), "candidate", job("j1"), item)
	f.waitLive(t, "candidate", 1)
	require.True(t, f.coord.IntakePaused("candidate"))
	f.coord.ReleaseUser("candidate")
	receive(t, done)
}

func TestStopAndRestartTurnLiveWaitsIntoDeferrals(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Question?", "Acme")
	ctx, cancel := context.WithCancel(context.Background())
	done := f.await(ctx, "candidate", job("j1"), item)
	f.waitLive(t, "candidate", 1)
	cancel()
	got := receive(t, done)
	require.Equal(t, Deferred, got.result.Outcome)
	require.Equal(t, ReasonStopped, got.result.Reason)
	req := f.only(t, "candidate")
	require.Equal(t, domain.ApplicationInputDeferred, req.State)
	require.False(t, req.Live)

	// A process that died while holding a tab leaves a live row behind.
	other := f.review(t, "Another question?", "Acme")
	_, err := f.coord.Store.Open(context.Background(), "candidate", []Item{other}, job("j2"), true, time.Now().Add(time.Minute))
	require.NoError(t, err)
	n, err := f.coord.Store.ReleaseAllLive(context.Background())
	require.NoError(t, err)
	require.Equal(t, int64(1), n)
	summary, err := f.coord.Summary(context.Background(), "candidate")
	require.NoError(t, err)
	require.Equal(t, domain.ApplicationInputSummary{Deferred: 2}, summary)
}

func TestConfirmingTheReviewInSettingsResumes(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Question?", "Acme")
	done := f.await(context.Background(), "candidate", job("j1"), item)
	f.waitLive(t, "candidate", 1)
	review, err := f.answers.GetReview(context.Background(), "candidate", item.ReviewID)
	require.NoError(t, err)
	_, err = f.answers.Confirm(context.Background(), "candidate", item.ReviewID, domain.ApplicationAnswerConfirmation{Answer: "No", Revision: review.Revision})
	require.NoError(t, err)
	f.coord.ReviewConfirmed(context.Background(), "candidate", item.ReviewID)
	require.Equal(t, Resume, receive(t, done).result.Outcome)
}

func TestDeferredRequestResolvedElsewhereIsReadyToRetry(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Question?", "Acme")
	_, err := f.coord.Await(context.Background(), WaitRequest{UserID: "candidate", Job: job("j1"), Items: []Item{item}})
	require.NoError(t, err)
	review, err := f.answers.GetReview(context.Background(), "candidate", item.ReviewID)
	require.NoError(t, err)
	_, err = f.answers.Confirm(context.Background(), "candidate", item.ReviewID, domain.ApplicationAnswerConfirmation{Answer: "Yes", Revision: review.Revision})
	require.NoError(t, err)
	req := f.only(t, "candidate")
	require.Equal(t, domain.ApplicationInputAnswered, req.State)
	summary, err := f.coord.Summary(context.Background(), "candidate")
	require.NoError(t, err)
	require.Equal(t, 0, summary.Deferred)
	_, err = f.coord.Skip(context.Background(), "candidate", req.ID, req.Revision)
	require.ErrorIs(t, err, ErrConflict)
	n, err := f.coord.Retry(context.Background(), "candidate", req.ID, req.Revision, func(context.Context, *sql.Tx, string, string) error { return nil })
	require.NoError(t, err)
	require.Equal(t, 1, n)
}

// Answer and timeout race many times; every run ends in exactly one
// consistent state with no live slot leaked.
func TestTimerVersusAnswerRace(t *testing.T) {
	f := newFixture(t)
	f.coord.window = 5 * time.Millisecond
	for i := 0; i < 15; i++ {
		item := f.review(t, fmt.Sprintf("Race %d?", i), "Acme")
		jobID := fmt.Sprintf("race-%d", i)
		done := f.await(context.Background(), "candidate", job(jobID), item)
		var req domain.ApplicationInputRequest
		require.Eventually(t, func() bool {
			items, err := f.coord.List(context.Background(), "candidate")
			if err != nil {
				return false
			}
			for _, r := range items {
				if r.ReviewID == item.ReviewID {
					req = r
					return true
				}
			}
			return false
		}, 5*time.Second, time.Millisecond)
		answerErr := make(chan error, 1)
		go func() {
			_, err := f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision})
			answerErr <- err
		}()
		got := receive(t, done)
		require.NoError(t, got.err)
		require.NoError(t, <-answerErr)
		var linkState string
		var live int
		require.NoError(t, f.db.QueryRow(`SELECT state,live FROM application_input_jobs WHERE request_id=? AND job_id=?`, req.ID, jobID).Scan(&linkState, &live))
		require.Equal(t, 0, live)
		require.Equal(t, "answered", linkState, "a saved answer is kept whichever event won")
		if got.result.Outcome == Resume {
			require.NoError(t, f.coord.Resumed(context.Background(), "candidate", jobID, got.result.RequestIDs))
		} else {
			require.Equal(t, Deferred, got.result.Outcome)
		}
	}
	require.Equal(t, 0, f.coord.LiveCount("candidate"))
}

func TestSettingsBounds(t *testing.T) {
	f := newFixture(t)
	require.Equal(t, domain.DefaultApplicationInputSettings(), f.coord.LoadSettings("candidate"))
	for _, bad := range []domain.ApplicationInputSettings{{ResponseMinutes: 1, MaxWaiting: 3}, {ResponseMinutes: 6, MaxWaiting: 3}, {ResponseMinutes: 3, MaxWaiting: 0}, {ResponseMinutes: 3, MaxWaiting: 6}} {
		_, err := f.coord.SaveSettings("candidate", bad)
		require.ErrorIs(t, err, domain.ErrInvalidApplicationInputSettings)
	}
	saved, err := f.coord.SaveSettings("candidate", domain.ApplicationInputSettings{ResponseMinutes: 5, MaxWaiting: 1})
	require.NoError(t, err)
	require.Equal(t, saved, f.coord.LoadSettings("candidate"))
	require.Equal(t, domain.DefaultApplicationInputSettings(), f.coord.LoadSettings("other"))
}

func TestActiveBudgetExcludesWaiting(t *testing.T) {
	ctx, cancel := WithActiveBudget(context.Background(), 80*time.Millisecond)
	defer cancel()
	resume := pauseBudget(ctx)
	time.Sleep(150 * time.Millisecond)
	require.NoError(t, ctx.Err(), "waiting does not use the working budget")
	resume()
	child, childCancel := context.WithTimeout(ctx, time.Minute)
	defer childCancel()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("budget did not expire")
	}
	require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
	<-child.Done()
	require.True(t, errors.Is(child.Err(), context.DeadlineExceeded), "children report the budget as a deadline")
}

func TestConcurrentAnswersAreSavedOnce(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Question?", "Acme")
	_, err := f.coord.Await(context.Background(), WaitRequest{UserID: "candidate", Job: job("j1"), Items: []Item{item}})
	require.NoError(t, err)
	req := f.only(t, "candidate")
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	ok := 0
	for err := range errs {
		if err == nil {
			ok++
		} else {
			require.ErrorIs(t, err, ErrConflict)
		}
	}
	require.Equal(t, 1, ok)
}

func TestPermissionAnswersStayScopedPermissions(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Do you consent to an identity check?", "Acme")
	item.Kind = domain.ApplicationInputPermission
	_, err := f.coord.Await(context.Background(), WaitRequest{UserID: "candidate", Job: job("j1"), Items: []Item{item}})
	require.NoError(t, err)
	req := f.only(t, "candidate")
	require.Equal(t, domain.ApplicationInputPermission, req.Kind)
	fact := &domain.AnswerMeaningConfirmation{Scope: "employer", Meaning: domain.AnswerMeaning{Statement: "I agree", Kind: "fact"}}
	_, err = f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision, Reuse: fact})
	require.ErrorIs(t, err, ErrInvalidInput)
	blanket := &domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: domain.AnswerMeaning{Statement: "I agree to identity checks", Kind: "verification_consent", Decision: "allow", Methods: []string{"identity_document"}}}
	_, err = f.coord.Answer(context.Background(), "candidate", req.ID, AnswerRequest{Answer: "Yes", Revision: req.Revision, Reuse: blanket})
	require.ErrorIs(t, err, ErrInvalidInput)
	require.Equal(t, domain.ApplicationInputDeferred, f.only(t, "candidate").State)
}

func TestApplicationOnlyPermission(t *testing.T) {
	for _, tc := range []struct{ question, answer, method string }{
		{"Do you agree to our privacy policy?", "Yes", ""},
		{"I certify these statements are accurate", "Yes", ""},
		{"Do you decline a reference check?", "Yes", ""},
		{"Can you start on Monday?", "No", ""},
		{"Do you consent to a reference check?", "Yes", "reference_check"},
		{"Do you consent to a reference check?", "No", "reference_check"},
	} {
		t.Run(tc.question+tc.answer, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t)
			item := f.review(t, tc.question, "Acme")
			item.Kind = domain.ApplicationInputPermission
			_, err := f.coord.Await(ctx, WaitRequest{UserID: "candidate", Job: job("j1"), Items: []Item{item}})
			require.NoError(t, err)
			req := f.only(t, "candidate")
			require.Equal(t, tc.method, req.VerificationMethod)
			body := AnswerRequest{Answer: tc.answer, Revision: req.Revision}
			_, err = f.coord.Answer(ctx, "other", req.ID, body)
			require.ErrorIs(t, err, domain.ErrNotFound)
			_, err = f.coord.Answer(ctx, "candidate", req.ID, AnswerRequest{Answer: "invalid", Revision: req.Revision})
			require.ErrorIs(t, err, domain.ErrInvalidAnswerField)
			_, err = f.coord.Answer(ctx, "candidate", req.ID, AnswerRequest{Answer: tc.answer, Revision: req.Revision + 1})
			require.ErrorIs(t, err, ErrConflict)
			// Even with a mapping on the encounter, no mapping callback is needed.
			_, err = f.db.Exec("UPDATE application_answer_encounters SET mapping_id='unconfirmed' WHERE review_id=?", item.ReviewID)
			require.NoError(t, err)
			answered, err := f.coord.Answer(ctx, "candidate", req.ID, body)
			require.NoError(t, err)
			require.Equal(t, domain.ApplicationInputAnswered, answered.State)
			saved, err := f.answers.LoadConfirmedAnswers(ctx, "candidate")
			require.NoError(t, err)
			require.Len(t, saved, 1)
			a := saved[0]
			require.Equal(t, tc.answer, a.Original.Answer)
			require.Equal(t, []string{"j1"}, a.Scope.ExactJobs)
			require.Equal(t, domain.AnswerMeaning{Kind: "answer_only"}, a.Meaning)
			var profile domain.ResumeProfile
			require.NoError(t, f.cfg.Get("candidate", "resume_profile", &profile))
			require.Empty(t, profile.ApplicationDefaults.FormAnswers)
			require.Empty(t, profile.ApplicationDefaults.CustomAnswers)
			_, err = f.answers.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: a.Revision, Scope: "equivalent", Meaning: &domain.AnswerMeaning{Kind: "fact", Statement: "Yes"}})
			require.Error(t, err)
		})
	}
}

func TestVerificationReuseMatchesExplicitQuestionAndDecision(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	item := f.review(t, "Do you consent to a reference check?", "Acme")
	item.Kind = domain.ApplicationInputPermission
	_, err := f.coord.Await(ctx, WaitRequest{UserID: "candidate", Job: job("j1"), Items: []Item{item}})
	require.NoError(t, err)
	req := f.only(t, "candidate")
	reuse := &domain.AnswerMeaningConfirmation{Scope: "employer", Meaning: domain.AnswerMeaning{Kind: "verification_consent", Statement: "I decline a reference check", Methods: []string{"reference_check"}, Decision: "allow"}}
	body := AnswerRequest{Answer: "No", Revision: req.Revision, Reuse: reuse}
	_, err = f.coord.Answer(ctx, "candidate", req.ID, body)
	require.ErrorIs(t, err, ErrInvalidInput)
	reuse.Meaning.Decision = "decline"
	reuse.Meaning.Methods = []string{"background_check"}
	_, err = f.coord.Answer(ctx, "candidate", req.ID, body)
	require.ErrorIs(t, err, ErrInvalidInput)
	reuse.Meaning.Methods = []string{"reference_check"}
	reuse.Scope = "equivalent"
	_, err = f.coord.Answer(ctx, "candidate", req.ID, body)
	require.ErrorIs(t, err, ErrInvalidInput)
	reuse.Scope = "employer"
	_, err = f.coord.Answer(ctx, "candidate", req.ID, body)
	require.NoError(t, err)
	saved, err := f.answers.LoadConfirmedAnswers(ctx, "candidate")
	require.NoError(t, err)
	require.Len(t, saved, 1)
	require.Equal(t, reuse.Meaning, saved[0].Meaning)
	require.Equal(t, "Acme", saved[0].Scope.Employer)
}

func TestSettingsPermissionUsesSameLinkedScope(t *testing.T) {
	f := newFixture(t)
	item := f.review(t, "Do you agree to the privacy policy?", "Acme")
	item.Kind = domain.ApplicationInputPermission
	_, err := f.db.Exec("UPDATE application_answer_encounters SET reason=? WHERE review_id=?", domain.ApplicationAnswerPermissionReason, item.ReviewID)
	require.NoError(t, err)
	_, err = f.coord.Await(t.Context(), WaitRequest{UserID: "candidate", Job: job("linked"), Items: []Item{item}})
	require.NoError(t, err)
	body := domain.ApplicationAnswerConfirmation{Revision: 1, Answer: "Yes", Reuse: &domain.AnswerMeaningConfirmation{Scope: "employer", Meaning: domain.AnswerMeaning{Kind: "fact", Statement: "Yes"}}}
	_, err = f.answers.Confirm(t.Context(), "candidate", item.ReviewID, body)
	require.Error(t, err)
	body.Reuse = nil
	_, err = f.answers.Confirm(t.Context(), "candidate", item.ReviewID, body)
	require.NoError(t, err)
	saved, err := f.answers.LoadConfirmedAnswers(t.Context(), "candidate")
	require.NoError(t, err)
	require.Len(t, saved, 1)
	require.Equal(t, []string{"linked"}, saved[0].Scope.ExactJobs)
	require.Empty(t, saved[0].Meaning.Statement)
}

func TestIndependentPermissionPreview(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	for _, tc := range []struct{ subject, method, answer, employer string }{
		{"a background check", "background_check", "Yes", "Acme"},
		{"a reference check", "reference_check", "Yes", "Acme"},
		{"biometric verification", "facial_biometrics", "No", "Acme"},
		{"a government-issued ID check", "identity_document", "Yes", "Other"},
	} {
		item := f.review(t, "Do you consent to "+tc.subject+"?", tc.employer)
		_, err := f.answers.Confirm(ctx, "candidate", item.ReviewID, domain.ApplicationAnswerConfirmation{Revision: 1, Answer: tc.answer, Reuse: &domain.AnswerMeaningConfirmation{Scope: "employer", Meaning: domain.AnswerMeaning{Kind: "verification_consent", Methods: []string{tc.method}, Statement: "Question: " + item.Question + "\nConfirmed answer: " + tc.answer, Decision: map[string]string{"Yes": "allow", "No": "decline"}[tc.answer]}}})
		require.NoError(t, err)
	}
	item := f.review(t, "Which verification methods do you authorize?", "Acme")
	item.Kind = domain.ApplicationInputPermission
	item.Field.Type = "checkbox"
	item.Field.Options = []string{"Reference check", "Background check", "Biometric verification", "Government-issued ID check"}
	data, err := json.Marshal(item.Field)
	require.NoError(t, err)
	_, err = f.db.Exec("UPDATE application_answer_encounters SET field_schema_json=? WHERE review_id=?", string(data), item.ReviewID)
	require.NoError(t, err)
	_, err = f.coord.Await(ctx, WaitRequest{UserID: "candidate", Job: job("j1"), Items: []Item{item}})
	require.NoError(t, err)
	r := f.only(t, "candidate")
	require.Equal(t, []string{"allow", "allow", "decline", ""}, r.PermissionDecisions)
	body := AnswerRequest{Revision: r.Revision, Answer: "Reference check,Background check,Biometric verification", PermissionDecisions: r.PermissionDecisions}
	_, err = f.coord.Answer(ctx, "candidate", r.ID, body)
	require.ErrorIs(t, err, ErrConflict)
	body.Answer = "Reference check,Background check"
	body.Selections = item.Field.Options[:2]
	body.PermissionDecisions = []string{"allow", "allow", "", ""}
	_, err = f.coord.Answer(ctx, "candidate", r.ID, body)
	require.ErrorIs(t, err, ErrConflict)
	body.PermissionDecisions = r.PermissionDecisions
	_, err = f.coord.Answer(ctx, "candidate", r.ID, body)
	require.NoError(t, err)
	for _, label := range []string{"No reference check", "Reference check and background check", "Background check"} {
		r.Field.Options[0] = label
		preview, err := permissionPreview(ctx, f.db, "candidate", r)
		require.NoError(t, err)
		require.Nil(t, preview)
	}
}

func TestStandingPermissionAPIs(t *testing.T) {
	for _, settings := range []bool{true, false} {
		t.Run(fmt.Sprintf("settings=%v", settings), func(t *testing.T) {
			f := newFixture(t)
			ctx := t.Context()
			item := f.review(t, "Do you consent to a background check?", "Acme")
			item.Kind = domain.ApplicationInputPermission
			_, err := f.db.Exec("UPDATE application_answer_encounters SET reason=?,job_id='linked' WHERE review_id=?", domain.ApplicationAnswerPermissionReason, item.ReviewID)
			require.NoError(t, err)
			_, err = f.coord.Await(ctx, WaitRequest{UserID: "candidate", Job: job("linked"), Items: []Item{item}})
			require.NoError(t, err)
			r := f.only(t, "candidate")
			reuse := &domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: domain.AnswerMeaning{PolicyVersion: 1, Kind: "verification_consent", Methods: []string{"background_check"}, Decision: "allow", Statement: "Question: " + item.Question + "\nConfirmed answer: Yes"}}
			submit := func() error {
				if settings {
					_, err := f.answers.Confirm(ctx, "candidate", item.ReviewID, domain.ApplicationAnswerConfirmation{Revision: 1, Answer: "Yes", Reuse: reuse})
					return err
				}
				_, err := f.coord.Answer(ctx, "candidate", r.ID, AnswerRequest{Answer: "Yes", Revision: r.Revision, Reuse: reuse})
				return err
			}
			reuse.Meaning.Methods = []string{"facial_biometrics"}
			require.Error(t, submit())
			reuse.Meaning.Methods = []string{"background_check"}
			reuse.Meaning.Decision = "decline"
			require.Error(t, submit())
			reuse.Meaning.Decision = "allow"
			require.NoError(t, submit())
			records, err := f.answers.LoadConfirmedAnswers(ctx, "candidate")
			require.NoError(t, err)
			require.Len(t, records, 1)
			a := records[0]
			require.Empty(t, a.Scope.Employer)
			require.Equal(t, "allow", domain.ResolvePermission(domain.PermissionTarget{Method: "background_check", Employer: "Other"}, records, time.Now()).Decision)
			m := a.Meaning
			m.ValidUntil = "2030-12-31"
			a, err = f.answers.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: a.Revision, Scope: "employer", Meaning: &m})
			require.NoError(t, err)
			require.Equal(t, "Acme", a.Scope.Employer)
			_, err = f.answers.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: a.Revision, Scope: "equivalent", Meaning: &m})
			require.Error(t, err)
			_, err = f.answers.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: a.Revision, Revoke: true})
			require.NoError(t, err)
			records, err = f.answers.LoadConfirmedAnswers(ctx, "candidate")
			require.NoError(t, err)
			require.Empty(t, records)
		})
	}
}

func TestWorldwidePermissionRoundTripAndNarrowing(t *testing.T) {
	for _, settings := range []bool{false, true} {
		t.Run(fmt.Sprintf("settings=%v", settings), func(t *testing.T) {
			f := newFixture(t)
			ctx := t.Context()
			item := f.review(t, "Do you consent to a pre-employment background check?", "Acme")
			item.Kind = domain.ApplicationInputPermission
			item.Country = "Germany"
			_, err := f.db.Exec("UPDATE application_answer_reviews SET country=? WHERE id=?", item.Country, item.ReviewID)
			require.NoError(t, err)
			_, err = f.db.Exec("UPDATE application_answer_encounters SET reason=?,job_id='linked' WHERE review_id=?", domain.ApplicationAnswerPermissionReason, item.ReviewID)
			require.NoError(t, err)
			_, err = f.coord.Await(ctx, WaitRequest{UserID: "candidate", Job: job("linked"), Items: []Item{item}})
			require.NoError(t, err)
			r := f.only(t, "candidate")
			reuse := &domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: domain.AnswerMeaning{Worldwide: true, PolicyVersion: 1, Kind: "verification_consent", Methods: []string{"background_check"}, Decision: "allow", Statement: "Question: " + item.Question + "\nConfirmed answer: Yes"}}
			if settings {
				_, err = f.answers.Confirm(ctx, "candidate", item.ReviewID, domain.ApplicationAnswerConfirmation{Revision: 1, Answer: "Yes", Reuse: reuse})
			} else {
				_, err = f.coord.Answer(ctx, "candidate", r.ID, AnswerRequest{Revision: r.Revision, Answer: "Yes", Reuse: reuse})
			}
			require.NoError(t, err)
			records, err := f.answers.LoadConfirmedAnswers(ctx, "candidate")
			require.NoError(t, err)
			require.Len(t, records, 1)
			a := records[0]
			require.Equal(t, "Germany", a.Original.Country)
			require.Empty(t, a.Scope.Country)
			target := domain.PermissionTarget{Employer: "Other", Country: "Austria", Method: "background_check"}
			require.Equal(t, "allow", domain.ResolvePermission(target, records, time.Now()).Decision)
			m := a.Meaning
			m.Worldwide = false
			narrowed, err := f.answers.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: a.Revision, Scope: "equivalent", Meaning: &m})
			require.NoError(t, err)
			require.Equal(t, "Germany", narrowed.Scope.Country)
			require.Equal(t, "ask", domain.ResolvePermission(target, []domain.ConfirmedApplicationAnswer{narrowed}, time.Now()).Decision)
			_, err = f.answers.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: narrowed.Revision, Scope: "equivalent", Meaning: &a.Meaning})
			require.Error(t, err)
		})
	}
}
