package facts

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
)

func literal(q, value string) domain.ConfirmedApplicationAnswer {
	return domain.ConfirmedApplicationAnswer{ID: "a", Revision: 1, Status: "active",
		Original: domain.ConfirmedAnswerOriginal{Question: q, Answer: value, FieldSignature: "sig", Field: &domain.ApplicationAnswerField{Version: 1, Type: "text"}},
		Meaning:  domain.AnswerMeaning{Kind: "fact", Statement: "Question: " + q + "\nConfirmed answer: " + value},
		Scope:    domain.AnswerReuseScope{Level: "equivalent"}}
}

func projected(t *testing.T, a domain.ConfirmedApplicationAnswer) []answerkit.Fact {
	t.Helper()
	p, err := Build("owner", domain.ResumeProfile{}, domain.WorkPreferences{}, []domain.ConfirmedApplicationAnswer{a}, time.Now())
	require.NoError(t, err)
	var typed []answerkit.Fact
	for _, f := range p.Facts {
		if f.SemanticKey != "" {
			typed = append(typed, f)
		}
	}
	return typed
}

func TestTypedConfirmationDistinguishesBoundsDatesAndPreferences(t *testing.T) {
	for _, tc := range []struct {
		q, answer, concept, unit string
		kind                     answerkit.ValueKind
	}{
		{"Notice period", "three months", "notice", "months", answerkit.Number},
		{"Notice period", "at least three months", "notice", "months", answerkit.Range},
		{"Earliest start date", "2027-06-01", "start_date", "", answerkit.Date},
		{"How many hours per week do you prefer to work?", "35", "working_hours", "hours/week", answerkit.Number},
		{"Are you willing to travel up to 25%?", "Yes", "travel", "", answerkit.Boolean},
		{"Are you willing to relocate?", "No", "relocation.willing", "", answerkit.Boolean},
		{"City of residence", "Berlin", "contact.city", "", answerkit.Text},
	} {
		a := literal(tc.q, tc.answer)
		a.Scope.Level = "employer"
		a.Scope.Employer = "Acme"
		a.Original.Employer = "Acme"
		a.Meaning.Conditions = "during probation"
		a.Meaning.ValidUntil = "2028-01-01"
		fs := projected(t, a)
		require.Len(t, fs, 1, tc.q)
		f := fs[0]
		require.Equal(t, tc.concept, f.Concept)
		require.Equal(t, tc.kind, f.Value.Kind)
		require.Equal(t, tc.unit, f.Value.Unit)
		require.Equal(t, "Acme", f.Scope.Employer)
		require.Equal(t, a.Meaning.ValidUntil, f.ValidUntil)
		require.Equal(t, a.Meaning.Conditions, f.Scope.Conditions)
		require.Equal(t, "confirmation", f.Evidence[0].Source)
		require.Equal(t, a.Meaning.Statement, f.Evidence[0].Quote)
		switch tc.kind {
		case answerkit.Range:
			require.Equal(t, 3., *f.Value.Bounds.Minimum)
			require.Nil(t, f.Value.Bounds.Maximum)
		case answerkit.Boolean:
			require.Equal(t, tc.answer == "Yes", *f.Value.Bool)
		}
		if tc.concept == "travel" {
			require.Equal(t, map[string]string{"willing_up_to": "25%"}, f.Qualifiers)
			require.Nil(t, f.Value.Bounds)
		}
	}
	a := literal("Preferred work arrangements", "Remote,Hybrid")
	a.Original.Field = &domain.ApplicationAnswerField{Version: 1, Type: "checkbox", Options: []string{"Remote", "Hybrid", "On-site"}}
	fs := projected(t, a)
	require.Len(t, fs, 1)
	require.Equal(t, []string{"hybrid", "remote"}, fs[0].Value.Items, "unselected options are not negatives")
}

func TestTypedProjectionDoesNotInferAuthority(t *testing.T) {
	for _, a := range []domain.ConfirmedApplicationAnswer{literal("City of residence", "unknown"), literal("Notice period", "maybe 3 months"), literal("Notice period", "3"), literal("Notice period (months)", "3 years"), literal("Are you willing to relocate?", "Unknown"), literal("Earliest start date", "2026-02-30"), literal("Do you consent to a background check?", "Yes"), literal("Are you willing to travel up to 25%?", "Prefer not to say")} {
		require.Empty(t, projected(t, a))
	}
	for _, edit := range []func(*domain.ConfirmedApplicationAnswer){
		func(a *domain.ConfirmedApplicationAnswer) { a.Meaning.Kind = "verification_consent" },
		func(a *domain.ConfirmedApplicationAnswer) { a.Meaning.Kind = "answer_only" },
		func(a *domain.ConfirmedApplicationAnswer) { a.Scope.Level = "question" },
		func(a *domain.ConfirmedApplicationAnswer) { a.Original.Field = nil },
		func(a *domain.ConfirmedApplicationAnswer) { a.Original.Field.HelpText = "After probation only" },
		func(a *domain.ConfirmedApplicationAnswer) { a.Meaning.Statement = "Actually, six months" },
		func(a *domain.ConfirmedApplicationAnswer) { a.Status = "revoked" },
	} {
		a := literal("Notice period", "3 months")
		edit(&a)
		require.Empty(t, projected(t, a))
	}
}

