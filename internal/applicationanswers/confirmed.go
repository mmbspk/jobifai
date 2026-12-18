package applicationanswers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/user/jobifai/internal/domain"
)

var verificationMethods = map[string]bool{"identity_document": true, "facial_biometrics": true, "background_check": true, "reference_check": true}

func validateMeaning(m domain.AnswerMeaning, level string, original domain.ConfirmedAnswerOriginal) error {
	if m.PolicyVersion != 0 {
		if !domain.ValidPermission(m, level, original) {
			return invalidInput("this decision does not match the original permission and scope")
		}
		return nil
	}
	if m.Worldwide {
		return invalidInput("worldwide reuse requires an explicit supported permission")
	}
	if strings.TrimSpace(m.Statement) == "" || len(m.Statement) > 2000 || len(m.Conditions) > 2000 {
		return invalidInput("provide confirmed meaning of 1–2000 characters")
	}
	if level != "question" && level != "employer" && level != "equivalent" {
		return invalidInput("choose a question, employer or equivalent-question reuse scope")
	}
	if level == "employer" && original.Employer == "" {
		return invalidInput("employer reuse requires an identified employer")
	}
	if m.Kind != "fact" && m.Kind != "verification_consent" {
		return invalidInput("unknown confirmed information kind")
	}
	if m.Kind == "fact" && (m.Decision != "" || len(m.Methods) > 0) {
		return invalidInput("verification methods require an explicit verification preference")
	}
	if m.Kind == "verification_consent" {
		if m.Decision != "allow" && m.Decision != "decline" {
			return invalidInput("confirm whether verification is allowed or declined")
		}
		if len(m.Methods) == 0 || len(m.Methods) > len(verificationMethods) {
			return invalidInput("choose the verification methods you mean")
		}
		seen := map[string]bool{}
		for _, method := range m.Methods {
			if !verificationMethods[method] || seen[method] {
				return invalidInput("invalid or duplicate verification method")
			}
			seen[method] = true
		}
	}
	if m.ValidUntil != "" {
		if _, err := time.Parse("2006-01-02", m.ValidUntil); err != nil {
			return invalidInput("use YYYY-MM-DD for the validity date")
		}
	}
	return nil
}

func scopeFor(level string, o domain.ConfirmedAnswerOriginal) domain.AnswerReuseScope {
	scope := domain.AnswerReuseScope{Level: level, Country: o.Country}
	if level == "employer" || level == "question" {
		scope.Employer = o.Employer
	}
	if level == "question" {
		scope.JobID = o.JobID
		scope.Platform = o.Platform
	}
	return scope
}

