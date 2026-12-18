package questions

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const TrainingPurpose = "qa_metadata_v1"

var ErrTrainingConflict = errors.New("training selection is unavailable")

// The opaque selection ID is used only by the authenticated management
// endpoints. Neither reviews nor exports include the owner's identity.
type TrainingChoice struct {
	ID        string          `json:"id"`
	Event     TrainingEventV1 `json:"event"`
	State     string          `json:"state"`
	ExpiresAt string          `json:"expires_at"`
}

const choiceQuery = `SELECT e.id,e.metadata,coalesce(g.expires_at,datetime(e.created_at,'+30 days')),
 CASE WHEN c.withdrawn_at IS NOT NULL OR g.withdrawn_at IS NOT NULL THEN 'withdrawn'
 WHEN c.rejected_at IS NOT NULL THEN 'rejected'
 WHEN g.event_id IS NOT NULL THEN 'approved'
 WHEN c.event_id IS NOT NULL THEN 'pending' ELSE 'available' END
 FROM question_training_events e
 JOIN confirmed_application_answers a ON a.id=e.confirmation_id AND a.user_id=e.user_id AND a.status='active' AND a.revision=e.confirmation_revision
 JOIN application_answer_reviews r ON r.id=a.review_id AND r.user_id=e.user_id AND r.lifecycle='resolved' AND r.revision=e.review_revision
 LEFT JOIN question_training_grants g ON g.event_id=e.id
 LEFT JOIN question_training_consents c ON c.event_id=e.id
 WHERE json_extract(a.meaning_json,'$.kind')='fact'
 AND e.created_at>datetime('now','-30 days') AND e.created_at<=CURRENT_TIMESTAMP
 AND (g.event_id IS NULL OR datetime(g.expires_at)>CURRENT_TIMESTAMP)
 AND ((?=0 AND e.user_id=?) OR (?=1 AND e.user_id<>? AND EXISTS(SELECT 1 FROM users WHERE id=? AND is_admin=1)
 AND c.event_id IS NOT NULL AND c.withdrawn_at IS NULL AND c.rejected_at IS NULL AND g.event_id IS NULL))`

func scanChoice(row interface{ Scan(...any) error }) (TrainingChoice, error) {
	var result TrainingChoice
	var raw string
	if err := row.Scan(&result.ID, &raw, &result.ExpiresAt, &result.State); err != nil {
		return result, err
	}
	if json.Unmarshal([]byte(raw), &result.Event) != nil || !result.Event.Reviewable() {
		return TrainingChoice{}, ErrTrainingConflict
	}
	return result, nil
}

func (s *Store) TrainingChoices(ctx context.Context, actor string, review bool) ([]TrainingChoice, error) {
	rows, err := s.DB.QueryContext(ctx, choiceQuery+" ORDER BY e.created_at DESC,e.id", review, actor, review, actor, actor)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []TrainingChoice{}
	for rows.Next() {
		item, err := scanChoice(rows)
		if errors.Is(err, ErrTrainingConflict) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// DecideTraining re-reads the exact event and role in the same transaction
// as the decision. Concurrent revisions and double clicks fail closed.
func (s *Store) DecideTraining(ctx context.Context, actor, id, action string, review bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	item, err := scanChoice(tx.QueryRowContext(ctx, choiceQuery+" AND e.id=?", review, actor, review, actor, actor, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrTrainingConflict
	}
	if err != nil {
		return err
	}
	var result sql.Result
	switch {
	case !review && action == "consent" && item.State == "available":
		raw, err := json.Marshal(item.Event)
		if err != nil {
			return err
		}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(TrainingPurpose+"\x00"+id+"\x00"+string(raw))))
		result, err = tx.ExecContext(ctx, "INSERT INTO question_training_consents(event_id,purpose,receipt_digest) VALUES(?,?,?)", id, TrainingPurpose, digest)
		if err != nil {
			return err
		}
	case !review && action == "withdraw" && (item.State == "pending" || item.State == "approved"):
		if item.State == "approved" {
			if _, err = tx.ExecContext(ctx, "UPDATE question_training_consents SET withdrawn_at=CURRENT_TIMESTAMP WHERE event_id=?", id); err != nil {
				return err
			}
			result, err = tx.ExecContext(ctx, "UPDATE question_training_grants SET withdrawn_at=CURRENT_TIMESTAMP WHERE event_id=?", id)
		} else {
			result, err = tx.ExecContext(ctx, "UPDATE question_training_consents SET withdrawn_at=CURRENT_TIMESTAMP WHERE event_id=?", id)
		}
	case review && item.State == "pending" && action == "approve":
		result, err = tx.ExecContext(ctx, `INSERT INTO question_training_grants(event_id,purpose,receipt_digest,reviewer_id,expires_at)
 SELECT event_id,purpose,receipt_digest,?,? FROM question_training_consents WHERE event_id=? AND withdrawn_at IS NULL AND rejected_at IS NULL AND consented_at<=CURRENT_TIMESTAMP`, actor, item.ExpiresAt, id)
	case review && item.State == "pending" && action == "reject":
		result, err = tx.ExecContext(ctx, "UPDATE question_training_consents SET rejected_at=CURRENT_TIMESTAMP WHERE event_id=?", id)
	default:
		return ErrTrainingConflict
	}
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return ErrTrainingConflict
	}
	return tx.Commit()
}
