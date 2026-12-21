package bot

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

// ApplicationAnswerRecorder stores candidate decisions independently of mapping
// trust. A review record has no authority to execute a browser action.
type ApplicationAnswerRecorder interface {
	RecordEncounter(context.Context, string, domain.ApplicationAnswerEncounter) (string, error)
	MarkFilled(context.Context, string, string, string) error
}

func (m *Manager) SetApplicationAnswers(recorder ApplicationAnswerRecorder) {
	m.applicationAnswers = recorder
}

// Profile-backed phrasing is independently verified, descriptive composition only.
// Declarations, dates, pay, eligibility and licences require supplied facts and
// retain the existing strict resolution guards, rather than provisional use.
func eligibleAnswerReview(snap StepSnapshot, f SnapField, r FieldResolution, profile *domain.ResumeProfile) bool {
	if (r.Source != SourceLLM && r.Source != SourceMapping) || r.IntentType != FieldIntentLLM || r.Pending || r.Action != ActionFill || r.Provenance != ProvenanceVerifiedByModel {
		return false
	}
	if f.Type == SnapTypeFile || f.Type == SnapTypeUnsupported || manualDeclaration(f) {
		return false
	}
	text := strings.ToLower(f.Label + " " + f.Group + " " + f.HelpText)
	if legacySensitiveQuestion(text) || matchesAny(text, "start date", "notice", "available", "availability", "licence", "license", "certif", "consent", "disabil", "criminal", "convict", "gender", "ethnicity") {
		return false
	}
	if r.Source == SourceMapping {
		return reusableGroundedCache(r.cached, profile, snap, f, r)
	}
	return validGroundedProof(r.grounded, profile, snap, f, r.IntentType, r.BindingKey, r.Value)
}

func answerTopic(f SnapField) string {
	text := strings.ToLower(f.Label + " " + f.HelpText)
	switch {
	case isWorkAuthorizationQuestion(text), matchesAny(text, "visa type", "visa expir"):
		return "work_rights"
	case strings.Contains(text, "sponsor"):
		return "sponsorship"
	case strings.Contains(text, "notice"):
		return "notice_period"
	case matchesAny(text, "start date", "available", "availability"):
		return "earliest_start_date"
	case isSalaryFormQuestion(text):
		return "salary"
	case strings.Contains(text, "relocat"):
		return "relocation"
	case strings.Contains(text, "travel"):
		return "travel"
	case matchesAny(text, "shift", "working hours"):
		return "working_hours"
	case matchesAny(text, "remote", "commut", "hybrid"):
		return "work_arrangement"
	case matchesAny(text, "certif", "licence", "license"):
		return "credentials"
	default:
		return ""
	}
}

func answerReviewReason(r FieldResolution) string {
	switch r.Reason {
	case PendingMissingProfile:
		return domain.ApplicationAnswerMissingFactReason
	case PendingNeedsPermission:
		return domain.ApplicationAnswerPermissionReason
	case PendingComposition:
		return domain.ApplicationAnswerCompositionReason
	case PendingAmbiguous:
		return domain.ApplicationAnswerConflictReason
	case PendingIncompleteDate:
		return "Jobifai could not fill every part of this date from your saved information; this application was deferred"
	default:
		return domain.ApplicationAnswerUnverifiedReason
	}
}

