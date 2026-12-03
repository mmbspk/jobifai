package applicationanswers_test

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/bot"
	"github.com/user/jobifai/internal/domain"
	"testing"
)

func TestOriginalAnswerFieldConfirmationIsAtomicAndMetadataImmutable(t *testing.T) {
	ctx := context.Background()
	svc, cfg, db := setup(t)
	svc.ConfirmMapping = bot.ConfirmFormMappingTx
	p := domain.ResumeProfile{Summary: "Fixture"}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	options := []string{"Yes, I consent", "No, I do not consent"}
	field := bot.SnapField{Ref: "f0", Label: "Do you consent to identity verification?", Type: bot.SnapTypeSelect, Options: options, Required: true, ControlID: "private-live-id"}
	snap := bot.StepSnapshot{Platform: "linkedin", EmployerKey: "Fixture", Fields: []bot.SnapField{field}}
	store := bot.DBMappingStore{DB: db, UserID: "candidate"}
	require.NoError(t, store.RecordProposals(ctx, snap, bot.StepInterpretation{Fields: []bot.FieldResolution{{Ref: "f0", Source: bot.SourceReview, Pending: true}}}))
	var mappingID string
	require.NoError(t, db.QueryRow(`SELECT id FROM form_field_mappings WHERE user_id='candidate'`).Scan(&mappingID))
	encounter := domain.ApplicationAnswerEncounter{ID: "original", FieldSignature: field.FieldSignature("linkedin"), MappingID: mappingID, Question: field.Label, Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&p), Field: &domain.ApplicationAnswerField{Version: 1, Type: "select", Options: options, OptionValues: []string{"Y", "N"}, Required: true}}
	id, err := svc.RecordEncounter(ctx, "candidate", encounter)
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, "candidate", id, domain.ApplicationAnswerConfirmation{Answer: "yes", Revision: 1})
	require.ErrorIs(t, err, domain.ErrInvalidAnswerField)
	var saved domain.ResumeProfile
	require.NoError(t, cfg.Get("candidate", "resume_profile", &saved))
	require.Equal(t, p, saved)
	var trust string
	require.NoError(t, db.QueryRow(`SELECT provenance FROM form_field_mappings WHERE id=?`, mappingID).Scan(&trust))
	require.Equal(t, "pending", trust)
	// A refreshed mapping must not replace the immutable captured choices.
	changed, _ := json.Marshal(bot.SnapField{Type: bot.SnapTypeSelect, Options: []string{"Changed option"}})
	_, err = db.Exec(`UPDATE form_field_mappings SET field_conditions_json=? WHERE id=?`, string(changed), mappingID)
	require.NoError(t, err)
	detail, err := svc.GetReview(ctx, "candidate", id)
	require.NoError(t, err)
	require.Equal(t, options, detail.Field.Options)
	require.Equal(t, options, detail.Encounters[0].Field.Options)
	require.Equal(t, []string{"Y", "N"}, detail.Field.OptionValues)
	encounter.Field.Options = []string{"Altered observation"}
	_, err = svc.RecordEncounter(ctx, "candidate", encounter)
	require.ErrorIs(t, err, applicationanswers.ErrConflict)
	// Restore the compatible current mapping; choosing its exact option succeeds.
	original, _ := json.Marshal(field)
	_, err = db.Exec(`UPDATE form_field_mappings SET field_conditions_json=? WHERE id=?`, string(original), mappingID)
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, "candidate", id, domain.ApplicationAnswerConfirmation{Answer: "Yes, I consent", Revision: 1})
	require.NoError(t, err)
	detail, err = svc.GetReview(ctx, "candidate", id)
	require.NoError(t, err)
	require.Equal(t, "resolved", detail.Lifecycle)
	require.Empty(t, detail.Encounters[0].AnswerUsed)
}

func TestOriginalAnswerFieldLegacyMetadataIsOwnedAndUsesOriginalChoices(t *testing.T) {
	ctx := context.Background()
	svc, cfg, db := setup(t)
	p := domain.ResumeProfile{}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	field := bot.SnapField{Type: bot.SnapTypeSelect, Options: []string{"Refreshed option"}, Label: "Choice?"}
	raw, _ := json.Marshal(field)
	_, err := db.Exec(`INSERT INTO form_field_mappings(id,user_id,field_sig,schema_version,field_conditions_json) VALUES('owned','candidate','owned',4,?),('foreign','other','foreign',4,?)`, string(raw), string(raw))
	require.NoError(t, err)
	for _, mapping := range []string{"owned", "foreign"} {
		id, err := svc.RecordEncounter(ctx, "candidate", domain.ApplicationAnswerEncounter{ID: mapping, MappingID: mapping, FieldSignature: mapping, Question: "Choice?", Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&p), ContextKey: `{"Options":["Original option"],"Values":["original"],"Required":true}`})
		require.NoError(t, err)
		detail, err := svc.GetReview(ctx, "candidate", id)
		require.NoError(t, err)
		if mapping == "owned" {
			require.NotNil(t, detail.Field)
			require.Equal(t, []string{"Original option"}, detail.Field.Options)
		} else {
			require.Nil(t, detail.Field)
		}
	}
}
