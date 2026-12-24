package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

// Force unresolved facts down the live review path without a model fallback.
func (s *headingAnswerStore) KnownMissing(_ context.Context, _ string, e domain.ApplicationAnswerEncounter) (bool, error) {
	return strings.Contains(e.Question, "previously worked"), nil
}

func headingFact(platform string) domain.ConfirmedApplicationAnswer {
	const q = "Have you previously worked for Acme Inc.?"
	return domain.ConfirmedApplicationAnswer{
		ID: "fact", Revision: 1, Status: "active", Scope: domain.AnswerReuseScope{Level: "question"},
		Original: domain.ConfirmedAnswerOriginal{Question: q, Answer: "Yes", Employer: "Acme Inc.", Platform: platform,
			Field: &domain.ApplicationAnswerField{Version: 1, Type: "select", Options: []string{"Yes", "No"}}},
		Meaning: domain.AnswerMeaning{Kind: "fact", Statement: "Question: " + q + "\nConfirmed answer: Yes"},
	}
}

func TestFactReuseNativeHeading(t *testing.T) {
	for _, platform := range []string{"linkedin", "seek"} {
		for _, mode := range []string{"reuse", "missing", "changed"} {
			t.Run(platform+"/"+mode, func(t *testing.T) {
				a := headingFact(platform)
				q := a.Original.Question
				store := &headingAnswerStore{}
				if mode != "missing" {
					store.rules = []domain.ConfirmedApplicationAnswer{a}
				}
				if mode == "changed" {
					q = "Have you previously worked for a subsidiary of Acme Inc.?"
				}
				complete, val, coord, err := runHeadingFixture(t, platform == "seek", q, store)
				if mode == "reuse" {
					require.NoError(t, err)
					require.True(t, complete)
					require.Equal(t, "Yes", val)
					require.Empty(t, coord.calls)
					return
				}
				require.False(t, complete)
				require.Empty(t, val)
				require.Len(t, coord.calls, 1)
				require.True(t, coord.calls[0].Live)
				require.Len(t, coord.calls[0].Items, 1)
				item := coord.calls[0].Items[0]
				require.Equal(t, q, item.Question)
				require.NotNil(t, item.Field)
				require.True(t, item.Field.NativeTitle)
				require.NotEmpty(t, item.Field.Group)
			})
		}
	}
}

