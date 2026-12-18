package bot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

// SourceFact: rendered deterministically from an owned fact and a verified,
// shared question meaning. It is never written to the mapping cache.
const SourceFact ResolutionSource = "fact"

// AnswerKnowledge connects the interpreter to site-neutral question meanings
// and private candidate facts. Any failure falls back to the existing path.
type AnswerKnowledge interface {
	Resolve(ctx context.Context, user string, snap StepSnapshot, f SnapField) (FieldResolution, bool)
	Learn(ctx context.Context, user string, profile *domain.ResumeProfile, f SnapField, req answerkit.Requirement)
	// ReportRejected records that the employer's form rejected an answer
	// rendered from the shared meaning with this signature.
	ReportRejected(ctx context.Context, user, signature string)
}

type conflictChecker interface {
	conflicts(context.Context, string, StepSnapshot, SnapField) bool
}

type knowledgeBase struct {
	base *knowledge.Base
}

func newAnswerKnowledge(f *facts.Store, q *questions.Store) AnswerKnowledge {
	return newSampledAnswerKnowledge(f, q, 0)
}

// newSampledAnswerKnowledge sends sampleRate of catalog hits back through the
// checked model path for re-verification.
func newSampledAnswerKnowledge(f *facts.Store, q *questions.Store, sampleRate float64) AnswerKnowledge {
	base := knowledge.New(f, q)
	if base == nil {
		return nil
	}
	base.SampleRate = sampleRate
	return &knowledgeBase{base: base}
}

func questionShape(f SnapField) (questions.Shape, bool) {
	kind, ok := knowledge.KindFor(string(f.Type), f.InputType)
	if !ok {
		return questions.Shape{}, false
	}
	// A day, month or year box asks the question of its caption: the three
	// boxes of one split date share one meaning, never "Day" on its own. The
	// shape never includes a box's choices, so a long day or year list is read
	// from its complete choices by the date adapter instead.
	if datePartOf(f) != "" {
		if strings.TrimSpace(f.Group) == "" {
			return questions.Shape{}, false
		}
		return questions.Shape{Text: f.Group, Help: f.HelpText, Kind: answerkit.DateControl}, true
	}
	if f.Truncated {
		return questions.Shape{}, false
	}
	return questions.Shape{Text: f.Label, Help: f.HelpText, Kind: kind, Options: append([]string(nil), f.Options...)}, true
}

func parseBound(s string) *float64 {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return nil
	}
	return &v
}

// ControlSpecFor builds a neutral control from captured constraints. Option
// IDs are positions in the current option list, mapped back after rendering.
func ControlSpecFor(kind answerkit.ControlKind, required bool, validation string, maxChars int, minValue, maxValue, step, pattern string, options []string) answerkit.ControlSpec {
	spec := answerkit.ControlSpec{Kind: kind, Required: required, Validation: validation, MaxChars: maxChars, Minimum: parseBound(minValue), Maximum: parseBound(maxValue), Step: parseBound(step), Pattern: pattern}
	for i, label := range options {
		spec.Options = append(spec.Options, answerkit.Option{ID: strconv.Itoa(i), Label: label})
	}
	return spec
}

// SelectedLabels converts rendered option IDs back to the current labels. A
// single choice is the label itself, commas included ("$80,000 - $99,999").
// At the legacy string boundary, require lossless round-trip to the same set.
func SelectedLabels(result answerkit.Result, options []string, group bool) (string, bool) {
	if len(result.Selected) == 0 {
		return result.Text, strings.TrimSpace(result.Text) != ""
	}
	labels := make([]string, 0, len(result.Selected))
	for _, id := range result.Selected {
		i, err := strconv.Atoi(id)
		if err != nil || i < 0 || i >= len(options) {
			return "", false
		}
		labels = append(labels, options[i])
	}
	if !group {
		return labels[0], len(labels) == 1
	}
	field := &domain.ApplicationAnswerField{Version: 1, Type: "checkbox", Options: options}
	encoded, err := domain.SelectionValue(labels)
	if err != nil {
		return "", false
	}
	actual, err := field.SelectionLabels(encoded)
	if err != nil {
		return "", false
	}
	canonical, err := domain.SelectionValue(actual)
	slices.Sort(labels)
	slices.Sort(actual)
	return canonical, err == nil && slices.Equal(actual, labels)
}

