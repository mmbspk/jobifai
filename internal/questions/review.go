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
	Actor     string `json:"actor,omitempty"`
	Kind      string `json:"kind"`
	Reason    string `json:"reason,omitempty"`
	CreatedAt string `json:"created_at"`
}

func (s *Store) changeState(ctx context.Context, sig, actor, state, reason string, from []string, clearConfirmations bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var current string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM question_meanings WHERE signature=?`, sig).Scan(&current); errors.Is(err, sql.ErrNoRows) {
		return ErrUnknownMeaning
	} else if err != nil {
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
		if _, err := tx.ExecContext(ctx, `UPDATE question_meanings SET version=version+1 WHERE signature=?`, sig); err != nil {
			return err
		}
	}
	if err := setStateTx(ctx, tx, sig, actor, state, reason); err != nil {
		return err
	}
	return tx.Commit()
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

// Reset returns a retired or disputed meaning to candidate with its
// confirmations and rejections cleared, so it is used again only after
// distinct users' verified readings agree afresh.
func (s *Store) Reset(ctx context.Context, sig, actor string) error {
	if actor == "" {
		return errors.New("resetting a meaning requires an actor")
	}
	return s.changeState(ctx, sig, actor, StateCandidate, "Reset for fresh confirmation", []string{StateRetired, StateDisputed}, true)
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
	result, err := tx.ExecContext(ctx, `INSERT INTO question_meaning_rejections(user_id,signature) SELECT ?,signature FROM question_meanings WHERE signature=? ON CONFLICT(user_id,signature) DO NOTHING`, user, sig)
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
	rows, err := s.DB.QueryContext(ctx, `SELECT id,signature,COALESCE(user_id,''),kind,reason,created_at FROM question_meaning_events ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Signature, &e.Actor, &e.Kind, &e.Reason, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
