package bot

import (
	"errors"
	"fmt"
)

// errAnswerFormatHold defers an application whose current controls could not
// accept a supported answer after bounded correction. The candidate is not
// asked for anything; the hold is reported in job and attempt status only.
var errAnswerFormatHold = errors.New("application held: a saved answer did not fit this employer's form; no new information is needed")

var errAnswerLimit = errors.New("application held: form capture or answer processing hit a safety limit. No answer confirmation is needed")

// candidatePending reports results that only the candidate can resolve:
// missing information, a needed permission or clarification, or a proposal
// that could not be verified against current evidence.
func candidatePending(r FieldResolution) bool {
	if !r.Pending {
		return false
	}
	switch r.Reason {
	case PendingMissingProfile, PendingAmbiguous, PendingNeedsPermission, PendingUnverified, PendingComposition, PendingIncompleteDate:
		return true
	}
	return false
}

// technicalHoldPending reports results caused by the form representation or
// page capture. Known facts stay as they are; the application is held.
func technicalHoldPending(r FieldResolution) bool {
	return r.Pending && (r.Reason == PendingInvalidOption || r.Reason == PendingDuplicateControl)
}

// optionalOmissionReason lists results an optional field may be left blank
// for. Declarations keep their permission request: an unmarked consent may
// still be required, and leaving it blank cannot be repaired by a retry.
// Duplicate controls, provider, output and limit failures are excluded.
func optionalOmissionReason(reason PendingReason) bool {
	switch reason {
	case PendingMissingProfile, PendingAmbiguous, PendingUnverified, PendingComposition, PendingInvalidOption, PendingIncompleteDate:
		return true
	}
	return false
}

// anyRequiresAnswer reports whether a model request is justified by at least
// one required field or one field the employer has visibly rejected.
func anyRequiresAnswer(snap StepSnapshot, refs []string) bool {
	for _, ref := range refs {
		if f, ok := snap.FieldByRef(ref); ok && (f.Required || f.ValidationErr != "") {
			return true
		}
	}
	return false
}

// writtenResponseField identifies free-text answers composed for this job
// rather than single profile facts.
func writtenResponseField(f SnapField) bool {
	return f.Type == SnapTypeTextarea || (f.Type == SnapTypeText && f.InputType == "textarea")
}

// pausedStepError reports a paused interpretation. Candidate requests take
// precedence because they are actionable; a hold alone is technical.
func pausedStepError(prefix string, stepIdx int, interp StepInterpretation) error {
	hold := false
	limited := interp.PauseReason == PendingLimitExceeded
	for _, r := range interp.Fields {
		if candidatePending(r) {
			return &candidatePauseError{err: fmt.Errorf("%w: %sstep %d (%s)", errAdaptiveQuestionReview, prefix, stepIdx, r.Reason)}
		}
		limited = limited || (r.Pending && r.Reason == PendingLimitExceeded)
		hold = hold || technicalHoldPending(r)
	}
	if limited {
		return fmt.Errorf("%w: %sstep %d (%s)", errAnswerLimit, prefix, stepIdx, PendingLimitExceeded)
	}
	if hold {
		return fmt.Errorf("%w: %sstep %d (%s)", errAnswerFormatHold, prefix, stepIdx, interp.PauseReason)
	}
	return fmt.Errorf("%w: %sstep %d (%s)", errAdaptiveQuestionReview, prefix, stepIdx, interp.PauseReason)
}

// candidatePauseError marks a step paused because a required question only
// the candidate can answer. It reads exactly like the wrapped deferral.
type candidatePauseError struct{ err error }

func (e *candidatePauseError) Error() string { return e.err.Error() }
func (e *candidatePauseError) Unwrap() error { return e.err }

func isCandidatePause(err error) bool {
	var pause *candidatePauseError
	return errors.As(err, &pause)
}

// Operational causes take precedence if joined with a technical hold.
func isAnswerFormatHold(err error) bool {
	return errors.Is(err, errAnswerFormatHold) && onlyCause(err, errAnswerFormatHold)
}

// retryWithOptionalAnswers reports whether a step that did not advance left
// optional fields blank without a model request. One retry may include them.
func retryWithOptionalAnswers(err error, interp StepInterpretation, alreadyRetried bool) bool {
	if alreadyRetried || !errors.Is(err, errAdaptiveStepUnchanged) {
		return false
	}
	for _, r := range interp.Fields {
		if r.optionalGap && r.Reason == PendingOptional {
			return true
		}
	}
	return false
}
