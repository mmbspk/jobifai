// Package knowledge answers interpreted questions from owned facts using the
// shared question catalog. It is independent of browsers and job sites: callers
// describe a question with neutral contracts and receive a typed result.
package knowledge

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/questions"
)

// Question is one current question in neutral form. Spec options carry the
// current private option IDs and labels; meanings come from the catalog.
type Question struct {
	Shape   questions.Shape
	Spec    answerkit.ControlSpec
	Scope   answerkit.Scope
	Context map[string]string // e.g. job.country, job.title
}

type Base struct {
	Facts     *facts.Store
	Questions *questions.Store
	Now       func() time.Time
}

func New(f *facts.Store, q *questions.Store) *Base {
	if f == nil || q == nil {
		return nil
	}
	return &Base{Facts: f, Questions: q, Now: time.Now}
}

// KindFor maps a captured control type to a neutral control kind. These type
// names are the shared capture vocabulary, not any site's markup.
func KindFor(controlType, inputType string) (answerkit.ControlKind, bool) {
	switch controlType {
	case "text":
		switch inputType {
		case "textarea":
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

// Answer returns exactly one supported rendering from current owned facts, or
// false. A miss is not evidence that the candidate lacks the information. A
// sighting is recorded only for catalogued questions.
func (b *Base) Answer(ctx context.Context, user string, q Question) (answerkit.Result, []answerkit.Fact, questions.Meaning, bool) {
	var none questions.Meaning
	if b == nil || user == "" || q.Shape.Kind == answerkit.UploadControl {
		return answerkit.Result{}, nil, none, false
	}
	meaning, found, err := b.Questions.Lookup(ctx, q.Shape)
	if err != nil || !found {
		return answerkit.Result{}, nil, none, false
	}
	if err := b.Questions.RecordSighting(ctx, user, q.Shape); err != nil {
		log.Debug().Err(err).Msg("answer knowledge: sighting not recorded")
	}
	req, ok := questions.Bind(meaning, q.Scope, q.Context)
	if !ok || req.Kind != "fact" {
		return answerkit.Result{}, nil, none, false
	}
	spec := q.Spec
	if len(spec.Options) > 0 {
		if spec.Options, ok = questions.Options(meaning, spec.Options); !ok {
			return answerkit.Result{}, nil, none, false
		}
	}
	candidates, err := b.Facts.Find(ctx, user, req.Concept)
	if errors.Is(err, facts.ErrProjectionStale) {
		if _, err = b.Facts.Refresh(ctx, user); err == nil {
			candidates, err = b.Facts.Find(ctx, user, req.Concept)
		}
	}
	if err != nil {
		return answerkit.Result{}, nil, none, false
	}
	var chosen *answerkit.Result
	var used []answerkit.Fact
	for _, fact := range candidates {
		result := answerkit.Render(user, fact, req, spec, b.Now())
		if result.Outcome == answerkit.Conflict {
			return answerkit.Result{}, nil, none, false
		}
		if result.Outcome != answerkit.Supported {
			continue
		}
		if chosen != nil && (chosen.Text != result.Text || strings.Join(chosen.Selected, ",") != strings.Join(result.Selected, ",")) {
			return answerkit.Result{}, nil, none, false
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
