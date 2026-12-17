// Package knowledge answers interpreted questions from owned facts using the
// shared question catalog. It is independent of browsers and job sites: callers
// describe a question with neutral contracts and receive a typed result.
package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/questions"
)

// Question is one current question in neutral form. Spec options carry the
// current private option IDs and labels; meanings come from the catalog.
type Question struct {
	Group   string // private section context, never added to the shared shape
	Shape   questions.Shape
	Spec    answerkit.ControlSpec
	Scope   answerkit.Scope
	Context map[string]string // e.g. job.country, job.title
}

type Base struct {
	Facts     *facts.Store
	Questions *questions.Store
	Now       func() time.Time
	// SampleRate is the share of catalog hits sent back through the normal
	// model and verifier path, so a wrong shared meaning can still be
	// disputed. The choice is deterministic per meaning, user and day.
	SampleRate float64
}

// DefaultSampleRate is what the server uses until an admin changes it: one
// hit in twenty.
const DefaultSampleRate = domain.DefaultQuestionSampleRate

// SettingsKey stores domain.QuestionMeaningSettings for domain.SystemUserID.
const SettingsKey = "question_meaning_settings"

// SettingsReader is the part of the config store needed to read the settings.
type SettingsReader interface {
	Get(userID, key string, dst any) error
}

// LoadSampleRate returns the admin-configured sample rate. A missing store,
// a missing setting or a value outside the allowed range gives the default.
func LoadSampleRate(store SettingsReader) float64 {
	if store == nil {
		return DefaultSampleRate
	}
	settings := domain.QuestionMeaningSettings{SampleRate: DefaultSampleRate}
	if err := store.Get(domain.SystemUserID, SettingsKey, &settings); err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			log.Warn().Err(err).Msg("answer knowledge: sample rate unreadable, using the default")
		}
		return DefaultSampleRate
	}
	if !domain.ValidQuestionSampleRate(settings.SampleRate) {
		log.Warn().Float64("sample_rate", settings.SampleRate).Msg("answer knowledge: stored sample rate out of range, using the default")
		return DefaultSampleRate
	}
	return settings.SampleRate
}

func New(f *facts.Store, q *questions.Store) *Base {
	if f == nil || q == nil {
		return nil
	}
	return &Base{Facts: f, Questions: q, Now: time.Now}
}

func (b *Base) sampled(user, signature string) bool {
	if b.SampleRate <= 0 {
		return false
	}
	h := sha256.Sum256([]byte(signature + "\x00" + user + "\x00" + b.Now().UTC().Format("2006-01-02")))
	return float64(binary.BigEndian.Uint64(h[:8]))/float64(math.MaxUint64) < b.SampleRate
}

// ReportRejected records that an employer's form rejected an answer rendered
// from the meaning with this signature.
func (b *Base) ReportRejected(ctx context.Context, user, signature string) {
	if b == nil || signature == "" {
		return
	}
	if err := b.Questions.ReportRejected(ctx, user, signature); err != nil {
		log.Debug().Err(err).Msg("answer knowledge: rejection not recorded")
	}
}

// KindFor maps a captured control type to a neutral control kind. These type
// names are the shared capture vocabulary, not any site's markup.
func KindFor(controlType, inputType string) (answerkit.ControlKind, bool) {
	switch controlType {
	case "text":
		switch inputType {
		case "textarea", "contenteditable":
			return answerkit.TextareaControl, true
		case "date":
			return answerkit.DateControl, true
		case "number", "numeric":
			return answerkit.NumberControl, true
		}
		return answerkit.TextControl, true
	case "number":
		return answerkit.NumberControl, true
	case "textarea":
		return answerkit.TextareaControl, true
	case "radio", "select":
		return answerkit.ChooseOne, true
	case "checkbox":
		return answerkit.ChooseMany, true
	case "typeahead":
		return answerkit.AutocompleteControl, true
	case "file":
		return answerkit.UploadControl, true
	}
	return "", false
}

// CountryFromLocation takes the last comma-separated part of a vacancy
// location. A missing location leaves @job.country unresolved (fail closed).
func CountryFromLocation(location string) string {
	parts := strings.Split(location, ",")
	return strings.TrimSpace(parts[len(parts)-1])
}

