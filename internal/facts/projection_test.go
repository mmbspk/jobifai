package facts

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
)

var testDay = time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)

func boolPtr(v bool) *bool { return &v }
func scalar(p Projection, source, path string) answerkit.Fact {
	for _, f := range p.Facts {
		if f.ID == factID(source, path) {
			return f
		}
		for _, evidence := range f.Evidence {
			if evidence.Source == source && evidence.Path == path {
				return f
			}
		}
	}
	return answerkit.Fact{}
}

func TestProjectionPreservesUnknownScopeEvidenceAndRelationships(t *testing.T) {
	profile := domain.ResumeProfile{Summary: "I manage client projects.", Skills: []string{"Scheduling"}, ExperienceDetails: []domain.ExperienceDetail{{Company: "Acme", EmploymentPeriod: "2020-2026", SkillsAcquired: []string{"Scheduling"}}}, Projects: []domain.Project{{Name: "Event", Description: "Planned a client event", Technologies: []string{"Spreadsheets"}}}, ApplicationDefaults: domain.ApplicationDefaults{WorkRights: []domain.ApplicationWorkRight{{Country: "Australia", Status: "Permanent resident", RequiresSponsorship: boolPtr(false)}}, FormAnswers: map[string]string{"mapping_original": "Only this application"}}}
	p, err := Build("candidate", profile, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	f := scalar(p, "profile", "/application_defaults/work_rights/0/requires_sponsorship")
	require.Equal(t, answerkit.Boolean, f.Value.Kind)
	assert.False(t, *f.Value.Bool)
	assert.Equal(t, map[string]string{"country": "Australia"}, f.Qualifiers)
	assert.Empty(t, scalar(p, "profile", "/application_defaults/work_rights/0/future_requires_sponsorship").ID, "unknown does not become false")
	assert.Equal(t, "form_answers:mapping_original", scalar(p, "profile", "/application_defaults/form_answers/mapping_original").Scope.Question)
	assert.Len(t, p.Links, 7, "four source links plus derived-from links for the career and skill durations")
	for _, f := range p.Facts {
		assert.Equal(t, "candidate", f.Owner)
		assert.NotEmpty(t, f.Evidence)
	}
	// A year-only period gives a certain range, never a guessed exact number.
	duration := scalar(p, "derived", "/derived/skill_duration/scheduling")
	require.Equal(t, "skill.duration", duration.Concept)
	assert.Equal(t, "derived", duration.Authority)
	require.Equal(t, answerkit.Range, duration.Value.Kind)
	assert.Equal(t, 5.0, *duration.Value.Bounds.Minimum)
	assert.Equal(t, 7.0, *duration.Value.Bounds.Maximum)
	assert.Empty(t, scalar(p, "derived", "/derived/skill_duration/spreadsheets").ID, "undated project tools contribute no duration")
	assert.Equal(t, "2020-2026", scalar(p, "profile", "/experience_details/0/employment_period").Value.String)
	rebuilt, err := Build("candidate", profile, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	assert.Equal(t, p, rebuilt, "projection is deterministic")
	profile.PersonalInformation.Phone = "123"
	changed, err := Build("candidate", profile, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	assert.Equal(t, f.Evidence, scalar(changed, "profile", "/application_defaults/work_rights/0/requires_sponsorship").Evidence, "phone edit does not change unrelated source evidence revisions")
}

func TestProfileSidecarCannotCreateConfirmedAuthority(t *testing.T) {
	a := domain.ConfirmedApplicationAnswer{ID: "permission", Revision: 1, Status: "active", Meaning: domain.AnswerMeaning{Kind: "verification_consent", Statement: "I permit identity checks", ValidUntil: "2027-01-01", Conditions: "For this application"}, Scope: domain.AnswerReuseScope{Level: "question", Country: "Australia"}, Original: domain.ConfirmedAnswerOriginal{Question: "Original", FieldSignature: "original-sig"}}
	p, err := Build("candidate", domain.ResumeProfile{ConfirmedAnswers: []domain.ConfirmedApplicationAnswer{a}}, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	assert.Empty(t, p.Facts)
	p, err = Build("candidate", domain.ResumeProfile{}, domain.WorkPreferences{}, []domain.ConfirmedApplicationAnswer{a}, testDay)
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
	p, err = Build("candidate", domain.ResumeProfile{}, domain.WorkPreferences{}, []domain.ConfirmedApplicationAnswer{a}, testDay)
	require.NoError(t, err)
	assert.Empty(t, p.Facts)
}

func TestStartAndVisaExpiryDatesAreExactDates(t *testing.T) {
	profile := domain.ResumeProfile{ApplicationDefaults: domain.ApplicationDefaults{EarliestStartDate: "2027-02-01", WorkRights: []domain.ApplicationWorkRight{{Country: "Australia", VisaExpiryDate: "2028-06-30"}, {Country: "Canada", VisaExpiryDate: "June 2028"}}}}
	p, err := Build("candidate", profile, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	start := scalar(p, "profile", "/application_defaults/earliest_start_date")
	assert.Equal(t, answerkit.Value{Kind: answerkit.Date, String: "2027-02-01"}, start.Value)
	expiry := scalar(p, "profile", "/application_defaults/work_rights/0/visa_expiry_date")
	assert.Equal(t, "work_rights.visa_expiry", expiry.Concept)
	assert.Equal(t, answerkit.Value{Kind: answerkit.Date, String: "2028-06-30"}, expiry.Value)
	assert.Equal(t, answerkit.Text, scalar(p, "profile", "/application_defaults/work_rights/1/visa_expiry_date").Value.Kind, "wording that is not an ISO date stays text")
}

func TestProfileRecordEvidenceAndLinksStayStableAcrossReordering(t *testing.T) {
	first := domain.ExperienceDetail{ID: "32be1278-8a91-4bc4-a1d4-0b44d1ff0b21", Company: "Same employer", Position: "Coordinator", EmploymentPeriod: "2019-2021", SkillsAcquired: []string{"Scheduling"}}
	second := domain.ExperienceDetail{ID: "d3cbeb51-a3ce-4b79-82a6-e9723e671623", Company: "Same employer", Position: "Supervisor", EmploymentPeriod: "2021-2024", SkillsAcquired: []string{"Scheduling"}}
	profile := domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{first, second}, Certifications: []domain.Certification{
		{ID: "90772867-0b3f-4f3d-b8ea-5fae7ad11060", Name: "Safety Certificate", Issuer: "Regional Board"},
		{ID: "475c34e1-d5c3-4f17-bc01-2691106d325c", Name: "Safety Certificate", Issuer: "Regional Board"},
	}}
	before, err := Build("candidate", profile, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	profile.ExperienceDetails = []domain.ExperienceDetail{second, first}
	profile.Certifications[0], profile.Certifications[1] = profile.Certifications[1], profile.Certifications[0]
	after, err := Build("candidate", profile, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)

	identityMap := func(p Projection) map[string]string {
		out := map[string]string{}
		for _, fact := range p.Facts {
			for _, evidence := range fact.Evidence {
				if evidence.Source == "profile" {
					out[fact.ID] = strings.Join([]string{evidence.RecordID, evidence.RecordRevision, evidence.RecordPath, digest(fact.Value)}, "|")
				}
			}
		}
		return out
	}
	assert.Equal(t, identityMap(before), identityMap(after))
	assert.ElementsMatch(t, before.Links, after.Links)
	assert.Equal(t, first.ID, scalar(after, "profile", "/experience_details/1/position").Evidence[0].RecordID)
}

func TestLegacyAndDuplicateRecordsReceiveStableOwnerScopedIDs(t *testing.T) {
	profile := domain.ResumeProfile{Certifications: []domain.Certification{
		{Name: "Safety Certificate", Issuer: "Regional Board"},
		{Name: "Safety Certificate", Issuer: "Regional Board"},
	}}
	EnsureRecordIDs("candidate-1", &profile)
	first, second := profile.Certifications[0].ID, profile.Certifications[1].ID
	require.NotEmpty(t, first)
	require.NotEmpty(t, second)
	require.NotEqual(t, first, second)
	EnsureRecordIDs("candidate-1", &profile)
	assert.Equal(t, first, profile.Certifications[0].ID)
	assert.Equal(t, second, profile.Certifications[1].ID)
	other := domain.ResumeProfile{Certifications: []domain.Certification{
		{Name: "Safety Certificate", Issuer: "Regional Board"},
		{Name: "Safety Certificate", Issuer: "Regional Board"},
	}}
	EnsureRecordIDs("candidate-2", &other)
	assert.NotEqual(t, first, other.Certifications[0].ID)

	duplicateID := "32be1278-8a91-4bc4-a1d4-0b44d1ff0b21"
	corrupt := domain.ResumeProfile{Certifications: []domain.Certification{
		{ID: duplicateID, Name: "Qualification A"},
		{ID: duplicateID, Name: "Qualification B"},
	}}
	EnsureRecordIDs("candidate-1", &corrupt)
	byName := map[string]string{
		corrupt.Certifications[0].Name: corrupt.Certifications[0].ID,
		corrupt.Certifications[1].Name: corrupt.Certifications[1].ID,
	}
	corrupt.Certifications[0], corrupt.Certifications[1] = corrupt.Certifications[1], corrupt.Certifications[0]
	EnsureRecordIDs("candidate-1", &corrupt)
	assert.Equal(t, byName, map[string]string{
		corrupt.Certifications[0].Name: corrupt.Certifications[0].ID,
		corrupt.Certifications[1].Name: corrupt.Certifications[1].ID,
	})

	legacy := domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{Company: "Example"}}}
	_, err := Build("candidate-1", legacy, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	assert.Empty(t, legacy.ExperienceDetails[0].ID, "projection building must not mutate source profiles")
}

func TestRecordRevisionTracksEditsWithoutChangingRecordIdentity(t *testing.T) {
	profile := domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{
		ID: "32be1278-8a91-4bc4-a1d4-0b44d1ff0b21", Company: "Acme", Position: "Coordinator",
	}}}
	before, err := Build("candidate", profile, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	profile.ExperienceDetails[0].Position = "Supervisor"
	after, err := Build("candidate", profile, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	oldPosition := scalar(before, "profile", "/experience_details/0/position")
	newPosition := scalar(after, "profile", "/experience_details/0/position")
	assert.Equal(t, oldPosition.ID, newPosition.ID)
	assert.Equal(t, oldPosition.Evidence[0].RecordID, newPosition.Evidence[0].RecordID)
	assert.NotEqual(t, oldPosition.Evidence[0].RecordRevision, newPosition.Evidence[0].RecordRevision)
	assert.NotEqual(t, oldPosition.Evidence[0].Revision, newPosition.Evidence[0].Revision)
}
