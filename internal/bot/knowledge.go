package bot

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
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
}

type knowledgeBase struct {
	facts     *facts.Store
	questions *questions.Store
	now       func() time.Time
}

func newAnswerKnowledge(f *facts.Store, q *questions.Store) AnswerKnowledge {
	if f == nil || q == nil {
		return nil
	}
	return &knowledgeBase{facts: f, questions: q, now: time.Now}
}

func controlKind(f SnapField) (answerkit.ControlKind, bool) {
	switch f.Type {
	case SnapTypeText:
		if f.InputType == "textarea" {
			return answerkit.TextareaControl, true
		}
		if f.InputType == "date" {
			return answerkit.DateControl, true
		}
		return answerkit.TextControl, true
	case SnapTypeNumber:
		return answerkit.NumberControl, true
	case SnapTypeTextarea:
		return answerkit.TextareaControl, true
	case SnapTypeRadio, SnapTypeSelect:
		return answerkit.ChooseOne, true
	case SnapTypeCheckbox:
		return answerkit.ChooseMany, true
	case SnapTypeTypeahead:
		return answerkit.AutocompleteControl, true
	case SnapTypeFile:
		return answerkit.UploadControl, true
	}
	return "", false
}

func questionShape(f SnapField) (questions.Shape, bool) {
	kind, ok := controlKind(f)
	if !ok || f.Truncated {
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

func controlSpec(f SnapField, kind answerkit.ControlKind) answerkit.ControlSpec {
	spec := answerkit.ControlSpec{Kind: kind, Required: f.Required, Validation: f.ValidationErr, MaxChars: f.MaxChars, Minimum: parseBound(f.MinValue), Maximum: parseBound(f.MaxValue), Step: parseBound(f.StepValue), Pattern: f.Pattern}
	for i, label := range f.Options {
		spec.Options = append(spec.Options, answerkit.Option{ID: strconv.Itoa(i), Label: label})
	}
	return spec
}

// jobContext supplies values for catalogued placeholders such as @job.country.
func jobContext(f SnapField) map[string]string {
	ctx := map[string]string{"job.title": f.JobTitle}
	if parts := strings.Split(f.JobLocation, ","); len(parts) > 0 {
		ctx["job.country"] = strings.TrimSpace(parts[len(parts)-1])
	}
	return ctx
}

// Resolve returns a supported answer only when exactly one distinct rendering
// follows from current owned facts. Ambiguity, missing facts and preparation
// failures leave the field to the existing interpretation path.
func (k *knowledgeBase) Resolve(ctx context.Context, user string, snap StepSnapshot, f SnapField) (FieldResolution, bool) {
	if user == "" || f.Filled || f.ValidationErr != "" || manualDeclaration(f) || writtenResponseField(f) {
		return FieldResolution{}, false
	}
	shape, ok := questionShape(f)
	if !ok || shape.Kind == answerkit.UploadControl {
		return FieldResolution{}, false
	}
	meaning, found, err := k.questions.Lookup(ctx, shape)
	if err != nil || !found {
		return FieldResolution{}, false
	}
	_ = k.questions.RecordSighting(ctx, user, shape)
	req, ok := questions.Bind(meaning, answerkit.Scope{Question: f.FieldSignature(snap.Platform), Employer: snap.EmployerKey, Job: f.JobID, Platform: snap.Platform}, jobContext(f))
	if !ok || req.Kind != "fact" {
		return FieldResolution{}, false
	}
	spec := controlSpec(f, shape.Kind)
	if len(spec.Options) > 0 {
		if spec.Options, ok = questions.Options(meaning, spec.Options); !ok {
			return FieldResolution{}, false
		}
	}
	candidates, err := k.facts.Find(ctx, user, req.Concept)
	if errors.Is(err, facts.ErrProjectionStale) {
		if _, err = k.facts.Refresh(ctx, user); err == nil {
			candidates, err = k.facts.Find(ctx, user, req.Concept)
		}
	}
	if err != nil {
		log.Debug().Err(err).Str("platform", snap.Platform).Msg("answer knowledge: facts unavailable; using existing interpretation")
		return FieldResolution{}, false
	}
	var chosen *answerkit.Result
	var used []answerkit.Fact
	for _, fact := range candidates {
		result := answerkit.Render(user, fact, req, spec, k.now())
		if result.Outcome == answerkit.Conflict {
			return FieldResolution{}, false
		}
		if result.Outcome != answerkit.Supported {
			continue
		}
		if chosen != nil && (chosen.Text != result.Text || strings.Join(chosen.Selected, ",") != strings.Join(result.Selected, ",")) {
			return FieldResolution{}, false
		}
		r := result
		chosen = &r
		used = append(used, fact)
	}
	if chosen == nil {
		return FieldResolution{}, false
	}
	value := chosen.Text
	if len(chosen.Selected) > 0 {
		labels := make([]string, 0, len(chosen.Selected))
		for _, id := range chosen.Selected {
			i, err := strconv.Atoi(id)
			if err != nil || i < 0 || i >= len(f.Options) || strings.Contains(f.Options[i], ",") {
				return FieldResolution{}, false
			}
			labels = append(labels, f.Options[i])
		}
		value = strings.Join(labels, ",")
	}
	if strings.TrimSpace(value) == "" {
		return FieldResolution{}, false
	}
	answerID := snap.Platform + "\x00" + f.FieldSignature(snap.Platform) + "\x00" + f.JobID
	if err := k.facts.RecordDependencies(ctx, user, answerID, used); err != nil {
		return FieldResolution{}, false
	}
	return FieldResolution{Ref: f.Ref, Source: SourceFact, Action: ActionFill, Value: value}, true
}

// Learn publishes a verified interpretation. Only choice sets whose meaning is
// locally certain (Yes/No) carry option meanings; other choice sets are not
// learned yet. Threshold and written questions are never learned here.
func (k *knowledgeBase) Learn(ctx context.Context, user string, profile *domain.ResumeProfile, f SnapField, req answerkit.Requirement) {
	if user == "" || req.Threshold != nil || req.Kind != "fact" || writtenResponseField(f) || manualDeclaration(f) {
		return
	}
	shape, ok := questionShape(f)
	if !ok || shape.Kind == answerkit.UploadControl || shape.Kind == answerkit.ChooseMany {
		return
	}
	var options []questions.OptionMeaning
	if shape.Kind == answerkit.ChooseOne {
		if options, ok = yesNoMeanings(f.Options); !ok {
			return
		}
	}
	if err := k.questions.RecordVerified(ctx, user, shape, req, options, privateTokens(profile)); err != nil && !errors.Is(err, questions.ErrNotShareable) {
		log.Debug().Err(err).Msg("answer knowledge: verified meaning not recorded")
	}
}

func yesNoMeanings(labels []string) ([]questions.OptionMeaning, bool) {
	if len(labels) != 2 {
		return nil, false
	}
	var out []questions.OptionMeaning
	seen := map[bool]bool{}
	for _, label := range labels {
		var v bool
		switch strings.ToLower(strings.TrimSpace(label)) {
		case "yes":
			v = true
		case "no":
			v = false
		default:
			return nil, false
		}
		if seen[v] {
			return nil, false
		}
		seen[v] = true
		value := v
		out = append(out, questions.OptionMeaning{Label: label, Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &value}})
	}
	return out, true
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