func TestFactHeadingBoundaries(t *testing.T) {
	snap := StepSnapshot{Platform: "seek", EmployerKey: "Acme Inc."}
	a := headingFact("seek")
	f := SnapField{Label: a.Original.Question, Type: SnapTypeSelect, Options: []string{"No", "Yes"}, Group: "Your details", BrowserField: &formField{Group: "Your details", ApplicationHeading: "seek"}}
	replay := func(field SnapField, answers ...domain.ConfirmedApplicationAnswer) bool {
		_, ok := priorExactConfirmation(&domain.ResumeProfile{ConfirmedAnswers: answers}, snap, field)
		return ok
	}
	require.True(t, replay(f, a))
	other := a
	other.ID = "conflict"
	other.Original.Answer = "No"
	require.False(t, replay(f, a, other))
	for name, change := range map[string]func(*SnapField){
		"unverified":        func(x *SnapField) { x.BrowserField = nil },
		"same text legend":  func(x *SnapField) { x.BrowserField = &formField{Group: x.Group} },
		"different section": func(x *SnapField) { x.Group = "Employment history"; x.BrowserField = &formField{Group: x.Group} },
		"changed help":      func(x *SnapField) { x.HelpText = "Include all subsidiaries" },
		"changed choices":   func(x *SnapField) { x.Options = []string{"Yes", "No", "Unknown"} },
		"invalid":           func(x *SnapField) { x.ValidationErr = "Invalid" },
		"truncated":         func(x *SnapField) { x.Truncated = true },
		"record":            func(x *SnapField) { x.ProfileRecordPath = "/experience/0" },
		"accessible name":   func(x *SnapField) { x.AccessibleName = "Another question" },
	} {
		t.Run(name, func(t *testing.T) { x := f; change(&x); require.False(t, replay(x, a)) })
	}
	for name, change := range map[string]func(*domain.ConfirmedApplicationAnswer){
		"wrong employer":   func(x *domain.ConfirmedApplicationAnswer) { x.Original.Employer = "Other" },
		"wrong job":        func(x *domain.ConfirmedApplicationAnswer) { x.Scope.JobID = "other" },
		"expired":          func(x *domain.ConfirmedApplicationAnswer) { x.Meaning.ValidUntil = "2000-01-01" },
		"revoked":          func(x *domain.ConfirmedApplicationAnswer) { x.Status = "revoked" },
		"consent":          func(x *domain.ConfirmedApplicationAnswer) { x.Meaning.Kind = "verification_consent" },
		"preference":       func(x *domain.ConfirmedApplicationAnswer) { x.Meaning.Kind = "preference" },
		"application only": func(x *domain.ConfirmedApplicationAnswer) { x.Meaning.Kind = "answer_only" },
		"saved section":    func(x *domain.ConfirmedApplicationAnswer) { x.Original.Field.Group = "Employment history" },
	} {
		t.Run(name, func(t *testing.T) { x := headingFact("seek"); change(&x); require.False(t, replay(f, x)) })
	}
	declaration := f
	declaration.Label = "Do you consent to a background check?"
	sensitive := headingFact("seek")
	sensitive.Original.Question = declaration.Label
	require.False(t, replay(declaration, sensitive))

	saved := headingFact("seek")
	saved.Original.Field = reviewEncounterIdentity(nil, snap, f, basicProfile(), true).Field
	require.True(t, saved.Original.Field.NativeTitle)
	bare := f
	bare.Group = ""
	bare.BrowserField = &formField{}
	require.True(t, replay(bare, saved))
	legend := f
	legend.BrowserField = &formField{Group: f.Group}
	require.False(t, replay(legend, saved))
	saved.Original.Field.NativeTitle = false
	require.False(t, replay(bare, saved))
	require.True(t, replay(f, saved))
}

func TestFactHeadingTextRescan(t *testing.T) {
	br := workerFixtureBrowser(t, func(string) string {
		return `<html><body><form data-testid="quick-apply-form"><h1>Your details</h1>
 <div id="controls"><label for="city">Which city do you live in?</label><input id="city" required></div>
 </form></body></html>`
	})
	page := navigateAndWait(t, br, "https://au.seek.com/job/82345680/apply")
	b := newTestBot(t)
	scan := func() SnapField {
		fields, _, err := b.scanAdaptiveStep(t.Context(), page)
		require.NoError(t, err)
		snap := captureStepSnapshot(fields, nil, "seek", 0, "Application")
		require.Len(t, snap.Fields, 1)
		return snap.Fields[0]
	}
	original := scan()
	snap := StepSnapshot{Platform: "seek", EmployerKey: "Acme Inc."}
	a := headingFact("seek")
	a.Original.Question = original.Label
	a.Original.Answer = "Sydney"
	a.Meaning.Statement = "I live in Sydney."
	a.Original.Field = &domain.ApplicationAnswerField{Version: 1, Type: "text", InputType: original.InputType, Required: true}
	p := &domain.ResumeProfile{ConfirmedAnswers: []domain.ConfirmedApplicationAnswer{a}}
	res, ok := priorExactConfirmation(p, snap, original)
	require.True(t, ok)
	require.Equal(t, "Sydney", res.Value)
	changed := original
	changed.MaxChars = 2
	_, ok = priorExactConfirmation(p, snap, changed)
	require.False(t, ok)
	_, err := currentAdaptiveControl(t.Context(), page, original)
	require.NoError(t, err)
	page.MustEval(`()=>document.querySelector('#controls').insertAdjacentHTML('afterbegin','<h2>Your details</h2>')`)
	section := scan()
	require.Equal(t, original.Group, section.Group)
	_, ok = priorExactConfirmation(p, snap, section)
	require.False(t, ok)
	_, err = currentAdaptiveControl(t.Context(), page, original)
	require.Error(t, err)
}
