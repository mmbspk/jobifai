package applicationanswers_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
