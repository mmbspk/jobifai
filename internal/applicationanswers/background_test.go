package applicationanswers_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/domain"
)

func optionalEncounter(p *domain.ResumeProfile, id, signature string) domain.ApplicationAnswerEncounter {
	e := gapEncounter(p, id, "Do you hold a forklift licence?")
	e.FieldSignature, e.Optional = signature, true
	e.Reason = "Optional question left blank; saved so a later answer can be reused"
	return e
}

func TestProfileSavesTriggerFollowUpWorkAfterTheRecheck(t *testing.T) {
	svc, cfg, _ := setup(t)
	ctx := context.Background()
	p := domain.ResumeProfile{Summary: "Coordinator"}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	called := make(chan string, 2)
	svc.AfterRecheck = func(userID string) { called <- userID }
	svc.RecheckInBackground = true
	p.Summary = "Coordinator, saved again"
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	require.True(t, svc.WaitForRechecks(ctx))
	assert.Equal(t, "candidate", <-called)
}

func TestBackgroundCandidatesSkipUncheckedOnlyOnceAndRespectSightings(t *testing.T) {
	svc, cfg, _ := setup(t)
	ctx := context.Background()
	p := domain.ResumeProfile{Summary: "Warehouse coordinator"}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	gap, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "gap", "How many weeks notice must you give?"))
	require.NoError(t, err)
	_, err = svc.RecordEncounter(ctx, "candidate", optionalEncounter(&p, "seen-once", "forklift"))
	require.NoError(t, err)

	got, revision, err := svc.BackgroundCandidates(ctx, "candidate", 20, 2)
	require.NoError(t, err)
	require.Len(t, got, 1, "an optional question seen once is not worth a paid request")
	assert.Equal(t, gap, got[0].ReviewID)
	assert.False(t, got[0].Optional)
	assert.Equal(t, "radio", got[0].Field.Type)

	_, err = svc.RecordEncounter(ctx, "candidate", optionalEncounter(&p, "seen-twice", "forklift"))
	require.NoError(t, err)
	got, _, err = svc.BackgroundCandidates(ctx, "candidate", 20, 2)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.True(t, got[1].Optional, "required gaps come first")
	assert.Equal(t, 2, got[1].Sightings)

	for _, q := range got {
		require.NoError(t, svc.RecordBackgroundCheck(ctx, "candidate", q.ReviewID, revision, "unanswerable"))
	}
	got, _, err = svc.BackgroundCandidates(ctx, "candidate", 20, 2)
	require.NoError(t, err)
	assert.Empty(t, got, "unchanged gaps are never paid for twice")

	p.Summary = "Warehouse coordinator with a forklift licence"
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	got, _, err = svc.BackgroundCandidates(ctx, "candidate", 20, 2)
	require.NoError(t, err)
	assert.Len(t, got, 2, "a profile change makes checked questions eligible again")

	users, err := svc.BackgroundUsers(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"candidate"}, users)
	other, _, err := svc.BackgroundCandidates(ctx, "other", 20, 2)
	require.NoError(t, err)
	assert.Empty(t, other)

	released, err := svc.ReleaseGap(ctx, "candidate", gap)
	require.NoError(t, err)
	assert.True(t, released)
	detail, err := svc.GetReview(ctx, "candidate", gap)
	require.NoError(t, err)
	assert.Equal(t, "outdated", detail.Lifecycle)
	released, err = svc.ReleaseGap(ctx, "other", gap)
	require.NoError(t, err)
	assert.False(t, released, "another user's review cannot be released")
}

func TestOptionalQuestionsListShowsRepeatedUnanswerableOnes(t *testing.T) {
	svc, cfg, _ := setup(t)
	ctx := context.Background()
	p := domain.ResumeProfile{Summary: "Warehouse coordinator"}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	once, err := svc.RecordEncounter(ctx, "candidate", optionalEncounter(&p, "once", "first-aid"))
	require.NoError(t, err)
	for _, id := range []string{"forklift-1", "forklift-2"} {
		_, err = svc.RecordEncounter(ctx, "candidate", optionalEncounter(&p, id, "forklift"))
		require.NoError(t, err)
	}
	got, revision, err := svc.BackgroundCandidates(ctx, "candidate", 20, applicationanswers.MinOptionalSightings)
	require.NoError(t, err)
	require.Len(t, got, 1)
	repeated := got[0].ReviewID

	list := func(state string) []string {
		page, err := svc.ListReviews(ctx, "candidate", "", state, 20)
		require.NoError(t, err)
		ids := []string{}
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		return ids
	}
	assert.Empty(t, list("optional"), "nothing is listed before background answering checked it")
	require.NoError(t, svc.RecordBackgroundCheck(ctx, "candidate", once, revision, "unanswerable"))
	require.NoError(t, svc.RecordBackgroundCheck(ctx, "candidate", repeated, revision, "unanswerable"))
	assert.Equal(t, []string{repeated}, list("optional"), "a question seen once stays off the list")
	assert.Empty(t, list("history"), "open optional questions are not previous decisions")
	assert.Empty(t, list("active"))
	other, err := svc.ListReviews(ctx, "other", "", "optional", 20)
	require.NoError(t, err)
	assert.Empty(t, other.Items)

	// A profile change since the question was seen does not block answering it.
	p.Summary = "Warehouse coordinator, saved again"
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	detail, err := svc.GetReview(ctx, "candidate", repeated)
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, "candidate", repeated, domain.ApplicationAnswerConfirmation{Answer: "Yes", Revision: detail.Revision, ProfileRevision: detail.ProfileRevision})
	require.NoError(t, err)
	assert.Empty(t, list("optional"))
	assert.Equal(t, []string{repeated}, list("history"))
	saved, err := svc.GetReview(ctx, "candidate", repeated)
	require.NoError(t, err)
	assert.Equal(t, "resolved", saved.Lifecycle)

	require.NoError(t, svc.RecordBackgroundCheck(ctx, "candidate", repeated, revision, "answerable"))
	_, err = svc.RecordEncounter(ctx, "candidate", optionalEncounter(&p, "first-aid-2", "first-aid"))
	require.NoError(t, err)
	assert.Equal(t, []string{once}, list("optional"))
	detail, err = svc.GetReview(ctx, "candidate", once)
	require.NoError(t, err)
	require.NoError(t, svc.Dismiss(ctx, "candidate", once, detail.Revision))
	assert.Empty(t, list("optional"))

	// Seen again with the same saved information, it stays dismissed. New
	// saved information is a fair reason to ask again.
	_, err = svc.RecordEncounter(ctx, "candidate", optionalEncounter(&p, "first-aid-3", "first-aid"))
	require.NoError(t, err)
	assert.Empty(t, list("optional"))
	p.Summary = "Warehouse coordinator, saved a third time"
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	_, err = svc.RecordEncounter(ctx, "candidate", optionalEncounter(&p, "first-aid-4", "first-aid"))
	require.NoError(t, err)
	assert.Equal(t, []string{once}, list("optional"))
}
