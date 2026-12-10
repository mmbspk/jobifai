package applicationanswers_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/questions"
)

func gapEncounter(p *domain.ResumeProfile, id, question string) domain.ApplicationAnswerEncounter {
	return domain.ApplicationAnswerEncounter{ID: id, FieldSignature: "sig-" + id, Question: question, Status: "required", Employer: "Fixture employer", Country: "Australia", Platform: "fixture", ProfileRevision: applicationanswers.ProfileRevision(p), Reason: domain.ApplicationAnswerMissingFactReason, Source: "review", Field: &domain.ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}, Required: true}}
}

func TestSavingAFactReleasesCataloguedGapsWithoutModelCalls(t *testing.T) {
	svc, cfg, db := setup(t)
	_, err := db.Exec(`INSERT INTO users(id,email,password_hash) VALUES('third','third@fixture.test','fixture')`)
	require.NoError(t, err)
	ctx := context.Background()
	p := domain.ResumeProfile{}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	catalogued := "Would this employment need us to sponsor a work visa for you?"
	yes, no := true, false
	// Two distinct users must agree before a meaning is used.
	for _, user := range []string{"other", "third"} {
		require.NoError(t, (&questions.Store{DB: db}).RecordVerified(ctx, user, questions.Shape{Text: catalogued, Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}},
			answerkit.Requirement{Concept: "sponsorship.current", Kind: "fact", Qualifiers: map[string]string{"country": "@job.country"}},
			[]questions.OptionMeaning{{Label: "Yes", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &yes}}, {Label: "No", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &no}}}, nil))
	}
	released, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "catalogued", catalogued))
	require.NoError(t, err)
	unknown, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "uncatalogued", "Have you worked in a regulated environment?"))
	require.NoError(t, err)

	assert.Zero(t, svc.RecheckGaps(ctx, "candidate"), "an unknown sponsorship fact releases nothing")

	p.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{{Country: "Australia", RequiresSponsorship: &no}}
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	detail, err := svc.GetReview(ctx, "candidate", released)
	require.NoError(t, err)
	assert.Equal(t, "outdated", detail.Lifecycle, "the saved fact now answers the catalogued question")
	detail, err = svc.GetReview(ctx, "candidate", unknown)
	require.NoError(t, err)
	assert.Equal(t, "active", detail.Lifecycle, "questions without a catalogued meaning stay actionable")
	assert.Zero(t, svc.RecheckGaps(ctx, "other"), "another user's gaps are untouched")

	// In the server the recheck runs after the save returns.
	background, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "background", catalogued+" "))
	require.NoError(t, err)
	svc.RecheckInBackground = true
	p.Summary = "Saved again"
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	require.True(t, svc.WaitForRechecks(ctx))
	detail, err = svc.GetReview(ctx, "candidate", background)
	require.NoError(t, err)
	assert.Equal(t, "outdated", detail.Lifecycle, "a background recheck releases the gap after the save returns")

	// After shutdown starts, saves still succeed and rechecks stop promptly.
	stopped, stop := context.WithCancel(ctx)
	stop()
	svc.BackgroundContext = stopped
	pending, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "after-shutdown", catalogued+"  "))
	require.NoError(t, err)
	p.Summary = "Saved during shutdown"
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	require.True(t, svc.WaitForRechecks(ctx))
	detail, err = svc.GetReview(ctx, "candidate", pending)
	require.NoError(t, err)
	assert.Equal(t, "active", detail.Lifecycle, "no recheck work runs after shutdown; the next save repeats it")
}
