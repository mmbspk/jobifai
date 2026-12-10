package facts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
)

var ErrProjectionStale = errors.New("candidate sources changed; refresh fact projection")

type Store struct{ DB *sql.DB }

// Refresh reads authoritative sources and replaces the projection in one owned
// transaction. No caller-supplied facts or source revisions can be published.
// Save transactions only set a dirty marker, so source saves remain free of
// model calls and background processing failures. Call before using the index.
func (s *Store) Refresh(ctx context.Context, user string) (Projection, error) {
	if user == "" {
		return Projection{}, errors.New("fact refresh requires owner")
	}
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
	projection, err := Build(user, profile, prefs, confirmations)
	if err != nil {
		return Projection{}, err
	}
	if err = replaceTx(ctx, tx, projection); err != nil {
		return Projection{}, err
	}
	if err = tx.Commit(); err != nil {
		return Projection{}, err
	}
	return projection, nil
}

func replaceTx(ctx context.Context, tx *sql.Tx, p Projection) error {
	// Withdrawn sources stay addressable for dependency checks. Historical
	// application records and exact submitted answers are never modified.
	if _, err := tx.ExecContext(ctx, `UPDATE candidate_facts SET state='withdrawn' WHERE user_id=?`, p.Owner); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM candidate_fact_links WHERE user_id=?`, p.Owner); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM candidate_fact_search WHERE user_id=?`, p.Owner); err != nil {
		return err
	}
	for _, f := range p.Facts {
		raw, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO candidate_facts(user_id,id,concept,fact_hash,definition_json,state) VALUES(?,?,?,?,?,?) ON CONFLICT(user_id,id) DO UPDATE SET concept=excluded.concept,fact_hash=excluded.fact_hash,definition_json=excluded.definition_json,state=excluded.state`, p.Owner, f.ID, f.Concept, digest(f), string(raw), f.Status); err != nil {
			return err
		}
		var passages []string
		for _, e := range f.Evidence {
			if e.Quote != "" {
				passages = append(passages, e.Quote)
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO candidate_fact_search(user_id,fact_id,passage) VALUES(?,?,?)`, p.Owner, f.ID, strings.Join(passages, "\n")); err != nil {
			return err
		}
	}
	for _, link := range p.Links {
		if _, err := tx.ExecContext(ctx, `INSERT INTO candidate_fact_links(user_id,from_id,to_id,relation) VALUES(?,?,?,?)`, p.Owner, link.From, link.To, link.Relation); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE candidate_fact_projections SET source_revision=?,projection_version=?,dirty=0 WHERE user_id=?`, p.SourceRevision, ProjectionVersion, p.Owner)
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
	if err = currentProjection(ctx, tx, user); err != nil {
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

func currentProjection(ctx context.Context, tx *sql.Tx, user string) error {
	if user == "" {
		return ErrProjectionStale
	}
	var dirty, version int
	err := tx.QueryRowContext(ctx, `SELECT dirty,projection_version FROM candidate_fact_projections WHERE user_id=?`, user).Scan(&dirty, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrProjectionStale
	}
	if err != nil {
		return err
	}
	if dirty != 0 || version != ProjectionVersion {
		return ErrProjectionStale
	}
	return nil
}

// Search treats input as literal words, not a model-authored FTS expression.
// It retrieves evidence candidates only; neither ranking nor similarity grants
// truth, scope or permission. Empty results are not proof of a missing fact.
func (s *Store) Search(ctx context.Context, user, text string, limit int) ([]answerkit.Fact, error) {
	words := strings.Fields(text)
	if len(words) > 16 {
		words = words[:16]
	}
	if len(words) == 0 {
		return []answerkit.Fact{}, nil
	}
	for i, w := range words {
		words[i] = "\"" + strings.ReplaceAll(w, "\"", "\"\"") + "\""
	}
	if limit <= 0 || limit > 20 {
		limit = 20
	}
	return s.query(ctx, user, `SELECT f.definition_json FROM candidate_fact_search s JOIN candidate_facts f ON f.user_id=s.user_id AND f.id=s.fact_id WHERE candidate_fact_search MATCH ? AND s.user_id=? AND f.state='current' ORDER BY rank LIMIT ?`, strings.Join(words, " OR "), user, limit)
}

// RecordDependencies pins an answer to the precise fact definitions it used.
// It succeeds only if those definitions still match the current owned index.
// This is audit/invalidation metadata, never permission to fill or submit.
func (s *Store) RecordDependencies(ctx context.Context, user, answer string, used []answerkit.Fact) error {
	if answer == "" || len(used) == 0 {
		return errors.New("answer dependencies required")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE candidate_fact_projections SET user_id=user_id WHERE user_id=?`, user); err != nil {
		return err
	}
	if err = currentProjection(ctx, tx, user); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM candidate_answer_dependencies WHERE user_id=? AND answer_id=?`, user, answer); err != nil {
		return err
	}
	for _, f := range used {
		if f.Owner != user || f.ID == "" {
			return ErrProjectionStale
		}
		var hash string
		if err = tx.QueryRowContext(ctx, `SELECT fact_hash FROM candidate_facts WHERE user_id=? AND id=? AND state='current'`, user, f.ID).Scan(&hash); err != nil {
			return err
		}
		if hash != digest(f) {
			return ErrProjectionStale
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO candidate_answer_dependencies(user_id,answer_id,fact_id,fact_hash) VALUES(?,?,?,?)`, user, answer, f.ID, hash); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DependenciesCurrent must be checked before downstream reuse and effects.
// Source edits block all reuse until refresh; afterwards only changed/withdrawn
// dependencies invalidate an answer. Rebuilding indexes alone changes no hashes.
func (s *Store) DependenciesCurrent(ctx context.Context, user, answer string) (bool, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = currentProjection(ctx, tx, user); err != nil {
		if errors.Is(err, ErrProjectionStale) {
			return false, nil
		}
		return false, err
	}
	var count, stale int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN f.state<>'current' OR f.fact_hash<>d.fact_hash THEN 1 ELSE 0 END),0) FROM candidate_answer_dependencies d JOIN candidate_facts f ON f.user_id=d.user_id AND f.id=d.fact_id WHERE d.user_id=? AND d.answer_id=?`, user, answer).Scan(&count, &stale)
	if err != nil {
		return false, err
	}
	return count > 0 && stale == 0, tx.Commit()
}
