package applicationanswers

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

type gapCandidate struct {
	reviewID  string
	revision  int64
	question  string
	signature string
	jobID     string
	employer  string
	platform  string
	country   string
	field     domain.ApplicationAnswerField
}

// scheduleRecheck runs the free gap recheck after a save has committed, off the
// request path. Saves during a running recheck coalesce into one more run so
// the latest facts are always considered. Background work stops when the
// server's shutdown context is cancelled.
func (s *Service) scheduleRecheck(userID string) {
	if s.Knowledge == nil || userID == "" {
		return
	}
	base := s.BackgroundContext
	if base == nil {
		base = context.Background()
	}
	if !s.RecheckInBackground {
		s.RecheckGaps(base, userID)
		return
	}
	s.recheckMu.Lock()
	if s.rerunRequested == nil {
		s.rerunRequested = map[string]bool{}
	}
	// An entry means a recheck is running for this user; its value says
	// whether a later save asked for one more pass.
	if _, running := s.rerunRequested[userID]; running {
		s.rerunRequested[userID] = true
		s.recheckMu.Unlock()
		return
	}
	s.rerunRequested[userID] = false
	s.recheckMu.Unlock()
	s.recheckWG.Add(1)
	go func() {
		defer s.recheckWG.Done()
		for {
			ctx, cancel := context.WithTimeout(base, 30*time.Second)
			s.RecheckGaps(ctx, userID)
			cancel()
			s.recheckMu.Lock()
			if !s.rerunRequested[userID] || base.Err() != nil {
				delete(s.rerunRequested, userID)
				s.recheckMu.Unlock()
				return
			}
			s.rerunRequested[userID] = false
			s.recheckMu.Unlock()
		}
	}()
}

// WaitForRechecks blocks until background rechecks finish or ctx ends, for
// shutdown and tests. It reports whether all rechecks finished.
func (s *Service) WaitForRechecks(ctx context.Context) bool {
	done := make(chan struct{})
	go func() {
		s.recheckWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// RecheckGaps releases active missing-information reviews whose question
// meaning is catalogued and is now answered from the owner's current facts.
// It makes no model call and charges nothing. The review becomes outdated and
// its pre-submit deferral is released for ordinary re-evaluation; history,
// submitted answers and submission holds are untouched. Failures are logged,
// never returned, so a successful save is never reported as failed.
func (s *Service) RecheckGaps(ctx context.Context, userID string) int {
	if s.Knowledge == nil || userID == "" {
		return 0
	}
	candidates, err := s.gapCandidates(ctx, userID)
	if err != nil {
		log.Warn().Err(err).Msg("application answers: gap recheck skipped")
		return 0
	}
	released := 0
	for _, c := range candidates {
		kind, ok := knowledge.KindFor(c.field.Type, c.field.InputType)
		if !ok || c.field.Truncated {
			continue
		}
		spec := answerkit.ControlSpec{Kind: kind, Required: c.field.Required, MaxChars: c.field.MaxChars, Pattern: c.field.Pattern}
		for i, label := range c.field.Options {
			spec.Options = append(spec.Options, answerkit.Option{ID: strconv.Itoa(i), Label: label})
		}
		q := knowledge.Question{
			Shape:   questions.Shape{Text: c.question, Help: c.field.HelpText, Kind: kind, Options: c.field.Options},
			Spec:    spec,
			Scope:   answerkit.Scope{Question: c.signature, Employer: c.employer, Job: c.jobID, Platform: c.platform},
			Context: map[string]string{"job.country": c.country},
		}
		if _, _, _, ok := s.Knowledge.Answer(ctx, userID, q); !ok {
			continue
		}
		if err := s.transaction(ctx, userID, func(tx *sql.Tx) error {
			result, err := tx.ExecContext(ctx, `UPDATE application_answer_reviews SET lifecycle='outdated',revision=revision+1,updated_at=CURRENT_TIMESTAMP WHERE id=? AND user_id=? AND lifecycle='active' AND revision=?`, c.reviewID, userID, c.revision)
			if err != nil {
				return err
			}
			if n, _ := result.RowsAffected(); n != 1 {
				return nil
			}
			released++
			return s.releaseAnswerDeferralsTx(ctx, tx, userID, c.reviewID)
		}); err != nil {
			log.Warn().Err(err).Msg("application answers: gap release failed")
		}
	}
	return released
}

func (s *Service) gapCandidates(ctx context.Context, userID string) ([]gapCandidate, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id,r.revision,e.question,e.field_signature,e.job_id,r.employer,r.platform,r.country,e.field_schema_json
 FROM application_answer_reviews r JOIN application_answer_encounters e ON e.id=(SELECT id FROM application_answer_encounters WHERE user_id=r.user_id AND review_id=r.id ORDER BY seq DESC LIMIT 1)
 WHERE r.user_id=? AND r.lifecycle='active' AND r.status='required' AND e.proposed_answer='' AND e.field_schema_json<>'' LIMIT 200`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []gapCandidate
	for rows.Next() {
		var c gapCandidate
		var schema string
		if err := rows.Scan(&c.reviewID, &c.revision, &c.question, &c.signature, &c.jobID, &c.employer, &c.platform, &c.country, &schema); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(schema), &c.field) != nil || c.field.Validate() != nil {
			continue
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
