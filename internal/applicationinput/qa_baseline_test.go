package applicationinput

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

// One deliberate deadline expiry and one answered request. The short window
// avoids waiting three minutes and is never used for the answered request.
func TestQAReleaseReplayWaits(t *testing.T) {
	timeouts, resumes := 0, 0
	for _, answer := range []bool{true, false} {
		f := newFixture(t)
		if !answer {
			f.coord.window = 30 * time.Millisecond
		}
		ctx := t.Context()
		item := f.review(t, "Can you travel overnight?", "Acme")
		done := f.await(ctx, "candidate", job("j1"), item)
		if answer {
			var request domain.ApplicationInputRequest
			require.Eventually(t, func() bool {
				items, err := f.coord.List(ctx, "candidate")
				if err != nil || len(items) != 1 || !items[0].Live {
					return false
				}
				request = items[0]
				return true
			}, 5*time.Second, 5*time.Millisecond)
			_, err := f.coord.Answer(ctx, "candidate", request.ID, AnswerRequest{Answer: "Yes", Revision: request.Revision})
			require.NoError(t, err)
		}
		got := receive(t, done)
		require.NoError(t, got.err)
		switch got.result.Outcome {
		case Resume:
			require.True(t, answer)
			resumes++
			require.NoError(t, f.coord.Resumed(ctx, "candidate", "j1", got.result.RequestIDs))
		case Deferred:
			require.False(t, answer)
			require.Equal(t, ReasonTimeout, got.result.Reason)
			timeouts++
		default:
			t.Fatal("unexpected wait outcome")
		}
		require.Zero(t, f.coord.LiveCount("candidate"))
	}
	t.Logf(`QA_RELEASE {"waits":2,"timeouts":%d,"resumes":%d}`, timeouts, resumes)
}