func (s *Service) confirmMeaningTx(ctx context.Context, tx *sql.Tx, userID, reviewID, answer string, field *domain.ApplicationAnswerField, reuse *domain.AnswerMeaningConfirmation, exactJobs []string) error {
	var o domain.ConfirmedAnswerOriginal
	o.Answer, o.Field = answer, field
	err := tx.QueryRowContext(ctx, `SELECT r.question,r.country,r.employer,r.platform,r.context_key,e.job_id,e.field_signature,r.revision,e.job_title FROM application_answer_reviews r JOIN application_answer_encounters e ON e.seq=(SELECT MAX(seq) FROM application_answer_encounters WHERE review_id=r.id AND user_id=r.user_id) WHERE r.id=? AND r.user_id=?`, reviewID, userID).Scan(&o.Question, &o.Country, &o.Employer, &o.Platform, &o.ContextKey, &o.JobID, &o.FieldSignature, &o.ReviewRevision, &o.JobTitle)
	if err != nil {
		return err
	}
	// Legacy one-click confirmation remains exact and narrow. No language model
	// or imported profile can create a broader declaration through this fallback.
	m := domain.AnswerMeaning{Kind: "fact", Statement: answer}
	level := "question"
	if reuse == nil {
		previous, err := confirmationTx(ctx, tx, userID, reviewID)
		if err != nil {
			return err
		}
		if previous != nil && previous.Status == "active" && previous.Scope.Level != "question" && (previous.Meaning.Kind == "verification_consent" || previous.Meaning.Kind == "privacy_consent") {
			return invalidInput("revoke the existing standing permission before replacing it with a one-time answer")
		}
	}
	if reuse != nil {
		m = reuse.Meaning
		m.Statement = strings.TrimSpace(m.Statement)
		level = reuse.Scope
	}
	if err := validateMeaning(m, level, o); err != nil {
		return err
	}
	binding := scopeFor(level, o)
	if m.Worldwide {
		binding.Country = ""
	}
	if len(exactJobs) > 0 {
		if reuse != nil {
			return invalidInput("an application-only answer cannot also be reusable")
		}
		// No semantic statement. Only the exact original control can consume it.
		m = domain.AnswerMeaning{Kind: "answer_only"}
		binding.JobID = exactJobs[0]
		binding.ExactJobs = exactJobs
	}
	original, err := json.Marshal(o)
	if err != nil {
		return err
	}
	meaning, err := json.Marshal(m)
	if err != nil {
		return err
	}
	scope, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO confirmed_application_answers(id,user_id,review_id,original_json,meaning_json,scope_json) VALUES(?,?,?,?,?,?) ON CONFLICT(user_id,review_id) DO UPDATE SET revision=confirmed_application_answers.revision+1,status='active',original_json=excluded.original_json,meaning_json=excluded.meaning_json,scope_json=excluded.scope_json,updated_at=CURRENT_TIMESTAMP`, uuid.NewString(), userID, reviewID, string(original), string(meaning), string(scope))
	if err != nil {
		return err
	}
	return snapshotConfirmationTx(ctx, tx, userID, reviewID)
}

func snapshotConfirmationTx(ctx context.Context, tx *sql.Tx, userID, reviewID string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO confirmed_application_answer_history(answer_id,revision,status,original_json,meaning_json,scope_json) SELECT id,revision,status,original_json,meaning_json,scope_json FROM confirmed_application_answers WHERE user_id=? AND review_id=?`, userID, reviewID)
	return err
}

const confirmedSelect = `SELECT id,review_id,revision,status,original_json,meaning_json,scope_json,updated_at FROM confirmed_application_answers`

func scanConfirmation(row scanner) (domain.ConfirmedApplicationAnswer, error) {
	var a domain.ConfirmedApplicationAnswer
	var original, meaning, scope string
	err := row.Scan(&a.ID, &a.ReviewID, &a.Revision, &a.Status, &original, &meaning, &scope, &a.UpdatedAt)
	if err != nil {
		return a, err
	}
	if err = json.Unmarshal([]byte(original), &a.Original); err != nil {
		return a, err
	}
	if err = json.Unmarshal([]byte(meaning), &a.Meaning); err != nil {
		return a, err
	}
	err = json.Unmarshal([]byte(scope), &a.Scope)
	return a, err
}