// prepareAnswerReviews runs before any provisional fill. Its IDs are stable for
// this execution; the recorder deduplicates retries and preserves all proposals.
func (b *Bot) prepareAnswerReviews(ctx context.Context, lazy *lazyDocGen, snap StepSnapshot, interp StepInterpretation, profile *domain.ResumeProfile) (map[string]string, error) {
	b.recordAnswerOutcomes(ctx, lazy, snap, interp)
	if lazy != nil {
		lazy.inputCandidates = nil
		lazy.inputTechnicalHold = false
		for _, r := range interp.Fields {
			lazy.inputTechnicalHold = lazy.inputTechnicalHold || technicalHoldPending(r)
		}
	}
	ids := map[string]string{}
	if err := b.guardWorkPreferenceResolutions(lazy, snap, interp, profile); err != nil {
		return nil, err
	}
	if b.cfg.ApplicationAnswers != nil && lazy != nil {
		if lazy.answerProfileDigest == "" {
			lazy.answerProfileDigest = answerEvidenceDigest(profile)
		}
		if err := b.ensureAnswerFactsCurrent(lazy); err != nil {
			return nil, err
		}
	}
	for _, r := range interp.Fields {
		f, ok := snap.FieldByRef(r.Ref)
		if !ok {
			continue
		}
		if r.Pending && !candidatePending(r) && !technicalHoldPending(r) {
			return nil, fmt.Errorf("application form could not be resolved: %s", r.Reason)
		}
		if technicalHoldPending(r) {
			// Form representation or capture failures never ask the candidate.
			continue
		}
		provisional := eligibleAnswerReview(snap, f, r, profile)
		// Answers rendered from owned facts and a shared meaning are recorded
		// with their evidence, so every use is visible in history and traceable
		// to the catalog entry that interpreted the question.
		factUse := r.Source == SourceFact && !r.Pending && r.Action == ActionFill && len(r.factEvidence) > 0
		confirmedUse := confirmedResolutionUsed(profile, snap, f, r)

		if !candidatePending(r) && !provisional && !factUse && !confirmedUse && !r.optionalGap {
			continue
		}
		if b.cfg.ApplicationAnswers == nil {
			continue
		}
		encounter := reviewEncounterIdentity(lazy, snap, f, profile, candidatePending(r) || r.optionalGap)
		encounter.ID, encounter.Status, encounter.ProposedAnswer, encounter.Reason, encounter.Source = newAttemptID(), "suggested", r.Value, "Supported phrasing needs your confirmation", string(r.Source)
		if provisional {
			encounter.Source = "profile_information"
			encounter.Reason = domain.VerifiedProfileProposalReason
		}
		if factUse {
			encounter.Source = "profile_information"
			encounter.Reason = "Answered from your current profile information using a shared question meaning"
			if r.factMeaning == "" {
				encounter.Reason = "Answered from your current profile information"
			}
			encounter.Evidence = append(encounter.Evidence, r.factEvidence...)
		}
		if r.permission != nil {
			encounter.Evidence = append(encounter.Evidence, fmt.Sprintf("Permission policy v%d: %s (%s), evidence %s revision %d", r.permission.Version, r.permission.Decision, r.permission.Reason, r.permission.EvidenceID, r.permission.Revision))
		}
		if confirmedUse {
			encounter.Source = "confirmed_information"
			encounter.Reason = "Answered from current confirmed information within its reuse scope"
		}
		if r.optionalGap {
			encounter.Status, encounter.ProposedAnswer, encounter.Optional = "required", "", true
			encounter.Reason = "Optional question left blank; saved so a later answer can be reused"
		}
		if candidatePending(r) {
			encounter.Status = "required"
			encounter.ProposedAnswer = ""
			encounter.Reason = answerReviewReason(r)
			if r.missingDetail != "" {
				encounter.Evidence = append(encounter.Evidence, r.missingDetail)
			}
		}
		if r.grounded != nil {
			for _, entry := range r.grounded.evidence {
				encounter.Evidence = append(encounter.Evidence, entry.Quote)
			}
		} else if r.cached != nil {
			for _, entry := range r.cached.Evidence {
				encounter.Evidence = append(encounter.Evidence, entry.Quote)
			}
		}
		if confirmedUse {
			var evidence []ProfileEvidence
			if r.grounded != nil {
				evidence = r.grounded.evidence
			} else if r.cached != nil {
				evidence = r.cached.Evidence
			}
			for i, a := range profile.ConfirmedAnswers {
				referenced := false
				for _, entry := range evidence {
					if index, ok := confirmedEvidenceIndex(entry.Path); ok && index == i {
						referenced = true
					}
				}
				if r.Provenance == ProvenanceConfirmedByReviewer && (a.Original.FieldSignature == encounter.FieldSignature && a.Original.Answer == r.Value || r.confirmedID != "" && a.ID == r.confirmedID) {
					referenced = true
				}
				if referenced {
					encounter.Evidence = append(encounter.Evidence, fmt.Sprintf("Confirmed information %s, revision %d; scope=%s; country=%s; employer=%s; decision=%s; methods=%s; valid_until=%s; conditions=%s", a.ID, a.Revision, a.Scope.Level, a.Scope.Country, a.Scope.Employer, a.Meaning.Decision, strings.Join(a.Meaning.Methods, ","), a.Meaning.ValidUntil, a.Meaning.Conditions))
				}
			}
		}
		if b.cfg.DB != nil {
			err := b.cfg.DB.QueryRowContext(ctx, `SELECT id FROM form_field_mappings WHERE user_id=? AND field_sig=? AND employer_key=?`, b.cfg.UserID, encounter.FieldSignature, snap.EmployerKey).Scan(&encounter.MappingID)
			if err != nil {
				encounter.MappingID = ""
			}
		}
		reviewID, err := b.cfg.ApplicationAnswers.RecordEncounter(ctx, b.cfg.UserID, encounter)
		if err != nil {
			if r.optionalGap && !candidatePending(r) {
				// Saving a blank optional question is a learning aid; it cannot
				// stop an application whose required answers are resolved.
				b.log.Warn().Err(err).Str("platform", snap.Platform).Msg("application answers: optional question not saved")
				continue
			}
			return nil, recovery.Fail(recovery.PersistenceFailed, fmt.Errorf("persist answer review: %w", err))
		}
		lazy.noteInputCandidate(reviewID, f, r, encounter, snap)
		if provisional || factUse || confirmedUse {
			ids[r.Ref] = encounter.ID
		}
	}
	return ids, nil
}

