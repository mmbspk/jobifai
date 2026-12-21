package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/domain"
)

// InputCoordinator holds an application while the candidate answers a
// required question. The same coordinator serves AI Apply and the bot.
type InputCoordinator interface {
	Await(context.Context, applicationinput.WaitRequest) (applicationinput.WaitResult, error)
	Resumed(ctx context.Context, userID, jobID string, requestIDs []string) error
	AwaitIntake(ctx context.Context, userID string) error
	IntakePaused(userID string) bool
}

// SetApplicationInput wires the shared coordinator into every apply session.
func (m *Manager) SetApplicationInput(c InputCoordinator) {
	m.applicationInput = c
}

// BrowserWorkersPerUser is the number of independent browser workers a user
// can have: one Automation Bot run and one AI Apply. It bounds live waits.
const BrowserWorkersPerUser = 2

// maxInputWaitsPerAttempt bounds how often one application can be held.
const maxInputWaitsPerAttempt = 3

// errCandidateSkipped releases an application the candidate chose to skip.
var errCandidateSkipped = errors.New("application skipped: you chose to skip this application")

// inputCandidate is a required question saved for review that only the
// candidate can answer.
type inputCandidate struct {
	reviewID string
	field    SnapField
	reason   PendingReason
	item     applicationinput.Item
}

func inputKind(reason PendingReason) domain.ApplicationInputKind {
	switch reason {
	case PendingNeedsPermission:
		return domain.ApplicationInputPermission
	case PendingAmbiguous:
		return domain.ApplicationInputConflict
	}
	return domain.ApplicationInputMissingInformation
}

func inputReason(reason PendingReason) string {
	switch reason {
	case PendingNeedsPermission:
		return "This application asks for your explicit permission or declaration."
	case PendingAmbiguous:
		return "Your saved information allows more than one answer to this question."
	case PendingComposition:
		return "This written question needs an answer from you."
	case PendingUnverified:
		return "The answer could not be confirmed from your saved information."
	}
	return "This application needs information that is not in your profile yet."
}

func (l *lazyDocGen) noteInputCandidate(reviewID string, f SnapField, r FieldResolution, encounter domain.ApplicationAnswerEncounter, snap StepSnapshot) {
	if l == nil || reviewID == "" || r.optionalGap || !candidatePending(r) {
		return
	}
	for _, c := range l.inputCandidates {
		if c.reviewID == reviewID {
			return
		}
	}
	l.inputCandidates = append(l.inputCandidates, inputCandidate{reviewID: reviewID, field: f, reason: r.Reason, item: applicationinput.Item{
		ReviewID:        reviewID,
		Kind:            inputKind(r.Reason),
		Question:        f.Label,
		Reason:          inputReason(r.Reason),
		Field:           encounter.Field,
		Country:         encounter.Country,
		EmployerScope:   snap.EmployerKey,
		Platform:        snap.Platform,
		TopicID:         encounter.TopicID,
		ProfileRevision: encounter.ProfileRevision,
	}})
}

// heldFieldKey identifies a question's current control and choices.
func heldFieldKey(f SnapField) string {
	options := append([]string(nil), f.Options...)
	raw, _ := json.Marshal([]any{normalizeLabel(f.Label), strings.ToLower(strings.TrimSpace(f.Group)), string(f.Type), f.OptionSetHash, options, f.OptionValues, f.Required, f.MaxChars, f.InputType, f.HelpText, f.MinValue, f.MaxValue, f.StepValue, f.Pattern, f.Locale, f.DateFormat})
	return string(raw)
}

// heldQuestionsUnchanged reports whether every held question is still on the
// current form with the same control and choices.
func heldQuestionsUnchanged(held []inputCandidate, fresh StepSnapshot) bool {
	current := map[string]int{}
	for _, f := range fresh.Fields {
		current[heldFieldKey(f)]++
	}
	for _, c := range held {
		key := heldFieldKey(c.field)
		if current[key] == 0 {
			return false
		}
		current[key]--
	}
	return true
}

// answersOnlyChanged reports whether after differs from before only by added
// answers: saved custom answers, reviewed form answers and confirmed answers
// may be added (or the held questions' own answers updated); nothing already
// used for earlier steps may change.
func answersOnlyChanged(before, after *domain.ResumeProfile, questions map[string]bool) bool {
	if before == nil || after == nil {
		return before == after
	}
	strip := func(p *domain.ResumeProfile) string {
		c := *p
		c.ApplicationDefaults.CustomAnswers = nil
		c.ApplicationDefaults.FormAnswers = nil
		c.ConfirmedAnswers = nil
		raw, _ := json.Marshal(c)
		return string(raw)
	}
	if strip(before) != strip(after) {
		return false
	}
	for key, value := range before.ApplicationDefaults.FormAnswers {
		if after.ApplicationDefaults.FormAnswers[key] != value {
			return false
		}
	}
	type customKey struct{ Question, Country, Employer, JobID string }
	current := map[customKey]string{}
	for _, a := range after.ApplicationDefaults.CustomAnswers {
		current[customKey{a.Question, a.Country, a.Employer, a.JobID}] = a.Answer
	}
	for _, a := range before.ApplicationDefaults.CustomAnswers {
		value, ok := current[customKey{a.Question, a.Country, a.Employer, a.JobID}]
		if !ok || value != a.Answer && !questions[a.Question] {
			return false
		}
	}
	confirmed := map[string]int64{}
	for _, a := range after.ConfirmedAnswers {
		confirmed[a.ID] = a.Revision
	}
	for _, a := range before.ConfirmedAnswers {
		if revision, ok := confirmed[a.ID]; !ok || revision != a.Revision {
			return false
		}
	}
	return true
}

