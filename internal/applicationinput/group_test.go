package applicationinput

import (
	"context"
	"database/sql"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestGroupCompatibility(t *testing.T) {
	f := domain.ApplicationAnswerField{Version: 1, Type: "select", Options: []string{"One month", "Three months"}, OptionValues: []string{"private1", "private2"}}
	r := domain.ApplicationInputRequest{ReviewReason: domain.ApplicationAnswerMissingFactReason, Kind: domain.ApplicationInputMissingInformation, State: domain.ApplicationInputWaiting, Question: "What is your notice period?", Field: &f, Jobs: []domain.ApplicationInputJob{{JobID: "a"}}}
	a := answerGroup("candidate", r)
	require.NotNil(t, a)
	r.Question = "Notice period"
	f.Type = "radio"
	f.Options = []string{"3 months", "1 month"}
	f.OptionValues = []string{"new1", "new2"}
	b := answerGroup("candidate", r)
	require.NotNil(t, b)
	require.Equal(t, a.Key, b.Key)
	require.Equal(t, a.Options[0], b.Options[1])
	require.NotEqual(t, a.Key, answerGroup("other", r).Key)
	r.Country = "France"
	require.NotEqual(t, a.Key, answerGroup("candidate", r).Key)
	for _, opts := range [][]string{{"1 month", "One month"}, {"1-3 months", "2-4 months"}, {"1", "3"}, {"Yes", "No"}} {
		f.Options = opts
		require.Nil(t, answerGroup("candidate", r))
	}
	f.Options = []string{"1 month", "3 months"}
	f.HelpText = "For a second job only"
	require.Nil(t, answerGroup("candidate", r))
	f.HelpText = ""
	for _, kind := range []domain.ApplicationInputKind{domain.ApplicationInputPermission, domain.ApplicationInputConflict} {
		r.Kind = kind
		require.Nil(t, answerGroup("candidate", r))
	}
	r.Kind = domain.ApplicationInputMissingInformation
	r.Jobs = append(r.Jobs, domain.ApplicationInputJob{JobID: "b"})
	require.Nil(t, answerGroup("candidate", r))
}

func groupBody(r domain.ApplicationInputRequest) AnswerRequest {
	return AnswerRequest{Revision: r.Revision, Answer: "Yes", Group: &GroupTarget{Key: r.Group.Key, Option: r.Group.Options[0], JobID: r.Jobs[0].JobID}}
}

func TestGroupedStaggeredDeadlinesAndRetry(t *testing.T) {
	for _, minutes := range []int{3, 5} {
		t.Run(fmt.Sprint(minutes), func(t *testing.T) {
			f := newFixture(t)
			c := f.coord
			c.window = 0
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if minutes != 3 {
				_, err := c.SaveSettings("candidate", domain.ApplicationInputSettings{ResponseMinutes: minutes, MaxWaiting: 4})
				require.NoError(t, err)
				c.Capacity = 3
			}
			start := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
			var elapsed atomic.Int64
			c.Store.Now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
			type alarm struct {
				deadline time.Time
				tick     chan time.Time
			}
			alarms := make(chan alarm, 3)
			c.deadlineTimer = func(at time.Time) (<-chan time.Time, func()) {
				tick := make(chan time.Time, 1)
				alarms <- alarm{at, tick}
				return tick, func() {}
			}
			var clocks []alarm
			var waits []<-chan awaited
			for i := 0; i < 3; i++ {
				elapsed.Store(int64(i) * int64(20*time.Second))
				item := f.review(t, "Are you willing to relocate?", fmt.Sprintf("Employer %d", i))
				waits = append(waits, f.await(ctx, "candidate", job(fmt.Sprintf("job%d", i)), item))
				select {
				case alarm := <-alarms:
					require.Equal(t, c.Store.now().Add(time.Duration(minutes)*time.Minute), alarm.deadline)
					clocks = append(clocks, alarm)
				case <-time.After(5 * time.Second):
					t.Fatal("missing live waiter")
				}
			}
			list, err := c.List(ctx, "candidate")
			require.NoError(t, err)
			require.Len(t, list, 3)
			for _, r := range list {
				require.NotNil(t, r.Group)
				require.Equal(t, list[0].Group.Key, r.Group.Key)
			}
			require.Equal(t, 3, c.LiveCount("candidate"))
			require.True(t, c.IntakePaused("candidate"))
			require.False(t, c.IntakePaused("other"))
			admitted := make(chan error, 1)
			intake, stop := WithActiveBudget(ctx, time.Minute)
			defer stop()
			budget := intake.Value(budgetKey{}).(*activeBudget)
			go func() { admitted <- c.AwaitIntake(intake, "candidate") }()
			require.Eventually(t, func() bool { budget.mu.Lock(); defer budget.mu.Unlock(); return budget.paused == 1 }, 3*time.Second, time.Millisecond)
			select {
			case <-admitted:
				t.Fatal("fourth application admitted early")
			default:
			}
			elapsed.Store(int64(time.Duration(minutes) * time.Minute))
			clocks[0].tick <- c.Store.now()
			require.Equal(t, ReasonTimeout, receive(t, waits[0]).result.Reason)
			select {
			case err := <-admitted:
				require.NoError(t, err)
				require.Zero(t, budget.paused)
			case <-time.After(3 * time.Second):
				t.Fatal("fourth application blocked")
			}
			current, err := c.List(ctx, "candidate")
			require.NoError(t, err)
			for _, r := range current {
				for i := 1; i <= 2; i++ {
					if r.Jobs[0].JobID == fmt.Sprintf("job%d", i) {
						require.Equal(t, clocks[i].deadline.Format(time.RFC3339), r.Deadline)
						require.Equal(t, i*20, *r.SecondsLeft)
					}
				}
			}
			// Submit the original preview, including the request that just timed out.
			for _, r := range list {
				out, err := c.Answer(ctx, "candidate", r.ID, groupBody(r))
				require.NoError(t, err)
				require.NotNil(t, out.LiveAtAnswer)
				if r.Jobs[0].JobID == "job0" {
					require.False(t, *out.LiveAtAnswer)
					count, err := c.Retry(ctx, "candidate", r.ID, out.Revision, func(_ context.Context, _ *sql.Tx, user, id string) error {
						require.Equal(t, "candidate", user)
						require.Equal(t, "job0", id)
						return nil
					})
					require.NoError(t, err)
					require.Equal(t, 1, count)
				} else {
					require.True(t, *out.LiveAtAnswer)
				}
			}
			for _, ch := range waits[1:] {
				require.Equal(t, Resume, receive(t, ch).result.Outcome)
			}
			records, err := f.answers.LoadConfirmedAnswers(ctx, "candidate")
			require.NoError(t, err)
			require.Len(t, records, 3)
			for _, a := range records {
				require.Equal(t, "answer_only", a.Meaning.Kind)
				require.Len(t, a.Scope.ExactJobs, 1)
			}
		})
	}
}

func TestGroupedStaleTargetAndDuplicateAnswer(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	item := f.review(t, "Are you willing to relocate?", "Acme")
	_, err := f.coord.Await(ctx, WaitRequest{UserID: "candidate", Job: job("j"), Items: []Item{item}})
	require.NoError(t, err)
	r := f.only(t, "candidate")
	for _, change := range []func(*AnswerRequest){
		func(b *AnswerRequest) { b.Revision++ }, func(b *AnswerRequest) { b.Group.Key = "stale" }, func(b *AnswerRequest) { b.Group.JobID = "other" }, func(b *AnswerRequest) { b.Answer = "No" },
	} {
		body := groupBody(r)
		change(&body)
		_, err = f.coord.Answer(ctx, "candidate", r.ID, body)
		require.ErrorIs(t, err, ErrConflict)
	}
	_, err = f.coord.Answer(ctx, "other", r.ID, groupBody(r))
	require.ErrorIs(t, err, domain.ErrNotFound)
	results := make(chan error, 2)
	for range 2 {
		go func() {
			body := groupBody(r)
			body.Group.Remember = true
			_, err := f.coord.Answer(ctx, "candidate", r.ID, body)
			results <- err
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	require.NoError(t, first)
	require.ErrorIs(t, second, ErrConflict)
	records, err := f.answers.LoadConfirmedAnswers(ctx, "candidate")
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, "employer", records[0].Scope.Level)
}

func TestGroupedLateAnswersRespectRelease(t *testing.T) {
	for _, action := range []string{"skip", "stop", "disconnect", "submitted"} {
		t.Run(action, func(t *testing.T) {
			f := newFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			item := f.review(t, "Are you willing to relocate?", "Acme")
			j := listingJob("one", "https://www.linkedin.com/jobs/view/4492110714/")
			waiting := f.await(ctx, "candidate", j, item)
			require.Eventually(t, func() bool {
				f.coord.mu.Lock()
				defer f.coord.mu.Unlock()
				return len(f.coord.byUser["candidate"]) == 1
			}, 3*time.Second, time.Millisecond)
			r := f.only(t, "candidate")
			switch action {
			case "skip":
				_, err := f.coord.Skip(ctx, "candidate", r.ID, r.Revision)
				require.NoError(t, err)
			case "submitted":
				n, err := f.coord.Store.ReconcileSubmitted(ctx, "candidate", j.Platform, j.Link)
				require.NoError(t, err)
				require.Equal(t, 1, n)
				f.coord.ReleaseUser("candidate")
			case "stop":
				f.coord.ReleaseUser("candidate")
			case "disconnect":
				cancel()
			}
			result := receive(t, waiting)
			require.NoError(t, result.err)
			require.NotEqual(t, Resume, result.result.Outcome)
			saved, err := f.coord.Answer(t.Context(), "candidate", r.ID, groupBody(r))
			if action == "stop" || action == "disconnect" {
				require.NoError(t, err)
				require.False(t, *saved.LiveAtAnswer)
			} else {
				require.ErrorIs(t, err, ErrConflict)
				var state string
				require.NoError(t, f.db.QueryRow("SELECT state FROM application_input_jobs WHERE request_id=?", r.ID).Scan(&state))
				if action == "skip" {
					require.Equal(t, linkSkipped, state)
				} else {
					require.Equal(t, linkSubmitted, state)
				}
			}
		})
	}
}
