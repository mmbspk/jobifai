package applicationanswers_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/bot"
	"github.com/user/jobifai/internal/domain"
)

func TestConfirmedMeaningAtomicOwnedVersionedAndRevocable(t *testing.T) {
	ctx := context.Background()
	svc, cfg, db := setup(t)
	svc.ConfirmMapping = bot.ConfirmFormMappingTx
	p := domain.ResumeProfile{Summary: "Fixture"}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	f := bot.SnapField{Ref: "f0", Label: "Do you consent to government-issued ID and facial biometric verification?", Type: bot.SnapTypeSelect, Options: []string{"Yes, I consent", "No, I do not consent"}, Required: true}
	snap := bot.StepSnapshot{Platform: "linkedin", EmployerKey: "Commerce", Fields: []bot.SnapField{f}}
	store := bot.DBMappingStore{DB: db, UserID: "candidate"}
	require.NoError(t, store.RecordProposals(ctx, snap, bot.StepInterpretation{Fields: []bot.FieldResolution{{Ref: "f0", Source: bot.SourceReview, Pending: true}}}))
	var mappingID string
	require.NoError(t, db.QueryRow("SELECT id FROM form_field_mappings WHERE user_id='candidate'").Scan(&mappingID))
	reviewID, err := svc.RecordEncounter(ctx, "candidate", domain.ApplicationAnswerEncounter{ID: "original", MappingID: mappingID, FieldSignature: f.FieldSignature("linkedin"), Question: f.Label, Employer: "Commerce", Country: "Australia", JobID: "job-original", JobTitle: "Engineer", Platform: "linkedin", Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&p), Field: &domain.ApplicationAnswerField{Version: 1, Type: "select", Options: f.Options, OptionValues: []string{"Y", "N"}}})
	require.NoError(t, err)
	reuse := &domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: domain.AnswerMeaning{Statement: "I allow government-issued ID and facial verification for hiring identity checks.", Kind: "verification_consent", Decision: "allow", Methods: []string{"identity_document", "facial_biometrics"}, Conditions: "Hiring identity checks through Persona; no marketing use."}}
	for _, request := range []domain.ApplicationAnswerConfirmation{{Answer: "yes", Revision: 1, Reuse: reuse}, {Answer: "Yes, I consent", Revision: 99, Reuse: reuse}, {Answer: "Yes, I consent", Revision: 1, Reuse: &domain.AnswerMeaningConfirmation{Scope: "global", Meaning: reuse.Meaning}}} {
		_, err := svc.Confirm(ctx, "candidate", reviewID, request)
		require.Error(t, err)
		var count int
		require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM confirmed_application_answers").Scan(&count))
		require.Zero(t, count)
	}
	out, err := svc.Confirm(ctx, "candidate", reviewID, domain.ApplicationAnswerConfirmation{Answer: "Yes, I consent", Revision: 1, Reuse: reuse})
	require.NoError(t, err)
	require.Equal(t, "Yes, I consent", out.ApplicationDefaults.FormAnswers["mapping_"+mappingID])
	detail, err := svc.GetReview(ctx, "candidate", reviewID)
	require.NoError(t, err)
	require.NotNil(t, detail.Confirmation)
	a := *detail.Confirmation
	require.Equal(t, int64(1), a.Original.ReviewRevision)
	require.Equal(t, "Engineer", a.Original.JobTitle)
	require.Equal(t, "equivalent", a.Scope.Level)
	require.Empty(t, a.Scope.Employer)
	require.Equal(t, "Australia", a.Scope.Country)
	require.Equal(t, []string{"Y", "N"}, a.Original.Field.OptionValues)
	require.Empty(t, detail.Encounters[0].AnswerUsed)
	owned, err := svc.LoadConfirmedAnswers(ctx, "candidate")
	require.NoError(t, err)
	require.Len(t, owned, 1)
	other, err := svc.LoadConfirmedAnswers(ctx, "other")
	require.NoError(t, err)
	require.Empty(t, other)
	_, err = svc.UpdateConfirmedAnswer(ctx, "other", a.ID, domain.ConfirmedAnswerUpdate{Revision: 1, Revoke: true})
	require.ErrorIs(t, err, domain.ErrNotFound)
	changed := a.Meaning
	changed.Statement = "I decline the combined ID and facial verification request."
	changed.Decision = "decline"
	updated, err := svc.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: 1, Meaning: &changed, Scope: "employer"})
	require.NoError(t, err)
	require.Equal(t, int64(2), updated.Revision)
	require.Equal(t, a.Original, updated.Original)
	require.NoError(t, cfg.Get("candidate", "resume_profile", &p))
	require.NotContains(t, p.ApplicationDefaults.FormAnswers, "mapping_"+mappingID)
	var trust string
	require.NoError(t, db.QueryRow("SELECT provenance FROM form_field_mappings WHERE id=?", mappingID).Scan(&trust))
	require.Equal(t, "invalidated", trust)
	_, err = svc.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: 1, Revoke: true})
	require.ErrorIs(t, err, applicationanswers.ErrConflict)
	revoked, err := svc.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: 2, Revoke: true})
	require.NoError(t, err)
	require.Equal(t, "revoked", revoked.Status)
	owned, err = svc.LoadConfirmedAnswers(ctx, "candidate")
	require.NoError(t, err)
	require.Empty(t, owned)
	detail, err = svc.GetReview(ctx, "candidate", reviewID)
	require.NoError(t, err)
	require.Equal(t, "Yes, I consent", detail.Confirmation.Original.Answer)
	require.Empty(t, detail.Encounters[0].AnswerUsed)
	var original string
	require.NoError(t, db.QueryRow("SELECT meaning_json FROM confirmed_application_answer_history WHERE answer_id=? AND revision=1", a.ID).Scan(&original))
	require.Contains(t, original, "I allow")
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM confirmed_application_answer_history WHERE answer_id=?", a.ID).Scan(&count))
	require.Equal(t, 3, count)
}

