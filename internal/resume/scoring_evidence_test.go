package resume_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/resume"
)

func TestLateLicenceKeepsExpiryAndStableTies(t *testing.T) {
	p := &domain.ResumeProfile{}
	for i := 0; i < 500; i++ {
		p.Certifications = append(p.Certifications, domain.Certification{Name: fmt.Sprintf("Other %d", i)})
	}
	p.Certifications = append(p.Certifications, domain.Certification{Name: "Electrical licence", Date: "Expired 2020", ID: "private"}, domain.Certification{Name: "Electrical licence", Date: "Valid through 2030"})
	t.Setenv("JOBIFAI_SCORING_EVIDENCE", "legacy")
	require.Empty(t, resume.ForScoringJob(p, "Electrical licence").Certifications)
	t.Setenv("JOBIFAI_SCORING_EVIDENCE", "")
	got := resume.ForScoringJob(p, "Electrical licence").Certifications
	require.Len(t, got, 10)
	require.Equal(t, "Expired 2020", got[0].Date)
	require.Empty(t, got[0].ID)
	require.Equal(t, "Valid through 2030", got[1].Date)
	require.Equal(t, "Other 7", got[9].Name)
	require.Equal(t, "Other 0", p.Certifications[0].Name)
}

func TestLatePortfolioAndResearchEvidence(t *testing.T) {
	p := &domain.ResumeProfile{}
	for i := 0; i < 12; i++ {
		label := fmt.Sprintf("Design %d", i)
		p.Projects = append(p.Projects, domain.Project{Name: label})
		p.Publications = append(p.Publications, domain.Publication{Title: label})
	}
	p.Projects[11].Name = "Clinical design audit"
	p.Publications[11].Title = "Clinical design study"
	out := resume.ForScoringJob(p, "clinical design audit study")
	require.Len(t, out.Projects, 5)
	require.Len(t, out.Publications, 3)
	require.Equal(t, "Design 0", out.Projects[0].Name)
	require.Equal(t, "Clinical design audit", out.Projects[4].Name)
	require.Equal(t, "Clinical design study", out.Publications[2].Title)
	require.Equal(t, "Design 4", p.Projects[4].Name)
	require.Len(t, resume.ForScoringJob(p, "").Projects, 3)
}

func careerProfile() *domain.ResumeProfile {
	return &domain.ResumeProfile{
		ExperienceDetails: []domain.ExperienceDetail{
			{Position: "Retail Assistant", Company: "Shop A", EmploymentPeriod: "2023 - Present", KeyResponsibilities: []string{"Served customers daily at the register"}},
			{Position: "Barista", Company: "Cafe B", EmploymentPeriod: "2021 - 2023", KeyResponsibilities: []string{"Prepared coffee orders during peak hours"}},
			{Position: "Driver", Company: "Freight C", EmploymentPeriod: "2019 - 2021", KeyResponsibilities: []string{"Delivered parcels across the metropolitan region"}},
			{Position: "Registered Nurse", Company: "City Hospital", EmploymentPeriod: "2010 - 2018",
				KeyResponsibilities: []string{"Administered medication to ward patients", "Led infection control audits across wards", "Trained graduate nurses"}},
		},
		Certifications: []domain.Certification{{Name: "Nursing registration", Issuer: "Nursing Board", Date: "2010"}},
		Languages:      []domain.Language{{Language: "Spanish", Proficiency: "Fluent"}},
		Projects:       []domain.Project{{Name: "Community vaccination drive", Description: "Organised vaccination clinics"}, {Name: "Garden club", Description: "Weekend hobby"}},
	}
}

func scoringJSON(t *testing.T, p *domain.ResumeProfile, job string) string {
	t.Helper()
	out := resume.ForScoringJob(p, job)
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	return string(raw)
}

func TestForScoringJob_KeepsOlderRelevantRoleDespiteUnrelatedRecentWork(t *testing.T) {
	got := scoringJSON(t, careerProfile(), "Registered nurse needed for medication administration and infection control on a hospital ward, running vaccination clinics")
	assert.Contains(t, got, "Administered medication", "older relevant role bullets survive")
	assert.Contains(t, got, "Nursing registration", "older qualification survives")
	assert.Contains(t, got, "Community vaccination drive", "relevant project survives")
	assert.NotContains(t, got, "Garden club", "unrelated project is dropped")
	assert.Contains(t, got, "Spanish", "languages are evidence")
}

