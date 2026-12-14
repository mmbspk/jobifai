package applicationanswers_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/questions"
)

func gapEncounter(p *domain.ResumeProfile, id, question string) domain.ApplicationAnswerEncounter {
	return domain.ApplicationAnswerEncounter{ID: id, FieldSignature: "sig-" + id, Question: question, Status: "required", Employer: "Fixture employer", Country: "Australia", Platform: "fixture", ProfileRevision: applicationanswers.ProfileRevision(p), Reason: domain.ApplicationAnswerMissingFactReason, Source: "review", Field: &domain.ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}, Required: true}}
}

func TestSavingAFactReleasesCataloguedGapsWithoutModelCalls(t *testing.T) {
	svc, cfg, db := setup(t)
	_, err := db.Exec(`INSERT INTO users(id,email,password_hash) VALUES('third','third@fixture.test','fixture')`)
	require.NoError(t, err)
	ctx := context.Background()
	p := domain.ResumeProfile{}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	catalogued := "Would this employment need us to sponsor a work visa for you?"
	yes, no := true, false
	// Two distinct users must agree before a meaning is used.
	for _, user := range []string{"other", "third"} {
		require.NoError(t, (&questions.Store{DB: db}).RecordVerified(ctx, user, questions.Shape{Text: catalogued, Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}},
			answerkit.Requirement{Concept: "sponsorship.current", Kind: "fact", Qualifiers: map[string]string{"country": "@job.country"}},
			[]questions.OptionMeaning{{Label: "Yes", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &yes}}, {Label: "No", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &no}}}, nil))
	}
	released, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "catalogued", catalogued))
	require.NoError(t, err)
	unknown, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "uncatalogued", "Have you worked in a regulated environment?"))
	require.NoError(t, err)

	assert.Zero(t, svc.RecheckGaps(ctx, "candidate"), "an unknown sponsorship fact releases nothing")

	p.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{{Country: "Australia", RequiresSponsorship: &no}}
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	detail, err := svc.GetReview(ctx, "candidate", released)
	require.NoError(t, err)
	assert.Equal(t, "outdated", detail.Lifecycle, "the saved fact now answers the catalogued question")
	detail, err = svc.GetReview(ctx, "candidate", unknown)
	require.NoError(t, err)
	assert.Equal(t, "active", detail.Lifecycle, "questions without a catalogued meaning stay actionable")
	assert.Zero(t, svc.RecheckGaps(ctx, "other"), "another user's gaps are untouched")

	// In the server the recheck runs after the save returns.
	background, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "background", catalogued+" "))
	require.NoError(t, err)
	svc.RecheckInBackground = true
	p.Summary = "Saved again"
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	require.True(t, svc.WaitForRechecks(ctx))
	detail, err = svc.GetReview(ctx, "candidate", background)
	require.NoError(t, err)
	assert.Equal(t, "outdated", detail.Lifecycle, "a background recheck releases the gap after the save returns")

	// After shutdown starts, saves still succeed and rechecks stop promptly.
	stopped, stop := context.WithCancel(ctx)
	stop()
	svc.BackgroundContext = stopped
	pending, err := svc.RecordEncounter(ctx, "candidate", gapEncounter(&p, "after-shutdown", catalogued+"  "))
	require.NoError(t, err)
	p.Summary = "Saved during shutdown"
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	require.True(t, svc.WaitForRechecks(ctx))
	detail, err = svc.GetReview(ctx, "candidate", pending)
	require.NoError(t, err)
	assert.Equal(t, "active", detail.Lifecycle, "no recheck work runs after shutdown; the next save repeats it")
}

