package facts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
)

var ErrProjectionStale = errors.New("candidate sources changed; refresh fact projection")

type Store struct {
	DB *sql.DB
	// Now is the projection clock. Derived durations for ongoing roles are
	// valid for one day, so a projection built on another day is stale.
	Now func() time.Time
}

func (s *Store) today() string {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return now().UTC().Format("2006-01-02")
}

// Refresh reads authoritative sources and replaces the projection in one owned
// transaction. No caller-supplied facts or source revisions can be published.
// Save transactions only set a dirty marker, so source saves remain free of
// model calls and background processing failures. Call before using the index.
func (s *Store) Refresh(ctx context.Context, user string) (Projection, error) {
	if user == "" {
		return Projection{}, errors.New("fact refresh requires owner")
	}
	started := time.Now()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Projection{}, err
	}
	defer func() { _ = tx.Rollback() }()
	// Acquire the write lock before reading sources. A concurrent edit cannot
	// commit between the source read and publication of the resulting index.
	if _, err = tx.ExecContext(ctx, `INSERT INTO candidate_fact_projections(user_id) VALUES(?) ON CONFLICT(user_id) DO UPDATE SET user_id=excluded.user_id`, user); err != nil {
		return Projection{}, err
	}
	var profile domain.ResumeProfile
	var prefs domain.WorkPreferences
	for key, dst := range map[string]any{"resume_profile": &profile, "work_preferences": &prefs} {
		var raw string
		err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE user_id=? AND key=?`, user, key).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return Projection{}, err
		}
		if err = json.Unmarshal([]byte(raw), dst); err != nil {
			return Projection{}, fmt.Errorf("decode candidate source %s: %w", key, err)
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,revision,status,original_json,meaning_json,scope_json FROM confirmed_application_answers WHERE user_id=? ORDER BY id`, user)
	if err != nil {
		return Projection{}, err
	}
	var confirmations []domain.ConfirmedApplicationAnswer
	for rows.Next() {
		var a domain.ConfirmedApplicationAnswer
		var original, meaning, scope string
		if err = rows.Scan(&a.ID, &a.Revision, &a.Status, &original, &meaning, &scope); err != nil {
			_ = rows.Close()
			return Projection{}, err
		}
		for _, part := range []struct {
			raw string
			dst any
		}{{original, &a.Original}, {meaning, &a.Meaning}, {scope, &a.Scope}} {
			if err = json.Unmarshal([]byte(part.raw), part.dst); err != nil {
				_ = rows.Close()
				return Projection{}, err
			}
		}
		confirmations = append(confirmations, a)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return Projection{}, err
	}
	asOf, _ := time.Parse("2006-01-02", s.today())
	projection, err := Build(user, profile, prefs, confirmations, asOf)
	if err != nil {
		return Projection{}, err
	}
	o, err := readOrigins(ctx, tx, user, "")
	if err != nil {
		return Projection{}, err
	}
	projection.applyOrigins(o)
	if err = db.RecordServerWorkTx(tx, domain.ResourceUsageEvent{
		ID:           uuid.NewString(),
		UserID:       user,
		OperationID:  "profile-projection:" + projection.SourceRevision,
		Quantity:     float64(time.Since(started)) / float64(time.Millisecond),
		Unit:         "server_wall_ms",
		DurationMS:   time.Since(started).Milliseconds(),
		Success:      true,
		WorkCategory: "profile_projection",
	}); err != nil {
		return Projection{}, err
	}
	if err = replaceTx(ctx, tx, projection, s.today()); err != nil {
		return Projection{}, err
	}
	if err = tx.Commit(); err != nil {
		return Projection{}, err
	}
	return projection, nil
}

func replaceTx(ctx context.Context, tx *sql.Tx, p Projection, asOf string) error {
	// The projection is rebuilt whole from authoritative sources. Historical
	// application records and exact submitted answers live elsewhere and are
	// never modified here.
	if _, err := tx.ExecContext(ctx, `DELETE FROM candidate_fact_links WHERE user_id=?`, p.Owner); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM candidate_facts WHERE user_id=?`, p.Owner); err != nil {
		return err
	}
	for _, f := range p.Facts {
		raw, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO candidate_facts(user_id,id,concept,fact_hash,definition_json,state) VALUES(?,?,?,?,?,?)`, p.Owner, f.ID, f.Concept, digest(f), string(raw), f.Status); err != nil {
			return err
		}
	}
	for _, link := range p.Links {
		if _, err := tx.ExecContext(ctx, `INSERT INTO candidate_fact_links(user_id,from_id,to_id,relation) VALUES(?,?,?,?)`, p.Owner, link.From, link.To, link.Relation); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE candidate_fact_projections SET source_revision=?,projection_version=?,dirty=0,as_of=? WHERE user_id=?`, p.SourceRevision, ProjectionVersion, asOf, p.Owner)
	return err
}

// Find retrieves current owned evidence by concept. A dirty projection is an
// operational preparation state, not evidence that candidate information is
// missing. Callers can Refresh or use current sources directly instead.
func (s *Store) Find(ctx context.Context, user, concept string) ([]answerkit.Fact, error) {
	return s.query(ctx, user, `SELECT f.definition_json FROM candidate_facts f WHERE f.user_id=? AND f.state='current' AND f.concept=? ORDER BY f.id LIMIT 200`, user, concept)
}

func (s *Store) query(ctx context.Context, user, query string, args ...any) ([]answerkit.Fact, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.currentProjection(ctx, tx, user); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	out := []answerkit.Fact{}
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			_ = rows.Close()
			return nil, err
		}
		var f answerkit.Fact
		if err = json.Unmarshal([]byte(raw), &f); err != nil {
			_ = rows.Close()
			return nil, err
		}
		f.Owner = user
		out = append(out, f)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func (s *Store) currentProjection(ctx context.Context, tx *sql.Tx, user string) error {
	if user == "" {
		return ErrProjectionStale
	}
	var dirty, version int
	var asOf string
	err := tx.QueryRowContext(ctx, `SELECT dirty,projection_version,as_of FROM candidate_fact_projections WHERE user_id=?`, user).Scan(&dirty, &version, &asOf)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrProjectionStale
	}
	if err != nil {
		return err
	}
	if dirty != 0 || version != ProjectionVersion || asOf != s.today() {
		return ErrProjectionStale
	}
	return nil
}
