package questions

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	appdb "github.com/user/jobifai/internal/db"
)

func catalogFixture(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	db, err := appdb.Open(filepath.Join(t.TempDir(), "questions.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, user := range []string{"first", "second"} {
		_, err = db.Exec(`INSERT INTO users(id,email,password_hash) VALUES(?,?,?)`, user, user+"@fixture.test", "fixture")
		require.NoError(t, err)
	}
	return &Store{DB: db}, db
}

func yesNoFixture() []OptionMeaning {
	yes, no := true, false
	return []OptionMeaning{{Label: "Yes", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &yes}}, {Label: "No", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &no}}}
}

func sponsorship() answerkit.Requirement {
	return answerkit.Requirement{Concept: "sponsorship.current", Kind: "fact", Qualifiers: map[string]string{"country": "@job.country"}}
}

func TestSignatureIgnoresTypographyAndOptionOrderButNotMeaning(t *testing.T) {
	a := Shape{Text: "Do you require sponsorship?*", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}}
	b := Shape{Text: "  do you   REQUIRE sponsorship ", Kind: answerkit.ChooseOne, Options: []string{"no", "yes"}}
	assert.Equal(t, Signature(a), Signature(b))
	c := b
	c.Text = "Will you require sponsorship in the future"
	assert.NotEqual(t, Signature(a), Signature(c), "current and future sponsorship are distinct questions")
	d := b
	d.Kind = answerkit.TextControl
	assert.NotEqual(t, Signature(a), Signature(d))
}

func TestPrivateWordingNeverEntersTheCatalog(t *testing.T) {
	for _, shape := range []Shape{
		{Text: "Is amina.k@example.com your email", Kind: answerkit.ChooseOne},
		{Text: "Confirm your number +61 400 123 456", Kind: answerkit.ChooseOne},
		{Text: "See https://employer.example/terms", Kind: answerkit.ChooseOne},
		{Text: "Is Amina Khan your legal name", Kind: answerkit.ChooseOne},
		{Text: "Upload your resume", Kind: answerkit.UploadControl},
	} {
		assert.False(t, Shareable(shape, []string{"Amina", "Khan"}), shape.Text)
	}
	assert.True(t, Shareable(Shape{Text: "Do you have a current driver's licence", Kind: answerkit.ChooseOne}, []string{"Amina"}))
}

func TestMeaningIsSharedOnlyAfterDistinctUsersAgreeAndDisputesStopReuse(t *testing.T) {
	s, _ := catalogFixture(t)
	ctx := context.Background()
	shape := Shape{Text: "Do you require visa sponsorship to work here?", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}}
	equivalent := Shape{Text: "do you require visa sponsorship to work here", Kind: answerkit.ChooseOne, Options: []string{"No", "Yes"}}
	req := sponsorship()
	req.Scope = answerkit.Scope{Employer: "Acme", Job: "job-1", Question: "sig"}
	for range 3 {
		require.NoError(t, s.RecordVerified(ctx, "first", shape, req, yesNoFixture(), nil))
	}
	_, ok, err := s.Lookup(ctx, equivalent)
	require.NoError(t, err)
	assert.False(t, ok, "one user's repeated verifications are not enough to share")
	require.NoError(t, s.RecordVerified(ctx, "second", shape, sponsorship(), yesNoFixture(), nil))
	m, ok, err := s.Lookup(ctx, equivalent)
	require.NoError(t, err)
	require.True(t, ok, "two distinct users agreeing make the meaning usable for equivalent wording")
	assert.Equal(t, answerkit.Scope{}, m.Requirement.Scope, "one application's scope never becomes global meaning")

	bound, ok := Bind(m, answerkit.Scope{Employer: "Other"}, map[string]string{"job.country": "Australia"})
	require.True(t, ok)
	assert.Equal(t, "Australia", bound.Qualifiers["country"])
	assert.Equal(t, "Other", bound.Scope.Employer)
	_, ok = Bind(m, answerkit.Scope{}, nil)
	assert.False(t, ok, "an unresolved job placeholder fails closed")
	seen, err := s.Seen(ctx, "second", shape)
	require.NoError(t, err)
	assert.Equal(t, 1, seen)

	different := sponsorship()
	different.Concept = "sponsorship.future"
	require.NoError(t, s.RecordVerified(ctx, "second", shape, different, yesNoFixture(), nil))
	_, ok, err = s.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "a conflicting verified interpretation disputes the meaning")
}

func TestCountryConceptsRequireACountry(t *testing.T) {
	s, _ := catalogFixture(t)
	shape := Shape{Text: "Do you require visa sponsorship to work here?", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}}
	for _, concept := range []string{"sponsorship.current", "sponsorship.future", "work_rights.status"} {
		err := s.RecordVerified(context.Background(), "first", shape, answerkit.Requirement{Concept: concept, Kind: "fact"}, yesNoFixture(), nil)
		require.ErrorIs(t, err, ErrNotShareable, concept)
	}
}

func TestUnknownConceptsAndIncompleteOptionsAreRejected(t *testing.T) {
	s, _ := catalogFixture(t)
	ctx := context.Background()
	shape := Shape{Text: "Favourite colour", Kind: answerkit.TextControl}
	require.ErrorIs(t, s.RecordVerified(ctx, "first", shape, answerkit.Requirement{Concept: "colour", Kind: "fact"}, nil, nil), ErrNotShareable)
	choice := Shape{Text: "Do you require sponsorship", Kind: answerkit.ChooseOne, Options: []string{"Yes", "Prefer not to say"}}
	require.ErrorIs(t, s.RecordVerified(ctx, "first", choice, sponsorship(), []OptionMeaning{{Label: "Prefer not to say", Meaning: answerkit.Value{Kind: answerkit.Unknown}}}, nil), ErrNotShareable)
	require.Error(t, s.RecordVerified(ctx, "", shape, sponsorship(), nil, nil))
}

