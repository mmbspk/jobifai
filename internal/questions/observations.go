package questions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
)

// Observe is deliberately best effort. Public content and authorization are
// never accepted from an application outcome, even a successful submission.
func (s *Store) Observe(ctx context.Context, source TrainingSource, replay string, event TrainingEventV1) error {
	if s == nil || s.DB == nil || source.Owner == "" || replay == "" || source.GrantID != "" {
		return nil
	}
	if event.Eligibility != "excluded" && event.Eligibility != "quarantined" {
		return nil
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	key, _ := json.Marshal([]any{source.Owner, replay, source.ConfirmationID, source.ConfirmationRevision, event.Prediction, event.Correction, event.Outcome, event.Reason})
	id := fmt.Sprintf("%x", sha256.Sum256(key))
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	_, err = s.DB.ExecContext(ctx, `INSERT INTO question_training_events(id,user_id,confirmation_id,confirmation_revision,review_revision,metadata)
 SELECT ?,?,NULLIF(?,''),?,?,? WHERE ?='' OR EXISTS (
 SELECT 1 FROM confirmed_application_answers a JOIN application_answer_reviews r ON r.id=a.review_id AND r.user_id=a.user_id
 WHERE a.id=? AND a.user_id=? AND a.review_id=? AND a.status='active' AND a.revision=? AND r.revision=? AND r.lifecycle='resolved')
 ON CONFLICT(id) DO NOTHING`, id, source.Owner, source.ConfirmationID, source.ConfirmationRevision, source.ReviewRevision, string(raw), source.ConfirmationID, source.ConfirmationID, source.Owner, source.ReviewID, source.ConfirmationRevision, source.ReviewRevision)
	if err != nil {
		return fmt.Errorf("record question training observation: %w", err)
	}
	return nil
}

// Withdraw is owner scoped and idempotent. The receipt remains marked as
// withdrawn until expiry so replay cannot reactivate an existing grant.
func (s *Store) Withdraw(ctx context.Context, owner string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE question_training_consents SET withdrawn_at=CURRENT_TIMESTAMP WHERE withdrawn_at IS NULL AND event_id IN (SELECT id FROM question_training_events WHERE user_id=?)`, owner); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE question_training_grants SET withdrawn_at=CURRENT_TIMESTAMP WHERE withdrawn_at IS NULL AND event_id IN (SELECT id FROM question_training_events WHERE user_id=?)`, owner); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) PruneTraining(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM question_training_events WHERE created_at<=datetime('now','-30 days')`)
	return err
}

// Observation records a resolution, never evidence of form acceptance.
// Version 1 denotes unavailable model lineage for historical proposals.
func Observation(shape Shape, model bool) TrainingEventV1 {
	e := TrainingEventV1{Version: 1, SemanticVersion: SemanticVersion, Concept: "unknown", Control: shape.Kind, Prediction: "deterministic", Verifier: "unchecked", Correction: "none", Outcome: "answered", Eligibility: "excluded", PolicyVersion: 1}
	if sem := Describe(shape.Text, shape.Help); sem.Key() != "" && trainingConcept(sem.Requirement.Concept) {
		e.Concept = sem.Requirement.Concept
	}
	if model {
		e.Prediction = "model"
		e.ModelVersion = 1
		e.PromptVersion = 1
	}
	return e
}

func trainingConcept(concept string) bool {
	switch concept {
	case "notice", "working_hours", "relocation.willing", "travel", "work_arrangement", "start_date":
		return true
	}
	return false
}

func (e TrainingEventV1) Reviewable() bool {
	return e.validate() == nil && e.PolicyVersion == 1 && e.Eligibility == "quarantined" && e.Verifier == "unchecked" && trainingConcept(e.Concept) && e.Outcome == "answered" && e.Prediction != "abstained" && (e.Reason == "" && e.Correction == "none" || e.Reason == "correction" && e.Correction == "candidate")
}