// recordDeferredInput saves deferred requests for a candidate deferral that
// was not held live (for example a repair path), so the job is listed with
// questions to answer rather than as a failure.
func (b *Bot) recordDeferredInput(ctx context.Context, lazy *lazyDocGen, err error) {
	if err == nil || b.cfg.InputCoordinator == nil || lazy == nil || lazy.inputRequestID != "" || lazy.inputTechnicalHold || len(lazy.inputCandidates) == 0 || lazy.job.ID == "" {
		return
	}
	if !isCandidatePause(err) || !isCandidateDeferral(err) {
		return
	}
	_, _ = b.awaitCandidateInputDeferred(ctx, lazy)
}

func (b *Bot) awaitCandidateInputDeferred(ctx context.Context, lazy *lazyDocGen) (applicationinput.WaitResult, error) {
	items := make([]applicationinput.Item, 0, len(lazy.inputCandidates))
	for _, c := range lazy.inputCandidates {
		items = append(items, c.item)
	}
	result, err := b.cfg.InputCoordinator.Await(context.WithoutCancel(ctx), applicationinput.WaitRequest{UserID: b.cfg.UserID, Job: b.inputJobRef(lazy), Items: items})
	if err != nil {
		b.log.Warn().Err(err).Str("job_id", lazy.job.ID).Msg("application input: deferred request not saved")
		return result, err
	}
	if len(result.RequestIDs) > 0 {
		lazy.inputRequestID = result.RequestIDs[0]
		lazy.inputDeferred = true
	}
	return result, nil
}

func (b *Bot) inputJobRef(lazy *lazyDocGen) applicationinput.JobRef {
	source := b.cfg.InputSource
	if source == "" {
		source = domain.ApplicationInputSourceBot
	}
	return applicationinput.JobRef{JobID: lazy.job.ID, AttemptID: lazy.attemptID, Title: lazy.job.Title, Employer: lazy.job.Company, Link: lazy.job.URL, Source: source, Platform: string(b.cfg.Platform)}
}

// heldIdentity checks the held page still shows the same application.
type heldIdentity func(context.Context) error

// awaitCandidateInput holds this application at its blocked step while the
// candidate answers. It returns resumed=true only after the answer is saved
// and the application passed fresh checks; the caller must then rescan and
// re-interpret the same step. Otherwise it returns the deferral to report.
// Nothing on the page is changed while waiting and no model is called.
func (b *Bot) awaitCandidateInput(ctx context.Context, page *rod.Page, lazy *lazyDocGen, paused error, identity heldIdentity) (bool, error) {
	coord := b.cfg.InputCoordinator
	if coord == nil || lazy == nil || lazy.job.ID == "" || len(lazy.inputCandidates) == 0 || !isCandidatePause(paused) || !isCandidateDeferral(paused) {
		return false, paused
	}
	if lazy.inputTechnicalHold {
		// A technical hold on the same step cannot be cleared by an answer.
		return false, paused
	}
	held := append([]inputCandidate(nil), lazy.inputCandidates...)
	items := make([]applicationinput.Item, 0, len(held))
	repeat := false
	for _, c := range held {
		items = append(items, c.item)
		repeat = repeat || lazy.inputAnswered[c.reviewID]
	}
	job := b.inputJobRef(lazy)
	// A question answered once in this attempt that blocks again is saved for
	// an explicit retry rather than asked again.
	live := !repeat && lazy.inputWaits < maxInputWaitsPerAttempt && page != nil && (!lazy.reviewPrepareOnly || b.cfg.DryRun && lazy.dryRunScan)
	before := b.currentProfile()
	if live && b.cfg.BrowserMeter != nil {
		b.cfg.BrowserMeter.Deactivate()
	}
	result, err := coord.Await(ctx, applicationinput.WaitRequest{UserID: b.cfg.UserID, Job: job, Items: items, Live: live})
	if len(result.RequestIDs) > 0 {
		lazy.inputRequestID = result.RequestIDs[0]
	}
	if live && b.cfg.BrowserMeter != nil {
		// Browser time is not billed while the candidate answers.
		if meterErr := b.cfg.BrowserMeter.Activate(ctx); meterErr != nil {
			if result.Outcome == applicationinput.Resume {
				return false, meterErr
			}
			b.log.Warn().Err(meterErr).Msg("application input: browser meter reactivation failed")
		}
	}
	if err != nil {
		b.log.Warn().Err(err).Str("job_id", lazy.job.ID).Msg("application input: request not saved; the application is deferred")
		return false, paused
	}
	switch result.Outcome {
	case applicationinput.Skipped:
		lazy.inputSkipped = true
		return false, errCandidateSkipped
	case applicationinput.Deferred:
		lazy.inputDeferred = true
		return false, paused
	}
	lazy.inputWaits++
	for _, c := range held {
		if lazy.inputAnswered == nil {
			lazy.inputAnswered = map[string]bool{}
		}
		lazy.inputAnswered[c.reviewID] = true
	}
	if staleErr := b.recheckHeldApplication(ctx, page, lazy, held, before, identity); staleErr != nil {
		lazy.inputDeferred = true
		b.log.Info().Str("job_id", lazy.job.ID).Str("stale", staleErr.Error()).Msg("application input: application changed while waiting; answer kept for a retry")
		return false, fmt.Errorf("%w: %v; your answer is saved for a retry", errAdaptiveQuestionReview, staleErr)
	}
	if err := coord.Resumed(context.WithoutCancel(ctx), b.cfg.UserID, lazy.job.ID, result.RequestIDs); err != nil {
		b.log.Warn().Err(err).Str("job_id", lazy.job.ID).Msg("application input: resume not recorded")
	}
	lazy.inputCandidates = nil
	b.log.Info().Str("job_id", lazy.job.ID).Msg("application input: answer received; re-checking the same step")
	return true, nil
}