func (k *knowledgeBase) Resolve(ctx context.Context, user string, snap StepSnapshot, f SnapField) (FieldResolution, bool) {
	if user == "" || f.Filled || f.ValidationErr != "" || manualDeclaration(f) || writtenResponseField(f) && questions.Describe(f.Label, f.HelpText).Requirement.Concept != "notice" {
		return FieldResolution{}, false
	}
	shape, ok := questionShape(f)
	if !ok || !accessibleIdentityAgrees(f) {
		return FieldResolution{}, false
	}
	spec, ok := dateControlSpec(snap, f, ControlSpecFor(shape.Kind, f.Required, f.ValidationErr, f.MaxChars, f.MinValue, f.MaxValue, f.StepValue, f.Pattern, f.Options))
	if !ok {
		return FieldResolution{}, false
	}
	spec.Locale = f.Locale
	q := ownedQuestion(snap, f, shape, spec)
	result, used, meaning, ok := k.base.Answer(ctx, user, q)
	if result.Outcome == answerkit.Conflict && f.Required {
		return FieldResolution{Ref: f.Ref, Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingAmbiguous}, true
	}
	if !ok {
		return FieldResolution{}, false
	}
	// Optional fields are filled from facts at no cost, as agreed, except pay:
	// disclosing an expectation the employer made optional stays a choice.
	if !f.Required && meaning.Requirement.Concept == "salary" {
		return FieldResolution{}, false
	}
	value, ok := SelectedLabels(result, f.Options, shape.Kind == answerkit.ChooseMany || f.Type == SnapTypeCheckbox)
	if !ok {
		return FieldResolution{}, false
	}
	// Rich-text editors take one plain line, checked as their visible text.
	if f.InputType == "contenteditable" && !plainEditorText(value) {
		return FieldResolution{}, false
	}
	if datePartOf(f) != "" {
		for _, fact := range used {
			if fact.Value.Kind != answerkit.Date || fact.Value.String != used[0].Value.String {
				return FieldResolution{}, false
			}
		}
		if !splitDateAgrees(snap, f, used[0].Value.String) {
			return FieldResolution{}, false
		}
	}
	evidence := make([]string, 0, len(used)+1)
	for _, fact := range used {
		for _, e := range fact.Evidence {
			if e.Quote != "" {
				evidence = append(evidence, e.Quote)
			}
		}
	}
	signature := meaning.Signature
	if strings.HasPrefix(signature, knowledge.LocalPrefix) {
		// A local reading is not a shared meaning: nothing to report rejections against.
		evidence = append(evidence, "Question read from its wording; concept="+meaning.Requirement.Concept)
		signature = ""
	} else {
		evidence = append(evidence, fmt.Sprintf("Shared question meaning %s, version %d; concept=%s", meaning.Signature[:12], meaning.Version, meaning.Requirement.Concept))
	}
	resolution := FieldResolution{Ref: f.Ref, Source: SourceFact, Action: ActionFill, Value: value, factEvidence: evidence, factMeaning: signature}
	if datePartOf(f) != "" {
		resolution.factDate = used[0].Value.String
	}
	return resolution, true
}

func (k *knowledgeBase) ReportRejected(ctx context.Context, user, signature string) {
	k.base.ReportRejected(ctx, user, signature)
}