var (
	timeUnitWords = map[string]*regexp.Regexp{
		"days":   regexp.MustCompile(`\bdays?\b`),
		"weeks":  regexp.MustCompile(`\bweeks?\b`),
		"months": regexp.MustCompile(`\bmonths?\b|\bmos?\b`),
		"years":  regexp.MustCompile(`\byears?\b|\byrs?\b`),
	}
	totalWording  = regexp.MustCompile(`\b(total|overall|in total|career)\b|\b(work|professional|working) experience\b`)
	narrowWording = regexp.MustCompile(`\b(similar|relevant|related|role|position|industry|field|sector|as an?|in this|in that|with)\b`)
)

// WordingFits is a deterministic check that the question's own words agree
// with the interpreted requirement, so a model-stated meaning alone cannot
// put a years value in a months question or a career total in a narrower one.
// Pay questions must name their currency and pay period.
func WordingFits(req answerkit.Requirement, unit string, shape questions.Shape) bool {
	if req.Concept == "salary" && !questions.SalaryWordingFits(req, shape) {
		return false
	}
	text := strings.ToLower(shape.Text + " " + shape.Help)
	if unit != "" {
		mentioned := false
		for name, re := range timeUnitWords {
			if re.MatchString(text) {
				if name == unit {
					return wordingFitsConcept(req, text)
				}
				mentioned = true
			}
		}
		if mentioned {
			return false
		}
	}
	return wordingFitsConcept(req, text)
}

// experience.duration is total experience across all roles. Questions about
// experience in a role, field, industry or with a tool are something else.
func wordingFitsConcept(req answerkit.Requirement, text string) bool {
	if req.Concept == "experience.duration" {
		return totalWording.MatchString(text) && !narrowWording.MatchString(text)
	}
	return true
}

// Answer returns exactly one supported rendering from current owned facts, or
// false. A miss is not evidence that the candidate lacks the information. A
// sighting is recorded only for catalogued questions. On a catalog miss a
// fixed set of unambiguous wordings is read locally (LocalMeaning), so owned
// facts answer them before any meaning has been learned. A stale or missing
// fact projection is rebuilt here, so no profile save is needed first.
func (b *Base) Answer(ctx context.Context, user string, q Question) (answerkit.Result, []answerkit.Fact, questions.Meaning, bool) {
	var none questions.Meaning
	if b == nil || user == "" || q.Shape.Kind == answerkit.UploadControl {
		return answerkit.Result{}, nil, none, false
	}
	meaning, found, err := b.Questions.Lookup(ctx, q.Shape)
	if err != nil {
		return answerkit.Result{}, nil, none, false
	}
	semantic := questions.Describe(q.Shape.Text, q.Shape.Help)
	if q.Group != "" {
		semantic = questions.Semantic{}
	}
	privateOnly := false
	catalogued := found
	if found {
		if err := b.Questions.RecordSighting(ctx, user, q.Shape); err != nil {
			log.Debug().Err(err).Msg("answer knowledge: sighting not recorded")
		}
		if b.sampled(user, meaning.Signature) {
			// Let the checked model path answer; its verified reading confirms the
			// meaning again or disputes it.
			if err := b.Questions.RecordSampled(ctx, user, meaning.Signature); err != nil {
				log.Debug().Err(err).Msg("answer knowledge: sample not recorded")
			}
			return answerkit.Result{}, nil, none, false
		}
	} else if meaning, found = LocalMeaning(q.Shape); !found {
		if semantic.Key() == "" || !b.Questions.Unseen(ctx, q.Shape) {
			return answerkit.Result{}, nil, none, false
		}
		meaning, found = privateMeaning(q.Shape, semantic)
		if !found {
			// Don't ask a model to guess a mapping that the current options
			// or units cannot establish from an applicable confirmation.
			if q.Spec.Required && (q.Shape.Kind == answerkit.ChooseOne || q.Shape.Kind == answerkit.ChooseMany || q.Shape.Kind == answerkit.NumberControl) {
				req := semantic.Requirement
				req.Scope = q.Scope
				if facts, err := b.candidates(ctx, user, req.Concept); err == nil {
					for _, fact := range facts {
						if fact.SemanticKey != "" && answerkit.AppliesTo(user, fact, req, b.Now()) {
							return answerkit.Result{Outcome: answerkit.Conflict}, nil, none, false
						}
					}
				}
			}
			return answerkit.Result{}, nil, none, false
		}
		privateOnly = true
	}
	req, ok := questions.Bind(meaning, q.Scope, q.Context)
	if !ok || req.Kind != "fact" || !WordingFits(req, answerkit.EffectiveUnit(req, q.Spec), q.Shape) {
		return answerkit.Result{}, nil, none, false
	}
	spec := q.Spec
	if len(spec.Options) > 0 {
		if spec.Options, ok = questions.Options(meaning, spec.Options); !ok {
			return answerkit.Result{}, nil, none, false
		}
	}
	candidates, err := b.candidates(ctx, user, req.Concept)
	if err != nil {
		log.Debug().Err(err).Msg("answer knowledge: owned facts unavailable")
		return answerkit.Result{}, nil, none, false
	}
	var chosen *answerkit.Result
	var used []answerkit.Fact
	now := b.Now()
	key := semantic.Key()
	conflict := answerkit.Result{Outcome: answerkit.Conflict}
	if key != "" && (semantic.Requirement.Key() != meaning.Requirement.Key() || (!catalogued && !privateOnly && !b.Questions.Unseen(ctx, q.Shape))) {
		key = ""
	}
	if key != "" && conflictingEvidence(user, req, candidates, now) {
		return conflict, nil, none, false
	}
	for _, fact := range candidates {
		targetKey := key
		if key != "" && req.Concept == "notice" && req.Unit == "" && fact.Value.Unit != "" {
			// A generic text or select question may express the original unit.
			// Never supply a bare number to a unitless numeric control.
			qualified := semantic
			qualified.Requirement.Unit = fact.Value.Unit
			targetKey = qualified.Key()
		}
		if (privateOnly && fact.SemanticKey == "") || (fact.SemanticKey != "" && fact.SemanticKey != targetKey) {
			continue
		}
		result := answerkit.Render(user, fact, req, spec, now)
		if result.Outcome == answerkit.Conflict || fact.SemanticKey != "" && (result.Outcome == answerkit.Incompatible || result.Outcome == answerkit.CaptureRequired) {
			return conflict, nil, none, false
		}
		if result.Outcome != answerkit.Supported {
			continue
		}
		if chosen != nil && (chosen.Text != result.Text || !slices.Equal(chosen.Selected, result.Selected)) {
			return conflict, nil, none, false
		}
		r := result
		chosen = &r
		used = append(used, fact)
	}
	if chosen == nil {
		return answerkit.Result{}, nil, none, false
	}
	return *chosen, used, meaning, true
}

