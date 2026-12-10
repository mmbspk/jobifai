package facts

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
)

func boolPtr(v bool) *bool { return &v }
func scalar(p Projection, source, path string) answerkit.Fact {
	for _, f := range p.Facts {
		if f.ID == factID(source, path) {
			return f
		}
	}
	return answerkit.Fact{}
}

func TestProjectionPreservesUnknownScopeEvidenceAndRelationships(t *testing.T) {
	profile := domain.ResumeProfile{Summary: "I manage client projects.", Skills: []string{"Scheduling"}, ExperienceDetails: []domain.ExperienceDetail{{Company: "Acme", EmploymentPeriod: "2020-2026", SkillsAcquired: []string{"Scheduling"}}}, Projects: []domain.Project{{Name: "Event", Description: "Planned a client event", Technologies: []string{"Spreadsheets"}}}, ApplicationDefaults: domain.ApplicationDefaults{WorkRights: []domain.ApplicationWorkRight{{Country: "Australia", Status: "Permanent resident", RequiresSponsorship: boolPtr(false)}}, FormAnswers: map[string]string{"mapping_original": "Only this application"}}}
	p, err := Build("candidate", profile, domain.WorkPreferences{}, nil)
	require.NoError(t, err)
	f := scalar(p, "profile", "/application_defaults/work_rights/0/requires_sponsorship")
	require.Equal(t, answerkit.Boolean, f.Value.Kind)
	assert.False(t, *f.Value.Bool)
	assert.Equal(t, map[string]string{"country": "Australia"}, f.Qualifiers)
	assert.Empty(t, scalar(p, "profile", "/application_defaults/work_rights/0/future_requires_sponsorship").ID, "unknown does not become false")
	assert.Equal(t, "form_answers:mapping_original", scalar(p, "profile", "/application_defaults/form_answers/mapping_original").Scope.Question)
	assert.Len(t, p.Links, 4)
	for _, f := range p.Facts {
		assert.Equal(t, "candidate", f.Owner)
		assert.NotEmpty(t, f.Evidence)
		assert.NotEqual(t, "skill.duration", f.Concept, "a skill in a role does not prove full-period experience")
	}
	assert.Equal(t, "2020-2026", scalar(p, "profile", "/experience_details/0/employment_period").Value.String)
	rebuilt, err := Build("candidate", profile, domain.WorkPreferences{}, nil)
	require.NoError(t, err)
	assert.Equal(t, p, rebuilt, "projection is deterministic")
	profile.PersonalInformation.Phone = "123"
	changed, err := Build("candidate", profile, domain.WorkPreferences{}, nil)
	require.NoError(t, err)
	assert.Equal(t, f.Evidence, scalar(changed, "profile", "/application_defaults/work_rights/0/requires_sponsorship").Evidence, "phone edit does not change unrelated source evidence revisions")
}

func TestProfileSidecarCannotCreateConfirmedAuthority(t *testing.T) {
	a := domain.ConfirmedApplicationAnswer{ID: "permission", Revision: 1, Status: "active", Meaning: domain.AnswerMeaning{Kind: "verification_consent", Statement: "I permit identity checks", ValidUntil: "2027-01-01", Conditions: "For this application"}, Scope: domain.AnswerReuseScope{Level: "question", Country: "Australia"}, Original: domain.ConfirmedAnswerOriginal{Question: "Original", FieldSignature: "original-sig"}}
	p, err := Build("candidate", domain.ResumeProfile{ConfirmedAnswers: []domain.ConfirmedApplicationAnswer{a}}, domain.WorkPreferences{}, nil)
	require.NoError(t, err)
	assert.Empty(t, p.Facts)
	p, err = Build("candidate", domain.ResumeProfile{}, domain.WorkPreferences{}, []domain.ConfirmedApplicationAnswer{a})
	require.NoError(t, err)
	require.Len(t, p.Facts, 1)
	f := p.Facts[0]
	assert.Equal(t, "confirmed", f.Authority)
	assert.Equal(t, "permission", f.Kind)
	assert.Equal(t, "source.statement", f.Concept, "free-form consent is not a normalized allow boolean")
	assert.Equal(t, "original-sig", f.Scope.Question)
	assert.Equal(t, "For this application", f.Scope.Conditions)
	assert.Equal(t, "2027-01-01", f.ValidUntil)
	a.Status = "revoked"
	p, err = Build("candidate", domain.ResumeProfile{}, domain.WorkPreferences{}, []domain.ConfirmedApplicationAnswer{a})
	require.NoError(t, err)
	assert.Empty(t, p.Facts)
}

func TestSupportedPeriodsCountOverlapWithoutInventingPrecision(t *testing.T) {
	days, err := SupportedDays([]Period{{"2026-01-01", "2026-01-11"}, {"2026-01-05", "2026-01-16"}, {"2026-02-01", "2026-02-03"}})
	require.NoError(t, err)
	assert.Equal(t, 17, days)
	for _, p := range [][]Period{nil, {{"2020", "2026"}}, {{"2026-01-01", "Present"}}, {{"2026-01-03", "2026-01-01"}}} {
		_, err = SupportedDays(p)
		assert.Error(t, err)
	}
}
