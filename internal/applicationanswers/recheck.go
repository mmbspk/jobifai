package applicationanswers

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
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
			if s.AfterRecheck != nil && base.Err() == nil {
				s.AfterRecheck(userID)
			}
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
		shape, spec, box, ok := savedQuestion(c.question, c.field)
		if !ok {
			continue
		}
		q := knowledge.Question{
			Shape:   shape,
			Spec:    spec,
			Scope:   answerkit.Scope{Question: c.signature, Employer: c.employer, Job: c.jobID, Platform: c.platform},
			Context: map[string]string{"job.country": c.country},
		}
		_, used, _, ok := s.Knowledge.Answer(ctx, userID, q)
		if !ok || box != nil && !splitDatePartShows(*box, used) {
			continue
		}
		if err := s.transaction(ctx, userID, func(tx *sql.Tx) error {
			ok, err := s.releaseGapTx(ctx, tx, userID, c.reviewID, c.revision)
			if ok {
				released++
			}
			return err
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

// dateWords recognises a question that asks for a date. Live capture records a
// date control's format, so this only decides what a gap without one is.
var dateWords = regexp.MustCompile(`(?i)\bdates?\b|\b(?:dd|mm)\s*[/.\-]\s*(?:mm|dd)\b|\byyyy\b|\bwhen (?:can|could|would) you (?:start|begin|commence)\b|\bavailable from\b|\bexpir(?:e|es|y|ation)\b|\bbirthday\b|\bdob\b`)

func dateLike(question string, field domain.ApplicationAnswerField) bool {
	switch field.InputType {
	case "date", "month", "week", "datetime-local", "time":
		return true
	}
	return field.Type == "date" || dateWords.MatchString(question+" "+field.HelpText)
}

// savedQuestion rebuilds the question and control of a saved gap with the
// same date rules as live answering: a split day, month or year box asks the
// question of its caption and takes only its own part, a whole-date control
// takes its captured format, and an unknown format is never answered.
func savedQuestion(question string, field domain.ApplicationAnswerField) (questions.Shape, answerkit.ControlSpec, *answerkit.DatePartBox, bool) {
	kind, ok := knowledge.KindFor(field.Type, field.InputType)
	if !ok {
		return questions.Shape{}, answerkit.ControlSpec{}, nil, false
	}
	spec := answerkit.ControlSpec{Kind: kind, Required: field.Required, MaxChars: field.MaxChars, Pattern: field.Pattern, Minimum: bound(field.MinValue), Maximum: bound(field.MaxValue), Step: bound(field.StepValue)}
	if part := answerkit.DatePart(question); part != "" {
		group := strings.Join(strings.Fields(field.Group), " ")
		box := answerkit.DatePartBox{Part: part, ControlType: field.Type, Options: field.Options, Stated: field.DateFormat, MaxChars: field.MaxChars, Pattern: field.Pattern, Min: field.MinValue, Max: field.MaxValue, Step: field.StepValue}
		format, ok := box.Format()
		if group == "" || field.Truncated || !ok {
			return questions.Shape{}, answerkit.ControlSpec{}, nil, false
		}
		spec.Kind, spec.DateFormat, spec.Minimum, spec.Maximum = answerkit.DateControl, format, nil, nil
		return questions.Shape{Text: group, Help: field.HelpText, Kind: answerkit.DateControl}, spec, &box, true
	}
	if field.Truncated {
		return questions.Shape{}, answerkit.ControlSpec{}, nil, false
	}
	for i, label := range field.Options {
		spec.Options = append(spec.Options, answerkit.Option{ID: strconv.Itoa(i), Label: label})
	}
	// A date-like control without a recorded format was saved before formats
	// were recorded, or its format was never captured. Its representation is
	// unknown, so it stays until it is seen again with a format or answered.
	if field.DateFormat == "" && dateLike(question, field) {
		return questions.Shape{}, answerkit.ControlSpec{}, nil, false
	}
	spec, ok = answerkit.DateControlFor(spec, field.DateFormat, field.MinValue, field.MaxValue, field.StepValue)
	if !ok {
		return questions.Shape{}, answerkit.ControlSpec{}, nil, false
	}
	return questions.Shape{Text: question, Help: field.HelpText, Kind: kind, Options: field.Options}, spec, nil, true
}

// splitDatePartShows checks that one exact date answered the box and that the
// box can show its part, as live answering does for each box.
func splitDatePartShows(box answerkit.DatePartBox, used []answerkit.Fact) bool {
	if len(used) == 0 {
		return false
	}
	for _, fact := range used {
		if fact.Value.Kind != answerkit.Date || fact.Value.String != used[0].Value.String {
			return false
		}
	}
	_, ok := box.Shows(used[0].Value.String)
	return ok
}

func bound(raw string) *float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}
