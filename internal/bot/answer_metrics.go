package bot

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/user/jobifai/internal/questions"
)

// Answer outcomes measure how application questions were answered. Free
// outcomes need no model call for that field.
const (
	AnswerOutcomeProfile  = "profile"  // deterministic profile or preference binding
	AnswerOutcomeFact     = "fact"     // owned facts and a shared question meaning
	AnswerOutcomeMapping  = "mapping"  // verified reusable mapping
	AnswerOutcomeDocument = "document" // policy-selected document or upload
	AnswerOutcomeModel    = "model"    // checked model path
	AnswerOutcomeBlank    = "blank"    // left blank (optional or unsupported optional)
	AnswerOutcomeAsked    = "asked"    // candidate request in Needs confirmation
	AnswerOutcomeHeld     = "held"     // technical hold, no candidate request
	AnswerOutcomeFailed   = "failed"   // provider, output or limit failure
)

// answerOutcome classifies one field's final resolution.
func answerOutcome(r FieldResolution) (outcome, reason string) {
	switch {
	case r.Pending && candidatePending(r):
		return AnswerOutcomeAsked, string(r.Reason)
	case r.Pending && technicalHoldPending(r):
		return AnswerOutcomeHeld, string(r.Reason)
	case r.Pending:
		return AnswerOutcomeFailed, string(r.Reason)
	case r.Action == ActionSkip:
		return AnswerOutcomeBlank, string(r.Reason)
	case r.Action == ActionUpload || r.Source == SourceDocument:
		return AnswerOutcomeDocument, ""
	}
	switch r.Source {
	case SourceFact:
		return AnswerOutcomeFact, ""
	case SourceMapping:
		return AnswerOutcomeMapping, ""
	case SourceLLM:
		return AnswerOutcomeModel, ""
	default:
		return AnswerOutcomeProfile, ""
	}
}

// recordAnswerOutcomes stores the latest outcome per field for this attempt.
// Rescans of a step overwrite earlier outcomes, so each field counts once.
// No question text or answer is stored. Failures never affect the attempt.
func (b *Bot) recordAnswerOutcomes(ctx context.Context, lazy *lazyDocGen, snap StepSnapshot, interp StepInterpretation) {
	if b.cfg.DB == nil || lazy == nil || lazy.attemptID == "" || b.cfg.UserID == "" {
		return
	}
	collection, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	platform := snap.Platform
	if platform != "linkedin" && platform != "seek" {
		platform = "unknown"
	}
	for _, r := range interp.Fields {
		f, ok := snap.FieldByRef(r.Ref)
		if !ok {
			continue
		}
		outcome, reason := answerOutcome(r)
		switch PendingReason(reason) {
		case PendingMissingProfile, PendingLLMUnavailable, PendingMalformedOutput, PendingLimitExceeded, PendingAmbiguous, PendingInvalidOption, PendingUnsupported, PendingDuplicateControl, PendingNeedsPermission, PendingUnverified, PendingComposition, PendingIncompleteDate, PendingOptional:
		default:
			reason = ""
		}
		key := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s", snap.StepIndex, f.FieldSignature(snap.Platform))))
		required := 0
		if f.Required {
			required = 1
		}
		if _, err := b.cfg.DB.ExecContext(ctx, `INSERT INTO answer_outcomes(user_id,attempt_id,field_key,platform,outcome,reason,required) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(attempt_id,field_key) DO UPDATE SET outcome=excluded.outcome,reason=excluded.reason,required=excluded.required,updated_at=CURRENT_TIMESTAMP WHERE answer_outcomes.user_id=excluded.user_id`,
			b.cfg.UserID, lazy.attemptID, hex.EncodeToString(key[:16]), platform, outcome, reason, required); err != nil {
			b.log.Debug().Msg("answer metrics: outcome not recorded")
			return
		}
		b.observeResolution(collection, lazy, snap, f, r, reason, "")
	}
}

// Only the executor knows whether the rejected control was actually filled.
// An empty field after a failed fill is a technical failure, not negative
// evidence about the answer. Neither case can correct a candidate's label.
func (b *Bot) reportValidation(ctx context.Context, lazy *lazyDocGen, snap StepSnapshot, interp StepInterpretation, rejected, filled []string) {
	b.reportFactValidationRejections(ctx, interp, rejected, filled)
	if len(rejected) == 0 || lazy == nil || lazy.attemptID == "" || b.cfg.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	for _, r := range interp.Fields {
		if !slices.Contains(rejected, r.Ref) {
			continue
		}
		f, ok := snap.FieldByRef(r.Ref)
		if !ok {
			continue
		}
		if slices.Contains(filled, r.Ref) {
			b.observeResolution(ctx, lazy, snap, f, r, "validation", "validation_rejected")
		} else {
			b.observeResolution(ctx, lazy, snap, f, r, "technical", "unanswered")
		}
	}
}

func (b *Bot) observeResolution(ctx context.Context, lazy *lazyDocGen, snap StepSnapshot, f SnapField, r FieldResolution, reason, outcome string) {
	shape, ok := questionShape(f)
	if !ok || ctx.Err() != nil {
		return
	}
	event := questions.Observation(shape, r.Source == SourceLLM || r.Provenance == ProvenanceVerifiedByModel)
	event.Reason = reason
	if r.Pending || r.Action == ActionSkip {
		event.Prediction = "abstained"
		event.Outcome = "unanswered"
	} else if r.Provenance == ProvenanceConfirmedByReviewer {
		event.Prediction = "candidate"
	}
	if outcome != "" {
		event.Outcome = outcome
	}
	if event.Prediction == "model" {
		event.PromptVersion = groundedAnswerVersion
		if model, ok := b.cfg.AdaptiveLLM.(*LLMFormInterpreter); ok && model != nil && r.Source == SourceLLM {
			if client, ok := model.client.(interface {
				ProviderName() string
				ModelName() string
			}); ok {
				digest := sha256.Sum256([]byte(client.ProviderName() + "\x00" + client.ModelName()))
				event.ModelVersion = binary.BigEndian.Uint32(digest[:4]) | 2
			}
		}
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s", snap.StepIndex, f.FieldSignature(snap.Platform))))
	if err := (&questions.Store{DB: b.cfg.DB}).Observe(ctx, questions.TrainingSource{Owner: b.cfg.UserID}, lazy.attemptID+hex.EncodeToString(key[:]), event); err != nil {
		b.log.Debug().Err(err).Msg("answer training: observation not recorded")
	}
}
