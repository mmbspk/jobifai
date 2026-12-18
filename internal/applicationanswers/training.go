package applicationanswers

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

// Compare answers inside the owner boundary. Only the fact of correction
// leaves the review query. Run after commit so collection cannot roll it back.
func (s *Service) observeConfirmation(ctx context.Context, user, id string, revision int64) {
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	source := questions.TrainingSource{Owner: user, ReviewID: id, ReviewRevision: revision}
	var question, schema, origin string
	var proposed, changed, verifiedProposal bool
	err := s.DB.QueryRowContext(ctx, `SELECT a.id,a.revision,e.question,e.field_schema_json,e.source,
 e.proposed_answer<>'',e.proposed_answer<>r.confirmed_answer,e.source='profile_information' AND e.reason=?
 FROM application_answer_reviews r JOIN confirmed_application_answers a ON a.review_id=r.id AND a.user_id=r.user_id
 JOIN application_answer_encounters e ON e.review_id=r.id AND e.user_id=r.user_id
 WHERE r.user_id=? AND r.id=? AND r.revision=? AND a.status='active' ORDER BY e.seq DESC LIMIT 1`, domain.VerifiedProfileProposalReason, user, id, revision).Scan(&source.ConfirmationID, &source.ConfirmationRevision, &question, &schema, &origin, &proposed, &changed, &verifiedProposal)
	if err != nil {
		log.Debug().Err(err).Msg("application answers: training observation source unavailable")
		return
	}
	field, err := decodeReviewField(schema, "")
	if err != nil || field == nil {
		return
	}
	kind, ok := knowledge.KindFor(field.Type, field.InputType)
	if !ok {
		return
	}
	event := questions.Observation(questions.Shape{Text: question, Kind: kind}, proposed && (origin == "llm" || verifiedProposal))
	if !proposed || origin == "confirmed_information" {
		event.Prediction = "candidate"
	}
	if proposed && changed {
		event.Correction = "candidate"
		event.Reason = "correction"
	}
	if event.Concept != "unknown" && !field.Truncated {
		event.Eligibility = "quarantined"
	}
	if err := (&questions.Store{DB: s.DB}).Observe(ctx, source, id, event); err != nil {
		log.Debug().Err(err).Msg("application answers: training observation not recorded")
	}
}
