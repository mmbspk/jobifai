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
	return domain.ApplicationAnswerEncounter{ID: id, FieldSignature: "sig-" + id, Question: question, Status: "required", Employer: "Fixture employer", Platform: "fixture", ProfileRevision: applicationanswers.ProfileRevision(p), Reason: domain.ApplicationAnswerMissingFactReason, Source: "review", Field: &domain.ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}, Required: true}}
}

func TestSavingAFactReleasesCataloguedGapsWithoutModelCalls(t *testing.T) {
	svc, cfg, db := setup(t)
	ctx := context.Background()
	p := domain.ResumeProfile{}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	catalogued := "Would this employment need us to sponsor a work visa for you?"
	yes, no := true, false
	require.NoError(t, (&questions.Store{DB: db}).RecordVerified(ctx, "other", questions.Shape{Text: catalogued, Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}},
		answerkit.Requirement{Concept: "sponsorship.current", Kind: "fact"},
		[]questions.OptionMeaning{{Label: "Yes", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &yes}}, {Label: "No", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &no}}}, nil))
	released, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "catalogued", catalogued))
	require.NoError(t, err)
	unknown, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "uncatalogued", "Have you worked in a regulated environment?"))
	require.NoError(t, err)

	assert.Zero(t, svc.RecheckGaps(ctx, "candidate"), "an unknown sponsorship fact releases nothing")

	p.ApplicationDefaults.RequiresSponsorship = &no
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	detail, err := svc.GetReview(ctx, "candidate", released)
	require.NoError(t, err)
	assert.Equal(t, "outdated", detail.Lifecycle, "the saved fact now answers the catalogued question")
	detail, err = svc.GetReview(ctx, "candidate", unknown)
	require.NoError(t, err)
	assert.Equal(t, "active", detail.Lifecycle, "questions without a catalogued meaning stay actionable")
	assert.Zero(t, svc.RecheckGaps(ctx, "other"), "another user's gaps are untouched")
}