// recheckHeldApplication re-evaluates the held application with current
// facts and form state before anything is done with the answer: the profile
// changed only by the answers, preferences and identity are unchanged, the
// tab is still open and the held questions still have the same choices.
func (b *Bot) recheckHeldApplication(ctx context.Context, page *rod.Page, lazy *lazyDocGen, held []inputCandidate, before *domain.ResumeProfile, identity heldIdentity) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	after := b.currentProfile()
	questions := map[string]bool{}
	for _, c := range held {
		questions[c.field.Label] = true
	}
	if !answersOnlyChanged(before, after, questions) {
		return errors.New("profile information changed while waiting")
	}
	if lazy.answerProfileDigest != "" {
		lazy.answerProfileDigest = answerEvidenceDigest(after)
	}
	if err := b.ensureAnswerFactsCurrent(lazy); err != nil {
		return err
	}
	if identity != nil {
		if err := identity(ctx); err != nil {
			return fmt.Errorf("the application could not be verified after waiting: %w", err)
		}
	}
	if page == nil {
		return errors.New("the application tab is no longer available")
	}
	var fields []formField
	var err error
	if lazy.inputRescan != nil {
		fields, err = lazy.inputRescan(ctx)
	} else {
		fields, _, err = b.scanAdaptiveStep(ctx, page)
	}
	if err != nil {
		return fmt.Errorf("the application form could not be read after waiting: %w", err)
	}
	fresh := captureStepSnapshot(fields, nil, string(b.cfg.Platform), 0, "")
	if !heldQuestionsUnchanged(held, fresh) {
		return errors.New("the question or its choices changed while waiting")
	}
	return nil
}

// heldPageIdentity checks native identity for the platform's held page.
func (b *Bot) heldPageIdentity(page *rod.Page, lazy *lazyDocGen) heldIdentity {
	return func(ctx context.Context) error {
		switch b.cfg.Platform {
		case domain.PlatformLinkedIn:
			r, err := resolveLinkedInJob(page.Context(ctx), linkedInExpectedID(lazy.job.URL), false, lazy.job)
			if err != nil {
				return err
			}
			if !r.IdentityVerified {
				return r.resolutionError()
			}
			return nil
		case domain.PlatformSeek:
			return verifyAdaptiveSeekIdentity(ctx, page, lazy, false)
		}
		return nil
	}
}

// waitForInputIntake pauses intake of new applications while the user's live
// waits are at the ceiling. The run is not stopped; it continues as soon as
// an answer, timeout or release frees a slot. Browser time is not billed.
func (b *Bot) waitForInputIntake(ctx context.Context) {
	coord := b.cfg.InputCoordinator
	if coord == nil || !coord.IntakePaused(b.cfg.UserID) {
		return
	}
	if b.cfg.BrowserMeter != nil {
		b.cfg.BrowserMeter.Deactivate()
	}
	b.log.Info().Msg("bot: new applications paused while applications wait for your answers")
	err := coord.AwaitIntake(ctx, b.cfg.UserID)
	if err == nil {
		b.log.Info().Msg("bot: a waiting slot is free; continuing with new applications")
	}
	if err == nil && b.cfg.BrowserMeter != nil {
		if meterErr := b.cfg.BrowserMeter.Activate(ctx); meterErr != nil {
			b.log.Warn().Err(meterErr).Msg("bot: browser meter reactivation after intake pause failed")
		}
	}
}
