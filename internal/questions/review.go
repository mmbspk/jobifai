package questions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/user/jobifai/internal/answerkit"
)

// MinRejections is how many distinct users' forms must reject answers rendered
// from a verified meaning before it is disputed automatically.
const MinRejections = 2

var ErrUnknownMeaning = errors.New("question meaning not found")

// Entry is one catalogued meaning for review. It contains question wording
// and interpretation only, never anyone's answers or facts.
type Entry struct {
	Signature     string                `json:"signature"`
	Shape         Shape                 `json:"shape"`
	Requirement   answerkit.Requirement `json:"requirement"`
	Options       []OptionMeaning       `json:"options,omitempty"`
	State         string                `json:"state"`
	StateReason   string                `json:"state_reason,omitempty"`
	Version       int                   `json:"version"`
	Confirmations int                   `json:"confirmations"`
	Users         int                   `json:"users"`
	Sightings     int                   `json:"sightings"`
	Rejections    int                   `json:"rejections"`
	UpdatedAt     string                `json:"updated_at"`
}

// Event is one change to a meaning. Actor is empty for automatic changes.
type Event struct {
	ID        int64  `json:"id"`
	Signature string `json:"signature"`
	// Actor is the acting user ID, kept for audit queries but never sent to
	// clients; ActorEmail is shown for admin actions only.
	Actor string `json:"-"`
	// ActorEmail is set for admin actions (retire, reset, approve and an
	// admin's own verification) only.
	ActorEmail string `json:"actor_email,omitempty"`
	Kind       string `json:"kind"`
	Reason     string `json:"reason,omitempty"`
	CreatedAt  string `json:"created_at"`
}

func (s *Store) changeState(ctx context.Context, sig, actor, state, reason string, from []string, clearConfirmations bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if found, err := lockMeaningTx(ctx, tx, sig); err != nil {
		return err
	} else if !found {
		return ErrUnknownMeaning
	}
	var current string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM question_meanings WHERE signature=?`, sig).Scan(&current); err != nil {
		return err
	}
	allowed := false
	for _, f := range from {
		allowed = allowed || current == f
	}
	if !allowed {
		return nil
	}
	if clearConfirmations {
		for _, table := range []string{"question_meaning_confirmations", "question_meaning_rejections"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE signature=?`, sig); err != nil {
				return err
			}
		}
		// Clear the stored reading too, so a wrong interpretation is replaced
		// by the next verified reading rather than disputing it.
		if _, err := tx.ExecContext(ctx, `UPDATE question_meanings SET version=version+1,requirement_json='',options_json='[]' WHERE signature=?`, sig); err != nil {
			return err
		}
	}
	if err := setStateTx(ctx, tx, sig, actor, state, reason); err != nil {
		return err
	}
	return tx.Commit()
}