// Saved gaps are rechecked with the date rules of live answering: a split
// date box asks its caption's question and must be able to show its part, and
// a whole-date control takes only its captured format.
func TestRecheckUsesTheDateRulesOfLiveAnswering(t *testing.T) {
	svc, cfg, db := setup(t)
	_, err := db.Exec(`INSERT INTO users(id,email,password_hash) VALUES('third','third@fixture.test','fixture')`)
	require.NoError(t, err)
	ctx := context.Background()
	p := domain.ResumeProfile{}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	caption, typed, plain := "When could you start?", "Available from", "Earliest availability"
	start := answerkit.Requirement{Concept: "start_date", Kind: "fact"}
	for _, user := range []string{"other", "third"} {
		require.NoError(t, (&questions.Store{DB: db}).RecordVerified(ctx, user, questions.Shape{Text: caption, Kind: answerkit.DateControl}, start, nil, nil))
		require.NoError(t, (&questions.Store{DB: db}).RecordVerified(ctx, user, questions.Shape{Text: typed, Kind: answerkit.TextControl}, start, nil, nil))
		require.NoError(t, (&questions.Store{DB: db}).RecordVerified(ctx, user, questions.Shape{Text: typed, Kind: answerkit.DateControl}, start, nil, nil))
		require.NoError(t, (&questions.Store{DB: db}).RecordVerified(ctx, user, questions.Shape{Text: typed + " (DD/MM/YYYY)", Kind: answerkit.TextControl}, start, nil, nil))
		require.NoError(t, (&questions.Store{DB: db}).RecordVerified(ctx, user, questions.Shape{Text: plain, Kind: answerkit.TextControl}, start, nil, nil))
	}
	days := make([]string, 31)
	for i := range days {
		days[i] = strconv.Itoa(i + 1)
	}
	gap := func(id, question string, field domain.ApplicationAnswerField) string {
		e := gapEncounter(&p, id, question)
		field.Version, field.Required = 1, true
		e.Field = &field
		reviewID, err := svc.RecordEncounter(ctx, "candidate", e)
		require.NoError(t, err)
		return reviewID
	}
	cases := map[string]struct {
		id       string
		released bool
	}{
		"a full day list":                      {gap("day", "Day", domain.ApplicationAnswerField{Type: "select", Options: days, Group: caption}), true},
		"a numeric month box":                  {gap("month", "Month", domain.ApplicationAnswerField{Type: "number", InputType: "numeric", Group: caption}), true},
		"a month box of unknown width":         {gap("month-text", "Month", domain.ApplicationAnswerField{Type: "text", InputType: "text", Group: caption}), false},
		"a stated month width":                 {gap("month-mm", "Month", domain.ApplicationAnswerField{Type: "text", InputType: "text", Group: caption, DateFormat: "MM"}), true},
		"a year list without the year":         {gap("year", "Year", domain.ApplicationAnswerField{Type: "select", Options: []string{"2025", "2026"}, Group: caption}), false},
		"a year box limited to an earlier one": {gap("year-max", "Year", domain.ApplicationAnswerField{Type: "number", InputType: "numeric", Group: caption, MaxValue: "2026"}), false},
		"a box without a caption":              {gap("uncaptioned", "Day", domain.ApplicationAnswerField{Type: "select", Options: days}), false},
		"an incomplete list":                   {gap("truncated", "Day", domain.ApplicationAnswerField{Type: "select", Options: days[:20], Truncated: true, Group: caption}), false},
		"an unknown date format":               {gap("unknown", typed, domain.ApplicationAnswerField{Type: "text", InputType: "text", DateFormat: answerkit.UnknownDateFormat}), false},
		"a stated date format":                 {gap("stated", typed, domain.ApplicationAnswerField{Type: "text", InputType: "text", DateFormat: "DD/MM/YYYY"}), true},
		"a date past the latest allowed":       {gap("latest", typed, domain.ApplicationAnswerField{Type: "text", InputType: "date", MaxValue: "2026-12-31", DateFormat: answerkit.ISODateFormat}), false},
		"a native date with its format":        {gap("native", typed, domain.ApplicationAnswerField{Type: "text", InputType: "date", MinValue: "2027-01-01", DateFormat: answerkit.ISODateFormat}), true},
		// Gaps saved before formats were recorded fail closed.
		"an older native date":               {gap("old-native", typed, domain.ApplicationAnswerField{Type: "text", InputType: "date", MinValue: "2027-01-01"}), false},
		"an older date question":             {gap("old-text", typed, domain.ApplicationAnswerField{Type: "text", InputType: "text"}), false},
		"an older stated-format question":    {gap("old-stated", typed+" (DD/MM/YYYY)", domain.ApplicationAnswerField{Type: "text", InputType: "text"}), false},
		"a wording not recognised as a date": {gap("plain", plain, domain.ApplicationAnswerField{Type: "text", InputType: "text"}), true},
	}
	p.ApplicationDefaults.EarliestStartDate = "2027-02-05"
	require.NoError(t, svc.SaveProfile(ctx, "candidate", &p, ""))
	for name, tc := range cases {
		detail, err := svc.GetReview(ctx, "candidate", tc.id)
		require.NoError(t, err, name)
		want := "active"
		if tc.released {
			want = "outdated"
		}
		assert.Equal(t, want, detail.Lifecycle, name)
	}
}