func confirmationTx(ctx context.Context, tx *sql.Tx, userID, reviewID string) (*domain.ConfirmedApplicationAnswer, error) {
	a, err := scanConfirmation(tx.QueryRowContext(ctx, confirmedSelect+" WHERE user_id=? AND review_id=?", userID, reviewID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &a, err
}

// LoadConfirmedAnswers is the only runtime authority source. These rows never
// come from the CV, profile JSON, model response or client provenance flags.
func (s *Service) LoadConfirmedAnswers(ctx context.Context, userID string) ([]domain.ConfirmedApplicationAnswer, error) {
	rows, err := s.DB.QueryContext(ctx, confirmedSelect+" WHERE user_id=? AND status='active' ORDER BY id", userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	answers := []domain.ConfirmedApplicationAnswer{}
	for rows.Next() {
		a, err := scanConfirmation(rows)
		if err != nil {
			return nil, err
		}
		answers = append(answers, a)
	}
	return answers, rows.Err()
}

// AdoptLegacyMeaning requires a new explicit confirmation. Reading or migrating
// an older mapping-only review never expands its authority.
func (s *Service) AdoptLegacyMeaning(ctx context.Context, userID, reviewID string, revision int64, reuse domain.AnswerMeaningConfirmation) (domain.ConfirmedApplicationAnswer, error) {
	var out domain.ConfirmedApplicationAnswer
	if revision < 1 {
		return out, invalidInput("provide a current review revision")
	}
	err := s.transaction(ctx, userID, func(tx *sql.Tx) error {
		var current int64
		var answer, lifecycle string
		err := tx.QueryRowContext(ctx, `SELECT revision,confirmed_answer,lifecycle FROM application_answer_reviews WHERE id=? AND user_id=?`, reviewID, userID).Scan(&current, &answer, &lifecycle)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != revision || lifecycle != "resolved" || answer == "" {
			return ErrConflict
		}
		existing, err := confirmationTx(ctx, tx, userID, reviewID)
		if err != nil {
			return err
		}
		if existing != nil {
			return ErrConflict
		}
		field, err := s.reviewFieldTx(ctx, tx, userID, reviewID)
		if err != nil {
			return err
		}
		answer, err = field.Canonicalize(answer)
		if err != nil {
			return err
		}
		if err := s.confirmMeaningTx(ctx, tx, userID, reviewID, answer, field, &reuse, nil); err != nil {
			return err
		}
		p, _, err := s.readFacts(ctx, tx, userID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE application_answer_reviews SET revision=revision+1,profile_revision=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND user_id=?`, ProfileRevision(&p), reviewID, userID); err != nil {
			return err
		}
		out, err = scanConfirmation(tx.QueryRowContext(ctx, confirmedSelect+" WHERE user_id=? AND review_id=?", userID, reviewID))
		return err
	})
	return out, err
}

// Editing a meaning/scope never rewrites the original answer or encounter.
// Invalidation, removal of literal aliases and the versioned attestation commit
// together; old derived proofs also fail their current-evidence digest checks.
func (s *Service) UpdateConfirmedAnswer(ctx context.Context, userID, id string, request domain.ConfirmedAnswerUpdate) (domain.ConfirmedApplicationAnswer, error) {
	var out domain.ConfirmedApplicationAnswer
	if request.Revision < 1 || request.Revoke && (request.Meaning != nil || request.Scope != "") {
		return out, invalidInput("provide a current revision and either corrected meaning or revocation")
	}
	err := s.transaction(ctx, userID, func(tx *sql.Tx) error {
		a, err := scanConfirmation(tx.QueryRowContext(ctx, confirmedSelect+" WHERE user_id=? AND id=?", userID, id))
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return err
		}
		if a.Revision != request.Revision || a.Status != "active" {
			return ErrConflict
		}
		if request.Revoke {
			a.Status = "revoked"
		} else {
			if len(a.Scope.ExactJobs) > 0 {
				return invalidInput("an application-only answer cannot be widened")
			}
			if request.Meaning == nil {
				return invalidInput("provide corrected meaning")
			}
			if a.Meaning.PolicyVersion != 0 || request.Meaning.PolicyVersion != 0 {
				rank := map[string]int{"question": 1, "employer": 2, "equivalent": 3}
				if request.Meaning.Worldwide && !a.Meaning.Worldwide || a.Meaning.PolicyVersion != request.Meaning.PolicyVersion || rank[request.Scope] > rank[a.Scope.Level] || a.Meaning.ValidUntil != "" && (request.Meaning.ValidUntil == "" || request.Meaning.ValidUntil > a.Meaning.ValidUntil) {
					return invalidInput("a saved instruction can only be narrowed or revoked")
				}
			}
			a.Meaning = *request.Meaning
			if err := validateMeaning(a.Meaning, request.Scope, a.Original); err != nil {
				return err
			}
			a.Scope = scopeFor(request.Scope, a.Original)
			if a.Meaning.Worldwide {
				a.Scope.Country = ""
			}
		}
		p, _, err := s.readFacts(ctx, tx, userID)
		if err != nil {
			return err
		}
		// Literal answers never created profile aliases or learned mappings.
		// Revoking one must not delete independently saved answers.
		if len(a.Scope.ExactJobs) == 0 {
			if err := s.invalidateAnswerMappingsTx(ctx, tx, userID, a, &p); err != nil {
				return err
			}
		}
		meaning, _ := json.Marshal(a.Meaning)
		scope, _ := json.Marshal(a.Scope)
		if _, err := tx.ExecContext(ctx, `UPDATE confirmed_application_answers SET revision=revision+1,status=?,meaning_json=?,scope_json=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND user_id=? AND revision=?`, a.Status, string(meaning), string(scope), id, userID, request.Revision); err != nil {
			return err
		}
		if err := snapshotConfirmationTx(ctx, tx, userID, a.ReviewID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE application_answer_reviews SET lifecycle='outdated',revision=revision+1,profile_revision=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND user_id=?`, ProfileRevision(&p), a.ReviewID, userID); err != nil {
			return err
		}
		if err := s.releaseAnswerDeferralsTx(ctx, tx, userID, a.ReviewID); err != nil {
			return err
		}
		out, err = scanConfirmation(tx.QueryRowContext(ctx, confirmedSelect+" WHERE user_id=? AND id=?", userID, id))
		return err
	})
	return out, err
}

// Resolve the scope in the same transaction that closes the review. A
// historical Settings review may have an encounter but no live input request.
func answerJobsTx(ctx context.Context, tx *sql.Tx, userID, reviewID string, fromSettings bool) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT j.job_id FROM application_input_requests r
 JOIN application_input_jobs j ON j.request_id=r.id AND j.user_id=r.user_id
 WHERE r.user_id=? AND r.review_id=? AND r.closed_at IS NULL
 AND r.state IN ('waiting','deferred') AND j.state IN ('waiting','deferred') ORDER BY j.job_id`, userID, reviewID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []string
	for rows.Next() {
		var job string
		if err := rows.Scan(&job); err != nil {
			return nil, err
		}
		if job == "" {
			return nil, ErrConflict
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(jobs) == 0 && fromSettings {
		var job string
		if err := tx.QueryRowContext(ctx, "SELECT job_id FROM application_answer_encounters WHERE user_id=? AND review_id=? ORDER BY seq DESC LIMIT 1", userID, reviewID).Scan(&job); err != nil {
			return nil, err
		}
		if job != "" {
			jobs = append(jobs, job)
		}
	}
	if len(jobs) == 0 {
		return nil, ErrConflict
	}
	return jobs, nil
}

func (s *Service) invalidateAnswerMappingsTx(ctx context.Context, tx *sql.Tx, userID string, a domain.ConfirmedApplicationAnswer, p *domain.ResumeProfile) error {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT mapping_id FROM application_answer_encounters WHERE user_id=? AND review_id=? AND mapping_id<>''`, userID, a.ReviewID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var mappingID string
		if err := rows.Scan(&mappingID); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, mappingID)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	for _, mappingID := range ids {
		delete(p.ApplicationDefaults.FormAnswers, "mapping_"+mappingID)
		if _, err := tx.ExecContext(ctx, `UPDATE form_field_mappings SET provenance='invalidated',resolved_value='',updated_at=CURRENT_TIMESTAMP WHERE user_id=? AND id=?`, userID, mappingID); err != nil {
			return err
		}
	}
	// Conservative owner-scoped invalidation: no stale derived answer survives.
	if _, err := tx.ExecContext(ctx, `UPDATE form_field_mappings SET provenance='invalidated',resolved_value='',updated_at=CURRENT_TIMESTAMP WHERE user_id=? AND provenance='verified_by_model'`, userID); err != nil {
		return err
	}
	filtered := p.ApplicationDefaults.CustomAnswers[:0]
	for _, old := range p.ApplicationDefaults.CustomAnswers {
		if old.Question == a.Original.Question && old.Answer == a.Original.Answer && old.Country == a.Original.Country && old.Employer == a.Original.Employer && (old.JobID == "" || old.JobID == a.Original.JobID) {
			continue
		}
		filtered = append(filtered, old)
	}
	p.ApplicationDefaults.CustomAnswers = filtered
	if err := s.Config.SetTx(ctx, tx, userID, "resume_profile", p); err != nil {
		return err
	}
	// Missing-fact reviews remain visible. Previous proposals need fresh
	// interpretation after a confirmation changes; their encounter history
	// retains the original evidence and exact filled values.
	if _, err := tx.ExecContext(ctx, `UPDATE application_answer_reviews SET profile_revision=?,lifecycle=CASE WHEN COALESCE((SELECT proposed_answer FROM application_answer_encounters WHERE user_id=? AND review_id=application_answer_reviews.id ORDER BY seq DESC LIMIT 1),'')<>'' THEN 'outdated' ELSE lifecycle END,revision=revision+1,updated_at=CURRENT_TIMESTAMP WHERE user_id=? AND lifecycle='active' AND id<>?`, ProfileRevision(p), userID, userID, a.ReviewID); err != nil {
		return err
	}
	return nil
}