// Compare current, applicable evidence before trying to render it. A range
// that cannot fit a numeric control still matters when another answer can.
func conflictingEvidence(user string, req answerkit.Requirement, candidates []answerkit.Fact, now time.Time) bool {
	var first *answerkit.Value
	hasTyped, different := false, false
	for _, fact := range candidates {
		if !answerkit.AppliesTo(user, fact, req, now) {
			continue
		}
		hasTyped = hasTyped || fact.SemanticKey != ""
		value := fact.Value
		if req.Concept == "notice" && value.Kind == answerkit.Text {
			if duration, ok := questions.Duration(value.String, req.Unit); ok {
				value = duration
			}
		}
		if first == nil {
			first = &value
		} else if !reflect.DeepEqual(*first, value) {
			different = true
		}
	}
	return hasTyped && different
}

func (b *Base) candidates(ctx context.Context, user, concept string) ([]answerkit.Fact, error) {
	candidates, err := b.Facts.Find(ctx, user, concept)
	if errors.Is(err, facts.ErrProjectionStale) {
		if _, err = b.Facts.Refresh(ctx, user); err == nil {
			candidates, err = b.Facts.Find(ctx, user, concept)
		}
	}

	return candidates, err
}

// Conflicts checks a deterministic profile answer against the same owned
// evidence, without publishing a sighting, sampling or invoking a model.
func (b *Base) Conflicts(ctx context.Context, user string, q Question) bool {
	if b == nil || user == "" || q.Group != "" {
		return false
	}
	sem := questions.Describe(q.Shape.Text, q.Shape.Help)
	if sem.Key() == "" {
		return false
	}
	req := sem.Requirement
	req.Scope = q.Scope
	candidates, err := b.candidates(ctx, user, req.Concept)
	return err == nil && conflictingEvidence(user, req, candidates, b.Now())
}