func reviewEncounterIdentity(lazy *lazyDocGen, snap StepSnapshot, f SnapField, profile *domain.ResumeProfile, pending bool) domain.ApplicationAnswerEncounter {
	encounter := domain.ApplicationAnswerEncounter{FieldSignature: f.FieldSignature(snap.Platform), Question: f.Label, TopicID: answerTopic(f), Platform: snap.Platform, Employer: snap.EmployerKey, JobScope: f.JobContext, ProfileRevision: profileDigest(profile), UseStatus: "not_used"}
	if profile != nil && len(profile.ConfirmedAnswers) > 0 {
		raw, _ := json.Marshal(profile.ConfirmedAnswers)
		encounter.ConfirmedRevision = fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	identity := f.ControlID
	if identity == "" {
		ordinal := f.Ref
		if f.BrowserField != nil {
			ordinal = fmt.Sprint(f.BrowserField.Index)
		}
		raw, _ := json.Marshal([]string{f.Group, f.Label, string(f.Type), ordinal})
		identity = string(raw)
	}
	instance, _ := json.Marshal(struct {
		Step    int
		Control string
	}{snap.StepIndex, identity})
	encounter.FieldInstanceKey = fmt.Sprintf("%x", sha256.Sum256(instance))
	// Exact shape is the conservative default. Only a verified equivalence may
	// supply GroupKey; common labels alone cannot merge distinct declarations.
	qualifiers, _ := json.Marshal(struct {
		Group, Help, Timing, OptionsHash, InputType, Locale, Min, Max, Step, Pattern string
		Options, Values                                                              []string
		Required                                                                     bool
		MaxChars                                                                     int
	}{f.Group, f.HelpText, sponsorshipTiming(f), f.OptionSetHash, f.InputType, f.Locale, f.MinValue, f.MaxValue, f.StepValue, f.Pattern, f.Options, f.OptionValues, f.Required, f.MaxChars})
	encounter.ContextKey = string(qualifiers)
	// A long dropdown keeps its full current choices (within the stored bound)
	// so the candidate can answer it in Settings.
	saved := f
	if expanded, ok := expandInterpretationOptions(f); ok && len(expanded.Options) <= domain.MaxAnswerFieldOptions {
		saved = expanded
	}
	saved = permissionContext(snap, saved)
	encounter.Field = &domain.ApplicationAnswerField{Version: 1, Type: string(saved.Type), Options: append([]string(nil), saved.Options...), OptionValues: append([]string(nil), saved.OptionValues...), Required: saved.Required, Truncated: saved.Truncated, MaxChars: saved.MaxChars, MinValue: saved.MinValue, MaxValue: saved.MaxValue, StepValue: saved.StepValue, Pattern: saved.Pattern, InputType: saved.InputType, Group: saved.Group, HelpText: saved.HelpText, DateFormat: saved.DateFormat, NativeTitle: verifiedApplicationHeading(snap, saved)}

	if lazy != nil {
		encounter.AttemptID = lazy.attemptID
		encounter.JobID = lazy.job.ID
		encounter.JobTitle = lazy.job.Title
	}
	if profile != nil {
		for _, right := range profile.ApplicationDefaults.WorkRights {
			if questionCountryMatches(f, right.Country) {
				if encounter.Country != "" && !strings.EqualFold(encounter.Country, right.Country) {
					encounter.Country = ""
					break
				}
				encounter.Country = right.Country
			}
		}
	}
	if encounter.Country == "" {
		for country := range applicationCountryAliases {
			if questionCountryMatches(f, country) {
				if encounter.Country != "" {
					encounter.Country = ""
					break
				}
				encounter.Country = country
			}
		}
	}
	if pending {
		// Locally recognised simple catalog questions have a stable meaning.
		// Retain issuer, jurisdiction, timing and choices while removing the
		// unrelated vacancy hash so repeats within that scope form one decision.
		jurisdictionKnown := encounter.Country != "" || encounter.TopicID != "sponsorship" && encounter.TopicID != "work_rights"
		if fact := missingCatalogFact(f); fact != "" && jurisdictionKnown && simpleCandidateQuestion(strings.ToLower(f.Label)) && f.Group == "" && f.HelpText == "" && !isJobDependentQuestion(f.Label) {
			encounter.GroupKey = "catalog:" + fact + ":" + sponsorshipTiming(f) + ":" + string(f.Type)
			encounter.JobScope = ""
		}
		if encounter.JobID != "" && applicationinput.IndependentReview(encounter.Question, encounter.Field) {
			// Group only in the queue. Confirmation must still be independently selectable.
			encounter.JobScope = encounter.JobID
		}
	}
	return encounter
}

func missingCatalogFact(f SnapField) string {
	label := strings.ToLower(strings.Trim(normalizeLabel(f.Label), " *?:."))
	switch {
	case label == "availability":
		return "application_defaults.availability"
	case label == "earliest start date":
		return "application_defaults.earliest_start_date"
	case answerTopic(f) == "notice_period":
		return "application_defaults.notice_period"
	case answerTopic(f) == "salary":
		return "application_defaults.salary_expectation"
	case answerTopic(f) == "sponsorship":
		return "application_defaults.requires_sponsorship"
	}
	return ""
}

func (b *Bot) knownMissingChecker(lazy *lazyDocGen) func(context.Context, StepSnapshot, SnapField, *domain.ResumeProfile) (bool, error) {
	lookup, ok := b.cfg.ApplicationAnswers.(interface {
		KnownMissing(context.Context, string, domain.ApplicationAnswerEncounter) (bool, error)
	})
	if !ok {
		return nil
	}
	return func(ctx context.Context, snap StepSnapshot, field SnapField, profile *domain.ResumeProfile) (bool, error) {
		return lookup.KnownMissing(ctx, b.cfg.UserID, reviewEncounterIdentity(lazy, snap, field, profile, true))
	}
}

func (b *Bot) answerFillRecorder(ids map[string]string) func(context.Context, SnapField, FieldResolution) error {
	return func(ctx context.Context, f SnapField, r FieldResolution) error {
		id := ids[f.Ref]
		if id == "" || b.cfg.ApplicationAnswers == nil {
			return nil
		}
		if err := b.cfg.ApplicationAnswers.MarkFilled(ctx, b.cfg.UserID, id, r.Value); err != nil {
			return recovery.Fail(recovery.PersistenceFailed, fmt.Errorf("persist filled answer: %w", err))
		}
		return nil
	}
}

func legacyAnswerKey(question string, options []string) string {
	question = strings.Split(question, "\n\nReply with at most ")[0]
	if len(options) == 0 {
		options = nil
	} else {
		copyOptions := make([]string, len(options))
		for i, option := range options {
			copyOptions[i] = normalizeLabel(option)
		}
		options = copyOptions
	}
	raw, _ := json.Marshal(struct {
		Question string
		Options  []string
	}{normalizeLabel(question), options})
	return string(raw)
}

func legacyFieldKey(field formField) string {
	raw, _ := json.Marshal(field)
	return string(raw)
}

func preparedLegacyAnswer(lazy *lazyDocGen, question string, options []string) (string, bool) {
	if lazy == nil || lazy.answerPlan == nil {
		return "", false
	}
	var found *FieldResolution
	for _, field := range lazy.answerSnapshot.Fields {
		if field.BrowserField == nil {
			continue
		}
		key := legacyFieldKey(*field.BrowserField)
		if lazy.answerActiveKey != "" && key != lazy.answerActiveKey {
			continue
		}
		if legacyAnswerKey(field.Label, field.Options) != legacyAnswerKey(question, options) {
			continue
		}
		r, ok := lazy.answerPlan[key]
		if !ok {
			continue
		}
		if found != nil {
			return "", false
		}
		found = &r
	}
	if found == nil {
		return "", false
	}
	return found.Value, true
}

// Legacy keeps its existing browser fill path but shares one batched fact
// interpretation. Reusing this plan avoids duplicate model calls per control.
func (b *Bot) prepareLegacyAnswers(ctx context.Context, lazy *lazyDocGen, fields []formField) error {
	if b.cfg.ApplicationAnswers == nil || lazy == nil {
		return nil
	}
	if err := b.ensureAnswerFactsCurrent(lazy); err != nil {
		return err
	}
	var questions []formField
	for _, f := range fields {
		if f.Type == "file" || (f.DocumentKind != "" && f.DocumentKind != "unknown") {
			continue
		}
		questions = append(questions, f)
	}
	b.reportLegacyValidationRejections(ctx, lazy, fields)
	lazy.answerPlan = nil
	lazy.answerReviewIDs = nil
	lazy.answerFilledRefs = nil
	if len(questions) == 0 {
		return nil
	}
	snap := captureStepSnapshot(questions, nil, string(b.cfg.Platform), lazy.answerStepIndex, "legacy-answers")
	scopeApplicationSnapshot(&snap, lazy)
	snap.EmployerKey = lazy.job.Company
	profile := b.currentProfile()
	lazy.answerProfileDigest = answerEvidenceDigest(profile)
	preferences, prefErr := b.loadPreferencesForJob(lazy.job)
	if prefErr != nil {
		return prefErr
	}
	si := StepInterpreter{LLM: boundFormLLM(b.cfg.AdaptiveLLM), Mapping: b.cfg.AdaptiveMapping, KnownMissing: b.knownMissingChecker(lazy), Preferences: preferences, DocumentText: b.applicationDocumentTextResolver(lazy), Knowledge: b.cfg.Knowledge, KnowledgeUser: b.cfg.UserID}
	// The same questions returning after optional fields were left blank means
	// the step did not advance; markup cannot prove they were optional.
	stepSig := snap.SemanticSignature()
	si.AnswerOptional = lazy.answerOptionalSig != "" && lazy.answerOptionalSig == stepSig
	if si.AnswerOptional {
		if lazy.answerOptionalTried == nil {
			lazy.answerOptionalTried = map[string]bool{}
		}
		lazy.answerOptionalTried[stepSig] = true
	}
	interp, err := si.InterpretStep(ctx, snap, profile)
	if err != nil {
		return err
	}
	lazy.answerOptionalSig = ""
	if !si.AnswerOptional && !lazy.answerOptionalTried[stepSig] && retryWithOptionalAnswers(errAdaptiveStepUnchanged, interp, false) {
		lazy.answerOptionalSig = stepSig
	}
	recordAdaptiveProposals(ctx, b.cfg.AdaptiveMapping, snap, interp)
	ids, err := b.prepareAnswerReviews(ctx, lazy, snap, interp, profile)
	if err != nil {
		return err
	}
	if interp.Paused {
		return pausedStepError("legacy ", lazy.answerStepIndex, interp)
	}
	lazy.answerPlan = map[string]FieldResolution{}
	lazy.answerReviewIDs = map[string]string{}
	lazy.answerSnapshot = snap
	for _, r := range interp.Fields {
		if f, ok := snap.FieldByRef(r.Ref); ok {
			if f.BrowserField == nil {
				continue
			}
			key := legacyFieldKey(*f.BrowserField)
			lazy.answerPlan[key] = r
			lazy.answerReviewIDs[key] = ids[r.Ref]
		}
	}
	return nil
}

// Legacy rescans a step before filling it again. Employer validation on that
// fresh scan, bound to a control the previous plan actually filled, is a form
// rejection exactly as on the adaptive paths. Controls that were never filled
// (technical failures, skipped or pending fields) are not counted.
func (b *Bot) reportLegacyValidationRejections(ctx context.Context, lazy *lazyDocGen, fresh []formField) {
	if len(lazy.answerFilledRefs) == 0 {
		return
	}
	var interp StepInterpretation
	for _, r := range lazy.answerPlan {
		interp.Fields = append(interp.Fields, r)
	}
	filled := make([]string, 0, len(lazy.answerFilledRefs))
	for ref := range lazy.answerFilledRefs {
		filled = append(filled, ref)
	}
	// A copy keeps the legacy fill input unchanged.
	rejected := attachAdaptiveValidationFeedback(append([]formField(nil), fresh...), lazy.answerSnapshot, interp, lazy.job)
	b.reportValidation(ctx, lazy, lazy.answerSnapshot, interp, rejected, filled)
}

func (b *Bot) markLegacyAnswerFilled(ctx context.Context, lazy *lazyDocGen, f formField, value string) error {
	if lazy == nil || b.cfg.ApplicationAnswers == nil || value == "" {
		return nil
	}
	key := legacyFieldKey(f)
	if r, ok := lazy.answerPlan[key]; ok && r.Value == value {
		if lazy.answerFilledRefs == nil {
			lazy.answerFilledRefs = map[string]bool{}
		}
		lazy.answerFilledRefs[r.Ref] = true
	}
	id := lazy.answerReviewIDs[key]
	if id != "" {
		if err := b.cfg.ApplicationAnswers.MarkFilled(ctx, b.cfg.UserID, id, value); err != nil {
			return recovery.Fail(recovery.PersistenceFailed, fmt.Errorf("persist filled answer: %w", err))
		}
	}
	if r, ok := lazy.answerPlan[key]; ok && r.Value == value && r.Provenance == ProvenanceVerifiedByModel && b.cfg.AdaptiveMapping != nil {
		if field, found := lazy.answerSnapshot.FieldByRef(r.Ref); found && validGroundedProof(r.grounded, b.currentProfile(), lazy.answerSnapshot, field, r.IntentType, r.BindingKey, value) {
			if err := b.cfg.AdaptiveMapping.Write(ctx, lazy.answerSnapshot, []FieldResolution{r}); err != nil {
				return fmt.Errorf("persist verified answer mapping: %w", err)
			}
		}
	}
	return nil
}

// Operational causes take precedence if joined with a candidate deferral.
func isCandidateDeferral(err error) bool {
	return errors.Is(err, errAdaptiveQuestionReview) && onlyFormQuestionReview(err)
}

func (b *Bot) ensureAnswerFactsCurrent(lazy *lazyDocGen) error {
	if lazy != nil && lazy.answerPreferencesDigest != "" {
		current, prefErr := b.loadPreferencesForJob(lazy.job)
		if prefErr != nil {
			return fmt.Errorf("work preferences changed during filling: %w", prefErr)
		}
		if current == nil || lazy.answerPreferencesDigest != workPreferenceDigest(current) {
			return errors.New("work preferences changed during filling; retry this application with current facts")
		}
	}
	if lazy == nil || lazy.answerProfileDigest == "" || b.cfg.ApplicationAnswers == nil && lazy.answerPreferencesDigest == "" {
		return nil
	}
	current := b.cfg.Profile
	if b.cfg.ProfileLoader != nil {
		current = b.cfg.ProfileLoader()
		if current == nil {
			return errors.New("current application profile could not be loaded; stop before using stale facts")
		}
	}
	if lazy.answerProfileDigest != answerEvidenceDigest(current) {
		return errors.New("application profile changed during filling; retry this application in a future run with current facts")
	}
	return nil
}
