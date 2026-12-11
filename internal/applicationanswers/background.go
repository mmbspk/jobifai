package applicationanswers

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/user/jobifai/internal/domain"
)

// MinOptionalSightings is how often an optional question must have been seen
// before background answering spends anything on it, and before it is listed
// for the candidate to answer.
const MinOptionalSightings = 2

// backgroundRevision identifies the saved information a background check
// used: the profile and the work preferences.
func backgroundRevision(p *domain.ResumeProfile, prefs domain.WorkPreferences) string {
	return digest([]string{ProfileRevision(p), AnswersRevision(p, prefs)})
}

// BackgroundCandidates returns saved questions worth answering in the
// background: active missing-information gaps, and optional questions seen in
// at least minOptionalSightings applications. Questions already checked
// against the current saved information are excluded, so an unchanged gap is
// never paid for twice. It also returns that information's revision.
func (s *Service) BackgroundCandidates(ctx context.Context, userID string, limit, minOptionalSightings int) ([]domain.BackgroundQuestion, string, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var revision string
	var out []domain.BackgroundQuestion
	err := s.transaction(ctx, userID, func(tx *sql.Tx) error {
		p, prefs, err := s.readFacts(ctx, tx, userID)
		if err != nil {
			return err
		}
		revision = backgroundRevision(&p, prefs)
		rows, err := tx.QueryContext(ctx, `SELECT r.id,r.lifecycle,e.question,e.field_signature,e.job_id,r.employer,r.platform,r.country,e.field_schema_json,
 (SELECT COUNT(*) FROM application_answer_encounters c WHERE c.user_id=r.user_id AND c.review_id=r.id)
 FROM application_answer_reviews r JOIN application_answer_encounters e ON e.id=(SELECT id FROM application_answer_encounters WHERE user_id=r.user_id AND review_id=r.id ORDER BY seq DESC LIMIT 1)
 WHERE r.user_id=? AND e.proposed_answer='' AND e.field_schema_json<>''
  AND ((r.lifecycle='active' AND r.status='required') OR r.lifecycle='optional')
  AND NOT EXISTS (SELECT 1 FROM background_answer_checks b WHERE b.user_id=r.user_id AND b.review_id=r.id AND b.profile_revision=?)
 ORDER BY r.lifecycle='optional', r.updated_at DESC LIMIT ?`, userID, revision, limit*3)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var q domain.BackgroundQuestion
			var lifecycle, schema string
			if err := rows.Scan(&q.ReviewID, &lifecycle, &q.Question, &q.FieldSignature, &q.JobID, &q.Employer, &q.Platform, &q.Country, &schema, &q.Sightings); err != nil {
				return err
			}
			q.Optional = lifecycle == "optional"
			if q.Optional && q.Sightings < minOptionalSightings {
				continue
			}
			if json.Unmarshal([]byte(schema), &q.Field) != nil || q.Field.Validate() != nil {
				continue
			}
			out = append(out, q)
			if len(out) == limit {
				break
			}
		}
		return rows.Err()
	})
	return out, revision, err
}

// ReleaseGap marks an active missing-information review outdated and releases
// its pre-submit deferral for ordinary re-evaluation. History, submitted
// answers and submission holds are untouched.
func (s *Service) ReleaseGap(ctx context.Context, userID, reviewID string) (bool, error) {
	released := false
	err := s.transaction(ctx, userID, func(tx *sql.Tx) error {
		ok, err := s.releaseGapTx(ctx, tx, userID, reviewID, -1)
		released = ok
		return err
	})
	return released, err
}

// releaseGapTx releases one active review. revision<0 skips the optimistic
// revision check.
func (s *Service) releaseGapTx(ctx context.Context, tx *sql.Tx, userID, reviewID string, revision int64) (bool, error) {
	query := `UPDATE application_answer_reviews SET lifecycle='outdated',revision=revision+1,updated_at=CURRENT_TIMESTAMP WHERE id=? AND user_id=? AND lifecycle='active'`
	args := []any{reviewID, userID}
	if revision >= 0 {
		query += ` AND revision=?`
		args = append(args, revision)
	}
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return false, nil
	}
	return true, s.releaseAnswerDeferralsTx(ctx, tx, userID, reviewID)
}

// RecordBackgroundCheck remembers that a saved question was checked against
// this revision of the saved information, with its outcome.
func (s *Service) RecordBackgroundCheck(ctx context.Context, userID, reviewID, revision, outcome string) error {
	return s.transaction(ctx, userID, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO background_answer_checks(user_id,review_id,profile_revision,outcome) VALUES(?,?,?,?)
 ON CONFLICT(user_id,review_id) DO UPDATE SET profile_revision=excluded.profile_revision,outcome=excluded.outcome,checked_at=CURRENT_TIMESTAMP`, userID, reviewID, revision, outcome)
		return err
	})
}

// BackgroundUsers lists users with saved questions that background answering
// could look at, for the nightly run.
func (s *Service) BackgroundUsers(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT user_id FROM application_answer_reviews WHERE (lifecycle='active' AND status='required') OR lifecycle='optional' ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var users []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}