func TestForScoringJob_UnrelatedOlderRoleIsHeaderOnly(t *testing.T) {
	got := scoringJSON(t, careerProfile(), "Forklift operator for warehouse dispatch")
	assert.Contains(t, got, "City Hospital", "older role stays visible for tenure")
	assert.NotContains(t, got, "Administered medication")
}

func TestForScoringJob_ShortAcronymsMatchButShortWordsDoNot(t *testing.T) {
	p := careerProfile()
	p.ExperienceDetails[3].KeyResponsibilities = []string{"Prepared CPA filings", "Ran the old ward"}
	got := scoringJSON(t, p, "Needs CPA licence")
	assert.Contains(t, got, "Prepared CPA filings", "an upper-case short term links the older role")
	got = scoringJSON(t, p, "Needs the old fox")
	assert.NotContains(t, got, "Prepared CPA filings", "lower-case short words are not evidence")
}

func TestForScoringJob_TransferableSkillFromOlderRole(t *testing.T) {
	p := careerProfile()
	p.ExperienceDetails[3].SkillsAcquired = []string{"patient communication", "scheduling"}
	got := scoringJSON(t, p, "Customer-facing communication and patient liaison")
	assert.Contains(t, got, "patient communication")
}

func TestForScoringJob_PrioritizesRequiredLanguageBeyondDefaultLimit(t *testing.T) {
	p := &domain.ResumeProfile{}
	for i := 0; i < 8; i++ {
		p.Languages = append(p.Languages, domain.Language{Language: fmt.Sprintf("Language %d", i), Proficiency: "Basic"})
	}
	p.Languages = append(p.Languages, domain.Language{Language: "Spanish", Proficiency: "Fluent"})

	out := resume.ForScoringJob(p, "Fluent Spanish required")
	require.Len(t, out.Languages, 8)
	require.Equal(t, "Spanish", out.Languages[7].Language)
	require.Equal(t, "Fluent", out.Languages[7].Proficiency)
}

func TestForScoringJob_StaysBoundedForVeryLongProfiles(t *testing.T) {
	p := &domain.ResumeProfile{}
	for i := 0; i < 60; i++ {
		bullets := make([]string, 10)
		for j := range bullets {
			bullets[j] = fmt.Sprintf("nursing duty %d %s", j, strings.Repeat("ward ", 60))
		}
		p.ExperienceDetails = append(p.ExperienceDetails, domain.ExperienceDetail{Position: "Nurse", Company: fmt.Sprintf("Hospital %d", i), KeyResponsibilities: bullets})
		p.Certifications = append(p.Certifications, domain.Certification{Name: fmt.Sprintf("Cert %d", i)})
	}
	out := resume.ForScoringJob(p, "nursing ward duty")
	assert.LessOrEqual(t, len(out.ExperienceDetails), 12)
	assert.LessOrEqual(t, len(out.Certifications), 10)
	bullets := 0
	for _, r := range out.ExperienceDetails {
		for _, b := range r.KeyResponsibilities {
			bullets += len(b)
		}
	}
	assert.LessOrEqual(t, bullets, 4000, "bullet text is budgeted")
}

func TestForScoringJob_LegacySwitchRestoresRecentRoleCutoff(t *testing.T) {
	t.Setenv("JOBIFAI_SCORING_EVIDENCE", "legacy")
	out := resume.ForScoringJob(careerProfile(), "nurse")
	assert.Len(t, out.ExperienceDetails, 3)
	assert.Empty(t, out.Certifications)
}

func TestForScoringJob_NoProviderInputOrIDs(t *testing.T) {
	p := careerProfile()
	p.ExperienceDetails[0].ID = "internal-id"
	p.PersonalInformation = domain.PersonalInformation{Email: "x@example.com"}
	got := scoringJSON(t, p, "retail")
	assert.NotContains(t, got, "internal-id")
	assert.NotContains(t, got, "x@example.com")
}
