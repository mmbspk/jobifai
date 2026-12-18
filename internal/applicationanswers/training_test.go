package applicationanswers_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

func TestTrainingGrantCorrectionAndDeletion(t *testing.T) {
	svc, cfg, db := setup(t)
	ctx := context.Background()
	store := &questions.Store{DB: db}
	_, err := db.Exec("UPDATE users SET is_admin=1 WHERE id='other'")
	require.NoError(t, err)
	p := domain.ResumeProfile{Summary: "Fixture"}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	confirm := func(key, question string) {
		require.NoError(t, cfg.Get("candidate", "resume_profile", &p))
		id, err := svc.RecordEncounter(ctx, "candidate", domain.ApplicationAnswerEncounter{ID: key, FieldSignature: key, Question: question, Status: "suggested", ProposedAnswer: "private@fixture.test", Source: "llm", Employer: "Private Employer", ProfileRevision: applicationanswers.ProfileRevision(&p), Field: &domain.ApplicationAnswerField{Version: 1, Type: "text"}})
		require.NoError(t, err)
		_, err = svc.Confirm(ctx, "candidate", id, domain.ApplicationAnswerConfirmation{Answer: "3 months", Revision: 1})
		require.NoError(t, err)
	}
	confirm("original", "Notice period")
	_, err = knowledge.ExportTraining(ctx, db, "candidate")
	require.Error(t, err)
	export := func() knowledge.TrainingDataset {
		data, err := knowledge.ExportTraining(ctx, db, "other")
		require.NoError(t, err)
		raw, err := json.Marshal(data)
		require.NoError(t, err)
		for _, secret := range []string{"private@fixture.test", "3 months", "Private Employer", "original", "user_id", "receipt_digest"} {
			require.NotContains(t, string(raw), secret)
		}
		return data
	}
	require.Equal(t, knowledge.TrainingCounts{Quarantined: 1}, export().Counts)
	_, err = db.Exec(`INSERT INTO question_training_grants(event_id,receipt_digest,purpose,reviewer_id,expires_at) SELECT id,lower(hex(randomblob(32))),'qa_metadata_v1','other',datetime('now','+1 day') FROM question_training_events`)
	require.NoError(t, err)
	data := export()
	require.Len(t, data.Authorized, 1)
	require.True(t, data.Current(ctx, db, "other"))
	_, err = db.Exec("UPDATE question_training_grants SET expires_at=CURRENT_TIMESTAMP")
	require.NoError(t, err)
	require.False(t, data.Current(ctx, db, "other"))
	require.Empty(t, export().Authorized)
	_, err = db.Exec("UPDATE question_training_grants SET expires_at=datetime('now','+1 day')")
	require.NoError(t, err)
	require.Equal(t, "model", data.Authorized[0].Prediction)
	require.Equal(t, "candidate", data.Authorized[0].Correction)
	require.NoError(t, store.Withdraw(ctx, "other"))
	require.Len(t, export().Authorized, 1)
	require.NoError(t, store.Withdraw(ctx, "candidate"))
	require.False(t, data.Current(ctx, db, "other"))
	require.Empty(t, export().Authorized)
	_, err = db.Exec("UPDATE confirmed_application_answers SET revision=revision+1")
	require.NoError(t, err)
	require.Zero(t, export().Counts)
	var n int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM question_training_grants").Scan(&n))
	require.Zero(t, n)
	_, err = db.Exec("DROP TABLE question_training_grants; DROP TRIGGER question_training_revoke; DROP TABLE question_training_events")
	require.NoError(t, err)
	confirm("later", "When can you start?")
}

func TestTrainingSyntheticReplayRequiresCurrentIndependentSupport(t *testing.T) {
	_, _, db := setup(t)
	ctx := context.Background()
	store := &questions.Store{DB: db}
	_, err := db.Exec("UPDATE users SET is_admin=1 WHERE id='other'")
	require.NoError(t, err)
	shape := questions.Shape{Text: "Are you willing to relocate?", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}}
	req := questions.Describe(shape.Text, "").Requirement
	options, ok := questions.DeriveOptionMeanings(req, shape.Options)
	require.True(t, ok)
	export := func() knowledge.TrainingDataset {
		data, err := knowledge.ExportTraining(ctx, db, "other")
		require.NoError(t, err)
		return data
	}
	for _, owner := range []string{"candidate", "candidate", "other"} {
		require.NoError(t, store.RecordVerified(ctx, owner, shape, req, options, nil))
		if owner == "candidate" {
			require.Empty(t, export().Synthetic)
		}
	}
	data := export()
	require.Len(t, data.Synthetic, 1)
	require.Equal(t, []string{"yes"}, data.Synthetic[0].Choices)
	require.NoError(t, store.ReportRejected(ctx, "candidate", questions.Signature(shape)))
	require.Empty(t, export().Synthetic)
	require.False(t, data.Current(ctx, db, "other"))
	require.NoError(t, store.ReportRejected(ctx, "other", questions.Signature(shape)))
	_, ok, err = store.Lookup(ctx, shape)
	require.NoError(t, err)
	require.False(t, ok)
}
