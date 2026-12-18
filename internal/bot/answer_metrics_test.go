package bot

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestAnswerOutcomesClassifyEverySource(t *testing.T) {
	for _, tc := range []struct {
		r       FieldResolution
		outcome string
	}{
		{FieldResolution{Source: SourceProfile, Action: ActionFill}, AnswerOutcomeProfile},
		{FieldResolution{Source: SourcePreferences, Action: ActionFill}, AnswerOutcomeProfile},
		{FieldResolution{Source: SourceFact, Action: ActionFill}, AnswerOutcomeFact},
		{FieldResolution{Source: SourceMapping, Action: ActionFill}, AnswerOutcomeMapping},
		{FieldResolution{Source: SourceDocument, Action: ActionFill}, AnswerOutcomeDocument},
		{FieldResolution{Source: SourceDeterministic, Action: ActionUpload}, AnswerOutcomeDocument},
		{FieldResolution{Source: SourceLLM, Action: ActionFill}, AnswerOutcomeModel},
		{FieldResolution{Source: SourceReview, Action: ActionSkip, Reason: PendingOptional}, AnswerOutcomeBlank},
		{FieldResolution{Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingMissingProfile}, AnswerOutcomeAsked},
		{FieldResolution{Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingInvalidOption}, AnswerOutcomeHeld},
		{FieldResolution{Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingMalformedOutput}, AnswerOutcomeFailed},
	} {
		outcome, _ := answerOutcome(tc.r)
		assert.Equal(t, tc.outcome, outcome, "%+v", tc.r)
	}
}

func TestAnswerOutcomesCountEachFieldOnceWithItsFinalOutcome(t *testing.T) {
	db := openMappingDB(t)
	_, err := db.Exec(`INSERT INTO users(id,email,password_hash) VALUES('candidate','candidate@fixture.test','fixture')`)
	require.NoError(t, err)
	b := New(Config{DB: db, UserID: "candidate", Platform: domain.PlatformLinkedIn})
	lazy := &lazyDocGen{b: b, attemptID: "attempt-1"}
	snap := makeSnap(SnapField{Ref: "f0", Type: SnapTypeText, Label: "Years in a similar role", Required: true}, SnapField{Ref: "f1", Type: SnapTypeText, Label: "Anything else?"})
	first := StepInterpretation{Fields: []FieldResolution{{Ref: "f0", Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingUnverified}, {Ref: "f1", Source: SourceReview, Action: ActionSkip, Reason: PendingOptional}}}
	b.recordAnswerOutcomes(context.Background(), lazy, snap, first)
	rescan := StepInterpretation{Fields: []FieldResolution{{Ref: "f0", Source: SourceLLM, Action: ActionFill, Value: "4"}, {Ref: "f1", Source: SourceReview, Action: ActionSkip, Reason: PendingOptional}}}
	b.recordAnswerOutcomes(context.Background(), lazy, snap, rescan)
	rows, err := db.Query(`SELECT outcome,reason,required FROM answer_outcomes WHERE attempt_id='attempt-1' ORDER BY required DESC`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var got [][3]any
	for rows.Next() {
		var outcome, reason string
		var required int
		require.NoError(t, rows.Scan(&outcome, &reason, &required))
		got = append(got, [3]any{outcome, reason, required})
	}
	assert.Equal(t, [][3]any{{AnswerOutcomeModel, "", 1}, {AnswerOutcomeBlank, string(PendingOptional), 0}}, got)
	var text int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM answer_outcomes WHERE field_key LIKE '%similar%' OR reason LIKE '%4%'`).Scan(&text))
	assert.Zero(t, text, "no question text or answers are stored")

	b.recordAnswerOutcomes(context.Background(), &lazyDocGen{b: b}, snap, rescan)
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM answer_outcomes`).Scan(&count))
	assert.Equal(t, 2, count, "nothing is recorded without an attempt")
}

func TestTrainingOutcomeReplayAndOutage(t *testing.T) {
	db := openMappingDB(t)
	_, err := db.Exec("INSERT INTO users(id,email,password_hash) VALUES('candidate','candidate@fixture.test','fixture')")
	require.NoError(t, err)
	b := New(Config{DB: db, UserID: "candidate"})
	lazy := &lazyDocGen{b: b, attemptID: "attempt-1"}
	const secret = "private@fixture.test"
	snap := makeSnap(SnapField{Ref: "f0", Type: SnapTypeText, Label: "Notice period"}, SnapField{Ref: "f1", Type: SnapTypeText, Label: secret, HelpText: secret, ValidationErr: secret})
	snap.Platform = secret
	interp := StepInterpretation{Fields: []FieldResolution{{Ref: "f0", Action: ActionFill, Source: SourceLLM, Value: secret}, {Ref: "f1", Pending: true, Action: ActionSkip, Reason: secret}}}
	for range 2 {
		b.recordAnswerOutcomes(context.Background(), lazy, snap, interp)
		b.reportValidation(context.Background(), lazy, snap, interp, []string{"f0", "f1"}, []string{"f0"})
	}
	var count int
	var raw string
	require.NoError(t, db.QueryRow("SELECT COUNT(*),group_concat(metadata) FROM question_training_events").Scan(&count, &raw))
	require.Equal(t, 4, count)
	require.NotContains(t, raw, secret)
	for _, term := range []string{"model", "abstained", "validation_rejected", "technical", "excluded"} {
		require.Contains(t, raw, term)
	}
	require.NoError(t, db.QueryRow("SELECT group_concat(platform||reason||field_key) FROM answer_outcomes").Scan(&raw))
	require.NotContains(t, raw, secret)
	_, err = db.Exec("DROP TABLE question_training_events")
	require.NoError(t, err)
	lazy.attemptID = "attempt-2"
	b.recordAnswerOutcomes(context.Background(), lazy, snap, interp)
	b.reportValidation(context.Background(), lazy, snap, interp, []string{"f0", "f1"}, []string{"f0"})
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM answer_outcomes").Scan(&count))
	require.Equal(t, 4, count)
}