// lockMeaningTx takes the write lock by touching the row before any read, so
// concurrent changes serialize. It reports whether the meaning exists.
func lockMeaningTx(ctx context.Context, tx *sql.Tx, sig string) (bool, error) {
	result, err := tx.ExecContext(ctx, `UPDATE question_meanings SET signature=signature WHERE signature=?`, sig)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// Retire stops a meaning from answering anyone's questions immediately. The
// model path handles the question again; learning cannot bring it back.
func (s *Store) Retire(ctx context.Context, sig, actor, reason string) error {
	reason = strings.TrimSpace(reason)
	if actor == "" || reason == "" {
		return errors.New("retiring a meaning requires an actor and a reason")
	}
	return s.changeState(ctx, sig, actor, StateRetired, reason, []string{StateCandidate, StateVerified, StateDisputed}, false)
}

// Reset returns a retired or disputed meaning to candidate and clears its
// stored reading, confirmations and rejections. The next verified reading
// becomes the new candidate meaning, used once distinct users agree on it.
func (s *Store) Reset(ctx context.Context, sig, actor string) error {
	if actor == "" {
		return errors.New("resetting a meaning requires an actor")
	}
	return s.changeState(ctx, sig, actor, StateCandidate, "Reset: the stored reading was cleared for fresh interpretation", []string{StateRetired, StateDisputed}, true)
}

// Approve lets an admin verify a candidate meaning whose stored reading they
// reviewed. A candidate with a cleared reading (after a reset) cannot be
// approved: there is nothing to approve yet.
func (s *Store) Approve(ctx context.Context, sig, actor string) error {
	if actor == "" {
		return errors.New("approving a meaning requires an actor")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if found, err := lockMeaningTx(ctx, tx, sig); err != nil {
		return err
	} else if !found {
		return ErrUnknownMeaning
	}
	var state, reading string
	if err := tx.QueryRowContext(ctx, `SELECT state,requirement_json FROM question_meanings WHERE signature=?`, sig).Scan(&state, &reading); err != nil {
		return err
	}
	if state != StateCandidate || reading == "" {
		return nil
	}
	if err := setStateTx(ctx, tx, sig, actor, StateVerified, "Approved by an admin"); err != nil {
		return err
	}
	return tx.Commit()
}

// ReportRejected records that this user's form rejected an answer rendered
// from the meaning. Rejections from MinRejections distinct users dispute it.
func (s *Store) ReportRejected(ctx context.Context, user, sig string) error {
	if user == "" || sig == "" {
		return errors.New("a rejection needs an owner and a meaning")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if found, err := lockMeaningTx(ctx, tx, sig); err != nil || !found {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO question_meaning_rejections(user_id,signature) VALUES(?,?) ON CONFLICT(user_id,signature) DO NOTHING`, user, sig)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return tx.Commit()
	}
	if err := eventTx(ctx, tx, sig, user, "rejected", "An employer's form rejected an answer rendered from this meaning"); err != nil {
		return err
	}
	var state string
	var rejections int
	if err := tx.QueryRowContext(ctx, `SELECT state,(SELECT COUNT(*) FROM question_meaning_rejections WHERE signature=?) FROM question_meanings WHERE signature=?`, sig, sig).Scan(&state, &rejections); err != nil {
		return err
	}
	if state == StateVerified && rejections >= MinRejections {
		if err := setStateTx(ctx, tx, sig, "", StateDisputed, "Employers' forms rejected answers from this meaning for distinct users"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RecordSampled notes that a catalog hit was sent back through the model path
// for independent re-verification.
func (s *Store) RecordSampled(ctx context.Context, user, sig string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := eventTx(ctx, tx, sig, user, "sampled", "Sent back through independent verification"); err != nil {
		return err
	}
	return tx.Commit()
}

// List returns catalogued meanings for review, most recently changed first.
func (s *Store) List(ctx context.Context, state string, limit int) ([]Entry, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	query := `SELECT m.signature,m.shape_json,m.requirement_json,m.options_json,m.state,m.state_reason,m.version,m.updated_at,
 (SELECT COUNT(*) FROM question_meaning_confirmations c WHERE c.signature=m.signature),
 (SELECT COUNT(*) FROM question_meaning_sightings g WHERE g.signature=m.signature),
 (SELECT COALESCE(SUM(seen_count),0) FROM question_meaning_sightings g WHERE g.signature=m.signature),
 (SELECT COUNT(*) FROM question_meaning_rejections r WHERE r.signature=m.signature)
 FROM question_meanings m`
	args := []any{}
	if state != "" {
		query += ` WHERE m.state=?`
		args = append(args, state)
	}
	query += ` ORDER BY m.updated_at DESC, m.signature LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var shape, req, opts string
		if err := rows.Scan(&e.Signature, &shape, &req, &opts, &e.State, &e.StateReason, &e.Version, &e.UpdatedAt, &e.Confirmations, &e.Users, &e.Sightings, &e.Rejections); err != nil {
			return nil, err
		}
		for _, part := range []struct {
			raw string
			dst any
		}{{shape, &e.Shape}, {req, &e.Requirement}, {opts, &e.Options}} {
			if part.raw == "" {
				continue // reset: no stored reading until the next verified one
			}
			if err := json.Unmarshal([]byte(part.raw), part.dst); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Events returns recent changes, newest first.
func (s *Store) Events(ctx context.Context, limit int) ([]Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT e.id,e.signature,COALESCE(e.user_id,''),CASE WHEN e.kind IN ('retired','candidate','verified') THEN COALESCE(u.email,'') ELSE '' END,e.kind,e.reason,e.created_at
 FROM question_meaning_events e LEFT JOIN users u ON u.id=e.user_id ORDER BY e.created_at DESC, e.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Signature, &e.Actor, &e.ActorEmail, &e.Kind, &e.Reason, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