// reportFactValidationRejections tells the catalog which fact answers the
// employer's form visibly rejected, so meanings rejected for several users are
// disputed. Pass only refs from attachAdaptiveValidationFeedback: technical
// fill failures (detached controls, missing refs, stale options) are not
// rejections of a meaning.
//
// Only fields the executor actually filled count: a field left empty by a
// technical failure can later show the employer's "required" message, which
// says nothing about the meaning.
func (b *Bot) reportFactValidationRejections(ctx context.Context, interp StepInterpretation, validationRefs, filledRefs []string) {
	if b.cfg.Knowledge == nil || len(validationRefs) == 0 {
		return
	}
	filled := make(map[string]bool, len(filledRefs))
	for _, ref := range filledRefs {
		filled[ref] = true
	}
	failed := make(map[string]bool, len(validationRefs))
	for _, ref := range validationRefs {
		failed[ref] = filled[ref]
	}
	for _, r := range interp.Fields {
		if failed[r.Ref] && r.Source == SourceFact && r.factMeaning != "" {
			b.cfg.Knowledge.ReportRejected(ctx, b.cfg.UserID, r.factMeaning)
		}
	}
}

// Learn publishes a verified interpretation. Option meanings are derived
// locally (Yes/No, and duration ranges for duration concepts); a choice set
// with any label that is not understood is not learned. Threshold questions
// ("at least N years?") are learned as Yes/No choices only.
func (k *knowledgeBase) Learn(ctx context.Context, user string, profile *domain.ResumeProfile, f SnapField, req answerkit.Requirement) {
	if user == "" || req.Kind != "fact" || writtenResponseField(f) || manualDeclaration(f) {
		return
	}
	shape, ok := questionShape(f)
	if !ok || shape.Kind == answerkit.UploadControl {
		return
	}
	if req.Threshold != nil {
		threshold := *req.Threshold
		if threshold.Unit == "" {
			threshold.Unit = answerkit.EffectiveUnit(req, answerkit.ControlSpec{})
		}
		if shape.Kind != answerkit.ChooseOne || threshold.Kind != answerkit.Number || threshold.Unit == "" || threshold.Validate() != nil {
			return
		}
		req.Threshold = &threshold
	}
	// The question's own words must agree with the stated meaning before it
	// is shared: unit and, for total experience, clearly total wording.
	if !knowledge.WordingFits(req, answerkit.EffectiveUnit(req, answerkit.ControlSpec{}), shape) {
		return
	}
	var options []questions.OptionMeaning
	if shape.Kind == answerkit.ChooseMany {
		if f.Group != "" || !accessibleIdentityAgrees(f) {
			return
		}
		if options, ok = questions.ManyOptions(shape, req); !ok {
			return
		}
	}
	if shape.Kind == answerkit.ChooseOne {
		if options, ok = questions.DeriveOptionMeanings(req, f.Options); !ok {
			return
		}
	}
	if err := k.base.Questions.RecordVerified(ctx, user, shape, req, options, append(privateTokens(profile), f.JobTitle, f.rejectedValue)); err != nil && !errors.Is(err, questions.ErrNotShareable) {
		log.Debug().Msg("answer knowledge: verified meaning not recorded")
	}
}

func yesNoMeanings(labels []string) ([]questions.OptionMeaning, bool) {
	return questions.DeriveOptionMeanings(answerkit.Requirement{}, labels)
}

func privateTokens(p *domain.ResumeProfile) []string {
	if p == nil {
		return nil
	}
	pi := p.PersonalInformation
	tokens := []string{pi.Name, pi.Surname, pi.Email, pi.Phone, pi.Address, pi.ZipCode, pi.City}
	for _, e := range p.ExperienceDetails {
		tokens = append(tokens, e.Company)
	}
	return tokens
}

func ownedQuestion(snap StepSnapshot, f SnapField, shape questions.Shape, spec answerkit.ControlSpec) knowledge.Question {
	return knowledge.Question{
		Group:   f.Group,
		Shape:   shape,
		Spec:    spec,
		Scope:   answerkit.Scope{Question: f.FieldSignature(snap.Platform), Employer: snap.EmployerKey, Job: f.JobID, Platform: snap.Platform},
		Context: map[string]string{"job.title": f.JobTitle, "job.country": knowledge.CountryFromLocation(f.JobLocation)},
	}
}

func (k *knowledgeBase) conflicts(ctx context.Context, user string, snap StepSnapshot, f SnapField) bool {
	shape, ok := questionShape(f)
	return ok && k.base.Conflicts(ctx, user, ownedQuestion(snap, f, shape, answerkit.ControlSpec{}))
}