func TestVersionThreeBackfillIsOwnedAndRepeatable(t *testing.T) {
	s, _, db := fixture(t)
	a := literal("Notice period", "3 months")
	a.Meaning.Statement = a.Original.Answer // legacy literal, no review revision
	for _, user := range []string{"candidate", "other"} {
		_, err := s.Refresh(t.Context(), user)
		require.NoError(t, err)
	}
	_, err := db.Exec("INSERT INTO application_answer_reviews(id,user_id,group_key,question,status,profile_revision) VALUES('r','candidate','g','Notice period','required','rev')")
	require.NoError(t, err)
	raw := func(v any) string { b, err := json.Marshal(v); require.NoError(t, err); return string(b) }
	_, err = db.Exec("INSERT INTO confirmed_application_answers(id,user_id,review_id,original_json,meaning_json,scope_json) VALUES('a','candidate','r',?,?,?)", raw(a.Original), raw(a.Meaning), raw(a.Scope))
	require.NoError(t, err)
	_, err = db.Exec("UPDATE candidate_fact_projections SET projection_version=2,dirty=0 WHERE user_id='candidate'")
	require.NoError(t, err)
	_, err = s.Find(t.Context(), "candidate", "notice")
	require.ErrorIs(t, err, ErrProjectionStale)
	first, err := s.Refresh(t.Context(), "candidate")
	require.NoError(t, err)
	second, err := s.Refresh(t.Context(), "candidate")
	require.NoError(t, err)
	require.Equal(t, first, second)
	fs, err := s.Find(t.Context(), "candidate", "notice")
	require.NoError(t, err)
	require.Len(t, fs, 1)
	require.Equal(t, 3., *fs[0].Value.Numeric)
	other, err := s.Find(t.Context(), "other", "notice")
	require.NoError(t, err)
	require.Empty(t, other)
	var original string
	require.NoError(t, db.QueryRow("SELECT original_json FROM confirmed_application_answers WHERE id='a'").Scan(&original))
	require.Equal(t, raw(a.Original), original)
	_, err = db.Exec("UPDATE confirmed_application_answers SET status='revoked', revision=revision+1 WHERE id='a'")
	require.NoError(t, err)
	_, err = s.Refresh(t.Context(), "candidate")
	require.NoError(t, err)
	fs, err = s.Find(t.Context(), "candidate", "notice")
	require.NoError(t, err)
	require.Empty(t, fs)
}

func TestTypedConfirmationNeverWidensQuestionOrCountry(t *testing.T) {
	a := literal("Notice period", "two weeks")
	a.Original.JobID = "job"
	a.Original.Country = "DE"
	a.Original.Platform = "platform"
	a.Original.Employer = "Acme"
	a.Scope = domain.AnswerReuseScope{Level: "question", JobID: "job", Country: "DE", Platform: "platform", Employer: "Acme"}
	a.Meaning.Conditions = "after probation"
	a.Meaning.ValidUntil = "2027-01-01"
	fs := projected(t, a)
	require.Len(t, fs, 1)
	f := fs[0]
	req := answerkit.Requirement{Concept: "notice", Kind: "fact", Qualifiers: map[string]string{"country": "DE"}, Unit: "weeks", Scope: answerkit.Scope{Job: "job", Question: "sig", Employer: "Acme", Platform: "platform", Conditions: "after probation"}}
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	require.True(t, answerkit.AppliesTo("owner", f, req, now))
	require.False(t, answerkit.AppliesTo("owner", f, req, now.AddDate(0, 0, 1)))
	for _, change := range []func(*answerkit.Requirement){
		func(r *answerkit.Requirement) { r.Scope.Question = "another" },
		func(r *answerkit.Requirement) { r.Scope.Job = "other" },
		func(r *answerkit.Requirement) { r.Scope.Platform = "other" },
		func(r *answerkit.Requirement) { r.Scope.Conditions = "" },
		func(r *answerkit.Requirement) { r.Qualifiers = nil },
	} {
		other := req
		change(&other)
		require.False(t, answerkit.AppliesTo("owner", f, other, now))
	}
}
