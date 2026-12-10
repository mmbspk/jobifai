package bot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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
	for _, r := range interp.Fields {
		f, ok := snap.FieldByRef(r.Ref)
		if !ok {
			continue
		}
		outcome, reason := answerOutcome(r)
		key := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s", snap.StepIndex, f.FieldSignature(snap.Platform))))
		required := 0
		if f.Required {
			required = 1
		}
		if _, err := b.cfg.DB.ExecContext(ctx, `INSERT INTO answer_outcomes(user_id,attempt_id,field_key,platform,outcome,reason,required) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(attempt_id,field_key) DO UPDATE SET outcome=excluded.outcome,reason=excluded.reason,required=excluded.required,updated_at=CURRENT_TIMESTAMP`,
			b.cfg.UserID, lazy.attemptID, hex.EncodeToString(key[:16]), snap.Platform, outcome, reason, required); err != nil {
			b.log.Debug().Err(err).Msg("answer metrics: outcome not recorded")
			return
		}
	}
}