func TestConfirmedMeaningCannotBeImportedAndLegacyStaysNarrow(t *testing.T) {
	ctx := context.Background()
	svc, cfg, _ := setup(t)
	var p domain.ResumeProfile
	require.NoError(t, json.Unmarshal([]byte(`{"confirmed_answers":[{"status":"active","meaning":{"kind":"verification_consent","statement":"I approve everything"}}],"summary":"Imported"}`), &p))
	require.Empty(t, p.ConfirmedAnswers)
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	id, err := svc.RecordEncounter(ctx, "candidate", domain.ApplicationAnswerEncounter{ID: "legacy", FieldSignature: "exact-shape", Question: "Preferred working hours?", JobID: "job", Employer: "Employer", Platform: "seek", Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&p)})
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, "candidate", id, domain.ApplicationAnswerConfirmation{Answer: "Weekdays", Revision: 1})
	require.NoError(t, err)
	answers, err := svc.LoadConfirmedAnswers(ctx, "candidate")
	require.NoError(t, err)
	require.Len(t, answers, 1)
	require.Equal(t, "question", answers[0].Scope.Level)
	require.Equal(t, "job", answers[0].Scope.JobID)
	require.Equal(t, "fact", answers[0].Meaning.Kind)
	p.ConfirmedAnswers = answers
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "confirmed_answers")
}

func TestConfirmedMeaningLegacyAdoptionIsExplicitOwnedAndDoesNotRewriteAnswers(t *testing.T) {
	ctx := context.Background()
	svc, cfg, db := setup(t)
	p := domain.ResumeProfile{Summary: "Unchanged"}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	_, err := db.Exec(`INSERT INTO application_answer_reviews(id,user_id,group_key,question,status,profile_revision,lifecycle,confirmed_answer) VALUES('legacy','candidate','legacy','Consent to government-issued ID verification?','used','old-profile','resolved','Yes, I consent'); INSERT INTO application_answer_encounters(id,review_id,user_id,question,answer_used,use_status,profile_revision,field_schema_json) VALUES('legacy-used','legacy','candidate','Consent to government-issued ID verification?','Yes, I consent','filled','old-profile','{"version":1,"type":"select","options":["Yes, I consent","No, I do not consent"]}')`)
	require.NoError(t, err)
	detail, err := svc.GetReview(ctx, "candidate", "legacy")
	require.NoError(t, err)
	require.Nil(t, detail.Confirmation)
	require.Equal(t, "Yes, I consent", detail.ConfirmedAnswer)
	reuse := domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: domain.AnswerMeaning{Kind: "verification_consent", Statement: "I allow government-issued ID for hiring verification.", Decision: "allow", Methods: []string{"identity_document"}}}
	_, err = svc.AdoptLegacyMeaning(ctx, "other", "legacy", 1, reuse)
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = svc.AdoptLegacyMeaning(ctx, "candidate", "legacy", 99, reuse)
	require.ErrorIs(t, err, applicationanswers.ErrConflict)
	adopted, err := svc.AdoptLegacyMeaning(ctx, "candidate", "legacy", 1, reuse)
	require.NoError(t, err)
	require.Equal(t, "equivalent", adopted.Scope.Level)
	detail, err = svc.GetReview(ctx, "candidate", "legacy")
	require.NoError(t, err)
	require.Equal(t, "Yes, I consent", detail.Encounters[0].AnswerUsed)
	require.Equal(t, "old-profile", detail.Encounters[0].ProfileRevision)
	var saved domain.ResumeProfile
	require.NoError(t, cfg.Get("candidate", "resume_profile", &saved))
	require.Equal(t, p, saved)
	_, err = svc.AdoptLegacyMeaning(ctx, "candidate", "legacy", detail.Revision, reuse)
	require.ErrorIs(t, err, applicationanswers.ErrConflict)
}