func TestCurrentOptionsMustAllHaveCataloguedMeanings(t *testing.T) {
	m := Meaning{Options: yesNoFixture()}
	for i := range m.Options {
		m.Options[i].Label = normalize(m.Options[i].Label)
	}
	got, ok := Options(m, []answerkit.Option{{ID: "a", Label: "YES"}, {ID: "b", Label: "No"}})
	require.True(t, ok)
	assert.Equal(t, "a", got[0].ID, "private option identity stays from the current control")
	assert.True(t, *got[0].Meaning.Bool)
	_, ok = Options(m, []answerkit.Option{{ID: "a", Label: "Yes"}, {ID: "c", Label: "Only with conditions"}})
	assert.False(t, ok)
}

func TestDeclineOptionsAreSharedOnlyAsMarkedNonAnswers(t *testing.T) {
	s, _ := catalogFixture(t)
	ctx := context.Background()
	shape := Shape{Text: "Do you require sponsorship", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No", "Prefer not to say"}}
	unknown := answerkit.Value{Kind: answerkit.Unknown}
	yes := true
	for name, options := range map[string][]OptionMeaning{
		"decline flag on an answer label": append(yesNoFixture(), OptionMeaning{Label: "Negotiable", Meaning: unknown, Decline: true}),
		"decline with a meaning":          append(yesNoFixture(), OptionMeaning{Label: "Prefer not to say", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &yes}, Decline: true}),
		"only decline":                    {{Label: "Prefer not to say", Meaning: unknown, Decline: true}},
	} {
		require.ErrorIs(t, s.RecordVerified(ctx, "first", shape, sponsorship(), options, nil), ErrNotShareable, name)
	}
	options := append(yesNoFixture(), OptionMeaning{Label: "Prefer not to say", Meaning: unknown, Decline: true})
	for _, user := range []string{"first", "second"} {
		require.NoError(t, s.RecordVerified(ctx, user, shape, sponsorship(), options, nil))
	}
	m, ok, err := s.Lookup(ctx, shape)
	require.NoError(t, err)
	require.True(t, ok)
	got, ok := Options(m, []answerkit.Option{{ID: "0", Label: "Yes"}, {ID: "1", Label: "No"}, {ID: "2", Label: "Prefer not to say"}})
	require.True(t, ok)
	assert.True(t, got[2].Decline)
	assert.False(t, got[0].Decline)
}

func TestTrainingCatalogRejectsInjectedContent(t *testing.T) {
	store, db := catalogFixture(t)
	ctx := context.Background()
	shape := Shape{Text: "Are you willing to relocate?", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}}
	req := Describe(shape.Text, "").Requirement
	options, ok := DeriveOptionMeanings(req, shape.Options)
	require.True(t, ok)
	for _, private := range []string{"private@fixture.test", "account ID: ABC", "candidate-48291", "(Li)", "SecretOrg"} {
		req.Scope.Employer = "SecretOrg"
		bad := shape
		bad.Help = private
		require.ErrorIs(t, store.RecordVerified(ctx, "first", bad, req, options, []string{"Li"}), ErrNotShareable)
		bad.Help = ""
		bad.Options = []string{"Yes", private}
		require.ErrorIs(t, store.RecordVerified(ctx, "first", bad, req, options, []string{"Li"}), ErrNotShareable)
	}
	options[0].Meaning = answerkit.Value{Kind: answerkit.Text, String: "private@fixture.test"}
	require.ErrorIs(t, store.RecordVerified(ctx, "first", shape, req, options, nil), ErrNotShareable)
	for _, r := range []answerkit.Requirement{{Kind: "fact", Concept: "notice", Unit: "private@fixture.test"}, {Kind: "fact", Concept: "skill.duration", Qualifiers: map[string]string{"skill": "private@fixture.test"}}} {
		require.ErrorIs(t, store.RecordVerified(ctx, "first", Shape{Text: "Notice period", Kind: answerkit.TextControl}, r, nil, nil), ErrNotShareable)
	}
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM question_meanings").Scan(&count))
	require.Zero(t, count)
}

func TestTrainingRetentionAndAccountCascade(t *testing.T) {
	ctx := context.Background()
	store, db := catalogFixture(t)
	event := Observation(Shape{Text: "Notice period", Kind: answerkit.TextControl}, false)
	for _, user := range []string{"first", "second"} {
		require.NoError(t, store.Observe(ctx, TrainingSource{Owner: user}, "same replay", event))
	}
	count := func(want int) {
		var got int
		require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM question_training_events").Scan(&got))
		require.Equal(t, want, got)
	}
	count(2)
	_, err := db.Exec("DELETE FROM users WHERE id='first'")
	require.NoError(t, err)
	count(1)
	_, err = db.Exec("UPDATE question_training_events SET created_at=datetime('now','-30 days')")
	require.NoError(t, err)
	require.NoError(t, store.PruneTraining(ctx))
	count(0)
	event.Eligibility = "quarantined"
	event.Outcome = "submitted"
	require.False(t, event.Reviewable())
	event.Reason = "private@fixture.test"
	require.Error(t, store.Observe(ctx, TrainingSource{Owner: "second"}, "bad event", event))
	count(0)
}
