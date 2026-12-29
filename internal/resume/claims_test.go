package resume

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/user/jobifai/internal/domain"
)

func TestEmployerPrefixDoesNotPoolNarrativeEvidence(t *testing.T) {
	p := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{Company: "North", EmploymentPeriod: "2011 - 2014", KeyResponsibilities: []string{"Reduced delays by 45%"}},
		{Company: "North Clinic", EmploymentPeriod: "2018 - 2020", KeyResponsibilities: []string{"Reduced delays by 12%"}},
		{Company: "North Clinic", EmploymentPeriod: "2021 - 2023", KeyResponsibilities: []string{"Reduced delays by 19%"}},
	}}
	g := p.Clone()
	g.Summary = "At North Clinic, I reduced delays by 45% in 2011."
	for _, findings := range [][]Finding{ClaimFindings(p, &g, ""), LetterFindings(p, g.Summary, "")} {
		assert.Contains(t, codes(findings, SeverityBlocking), "misattributed_metric")
		assert.Contains(t, codes(findings, SeverityBlocking), "misattributed_date")
	}
	assert.NoError(t, BlockingError(LetterFindings(p, "At North Clinic, I reduced delays by 12% in 2018. At North Clinic, I reduced delays by 19% in 2021.", "")))
}

func TestNamedEmployerClauses(t *testing.T) {
	p := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{Company: "North", EmploymentPeriod: "2011 - 2014", KeyResponsibilities: []string{"Reduced delays by 45%"}},
		{Company: "North Clinic", EmploymentPeriod: "2021 - 2023", KeyResponsibilities: []string{"Reduced delays by 19%"}},
	}}
	for _, tc := range []struct {
		text    string
		swapped bool
	}{
		{"At North Clinic, I reduced delays by 45% in 2011 and at North, I reduced delays by 19% in 2021.", true},
		{"At North Clinic, I reduced delays by 19% in 2021 and at North, I reduced delays by 45% in 2011.", false},
		{"I reduced delays by 45% in 2011 at North Clinic and by 19% in 2021 at North.", true},
		{"I reduced delays by 19% in 2021 at North Clinic and by 45% in 2011 at North.", false},
		{"At North, I reduced delays by 45% in 2011 and I reduced delays by 19% in 2021 at North Clinic.", false},
		{"At North, I reduced delays by 45% in 2011, while at North Clinic I reduced delays by 19% in 2021.", false},
	} {
		g := p.Clone()
		g.Summary = tc.text
		for _, fs := range [][]Finding{ClaimFindings(p, &g, ""), LetterFindings(p, tc.text, "")} {
			if tc.swapped {
				assert.Contains(t, codes(fs, SeverityBlocking), "misattributed_metric", tc.text)
				assert.Contains(t, codes(fs, SeverityBlocking), "misattributed_date", tc.text)
			} else {
				assert.NoError(t, BlockingError(fs), tc.text)
			}
		}
	}
}

func claimSource() *domain.ResumeProfile {
	return &domain.ResumeProfile{
		Certifications: []domain.Certification{{Name: "Nursing Registration"}},
		ExperienceDetails: []domain.ExperienceDetail{
			{Position: "Nurse", Company: "City Hospital", KeyResponsibilities: []string{"Cared for ward patients", "Reduced medication errors by about 30%"}},
			{Position: "Team Lead", Company: "Clinic", KeyResponsibilities: []string{"Led a team of 8 staff"}},
		},
	}
}

func codes(fs []Finding, severity string) []string {
	var out []string
	for _, f := range fs {
		if f.Severity == severity {
			out = append(out, f.Code)
		}
	}
	return out
}

func TestExplicitEmployerMetrics(t *testing.T) {
	src := claimSource()
	gen := claimSource()
	gen.Summary = "At Clinic, reduced errors by 30%."
	assert.Error(t, BlockingError(ClaimFindings(src, gen, "")))
	assert.Error(t, BlockingError(LetterFindings(src, gen.Summary, "")))
	assert.NoError(t, BlockingError(LetterFindings(src, "At City Hospital, reduced errors by 30%. At Clinic, led 8 staff.", "")))
}

func TestClaimMetricsStayWithSourceRecord(t *testing.T) {
	src := claimSource()
	src.ExperienceDetails[1].Company = src.ExperienceDetails[0].Company
	src.Projects = []domain.Project{{Name: "A", Description: "Saved 40%"}, {Name: "B"}}
	assert.NoError(t, BlockingError(ClaimFindings(src, src, "")))
	gen := src.Clone()
	gen.ExperienceDetails[1].KeyResponsibilities = []string{"Reduced errors by 30%"}
	gen.Projects[1].Description = "Saved 40%"
	got := codes(ClaimFindings(src, &gen, ""), SeverityBlocking)
	assert.ElementsMatch(t, []string{"invented_metric", "invented_metric"}, got)
}

func TestClaimFindings_Blocking(t *testing.T) {
	gen := claimSource()
	gen.ExperienceDetails[0].KeyResponsibilities = []string{"Led the ward and cut errors by 45%", "Cared for ward patients"}
	gen.Certifications = append(gen.Certifications, domain.Certification{Name: "Advanced Surgery Licence"})
	fs := ClaimFindings(claimSource(), gen, "")
	got := codes(fs, SeverityBlocking)
	assert.ElementsMatch(t, []string{"invented_metric", "ownership_inflation", "unsupported_credential"}, got)
	assert.Error(t, BlockingError(fs))
	for _, f := range fs {
		assert.NotEmpty(t, f.Location)
	}
}

func TestClaimFindings_AcceptsSupportedAndQualitativeResults(t *testing.T) {
	gen := claimSource()
	gen.ExperienceDetails[0].KeyResponsibilities = []string{"Reduced medication errors by roughly 30%", "Improved patient satisfaction on the ward"}
	gen.ExperienceDetails[1].KeyResponsibilities = []string{"Led a team of 8 staff"}
	assert.NoError(t, BlockingError(ClaimFindings(claimSource(), gen, "")))
	// A target in the advert is not an achievement.
	gen.Summary = "Delivered 24% growth"
	assert.Error(t, BlockingError(ClaimFindings(claimSource(), gen, "service targeting 24% growth")))
}

func TestClaimFindings_EditorialIsNotBlocking(t *testing.T) {
	gen := claimSource()
	gen.ExperienceDetails[0].KeyResponsibilities = []string{"Cared for ward patients daily", "Cared for ward patients daily"}
	fs := ClaimFindings(claimSource(), gen, "ward patients and infection control")
	assert.NoError(t, BlockingError(fs))
	assert.Contains(t, codes(fs, SeverityEditorial), "repetitive_bullet")
}

func TestClaimFindings_MandatoryTermsMayRepeat(t *testing.T) {
	gen := claimSource()
	gen.ExperienceDetails[0].KeyResponsibilities = nil
	for i := 0; i < 6; i++ {
		gen.ExperienceDetails[0].KeyResponsibilities = append(gen.ExperienceDetails[0].KeyResponsibilities, "Delivered compliance reporting step "+strings.Repeat("x", i))
	}
	assert.NotContains(t, codes(ClaimFindings(claimSource(), gen, "delivered compliance reporting step required"), SeverityEditorial), "keyword_stuffing")
	assert.Contains(t, codes(ClaimFindings(claimSource(), gen, ""), SeverityEditorial), "keyword_stuffing")
}

func TestNarrativeEvidence(t *testing.T) {
	p := claimSource()
	p.ExperienceDetails = p.ExperienceDetails[:1]
	for _, text := range []string{"I earned a PMP certification.", "I hold a CPA.", "I led our team.", "I saved 75%."} {
		t.Run(text, func(t *testing.T) {
			assert.Error(t, BlockingError(LetterFindings(p, text, "PMP CPA led team saved 75%")))
			g := *p
			g.Summary = text
			assert.Error(t, BlockingError(ClaimFindings(p, &g, "PMP CPA led team saved 75%")))
		})
	}
	for _, text := range []string{"I hold a Nursing Registration.", "I worked with a team led by a nurse.", "I plan to obtain a CPA."} {
		assert.NoError(t, BlockingError(LetterFindings(p, text, "")))
	}
}

func TestRecheckNursingRegistrationAfterRevocation(t *testing.T) {
	p := &domain.ResumeProfile{Certifications: []domain.Certification{{Name: "RN"}}}
	for _, s := range []string{"I am a registered nurse.", "I hold an active RN license.", "I'm an RN."} {
		p.Certifications[0].Date = "current"
		assert.NoError(t, BlockingError(LetterFindings(p, s, "")))
		p.Certifications[0].Date = "revoked"
		g := p.Clone()
		g.Summary = s
		assert.Contains(t, codes(ClaimFindings(p, &g, ""), SeverityBlocking), "unsupported_credential")
		assert.Contains(t, codes(LetterFindings(p, s, ""), SeverityBlocking), "unsupported_credential")
	}
	for _, s := range []string{"My RN supervisor trained me.", "I plan to become a registered nurse."} {
		assert.NoError(t, BlockingError(LetterFindings(p, s, "")))
	}
}

func TestCredentialAndOwnershipBoundaries(t *testing.T) {
	p := &domain.ResumeProfile{Certifications: []domain.Certification{{Name: "First Aid"}, {Name: "RN", Date: "revoked"}}, ExperienceDetails: []domain.ExperienceDetail{{Position: "Assistant", KeyResponsibilities: []string{"Supported a team led by a physician"}}}}
	assert.NoError(t, BlockingError(ClaimFindings(p, p, "")))
	assert.NoError(t, BlockingError(LetterFindings(p, "I am certified in First Aid and support patients.", "")))
	assert.Error(t, BlockingError(LetterFindings(p, "I am certified in First Aid Management.", "")))
	assert.Error(t, BlockingError(LetterFindings(p, "I led the department.", "")))
	for _, date := range []string{"current", ""} {
		g := p.Clone()
		g.Certifications[1].Date = date
		assert.Error(t, BlockingError(ClaimFindings(p, &g, "")))
	}
	g := p.Clone()
	g.ExperienceDetails[0].KeyResponsibilities = []string{"Led the department"}
	assert.Error(t, BlockingError(ClaimFindings(p, &g, "")))
}

func TestLetterFindings(t *testing.T) {
	src := claimSource()
	assert.NoError(t, BlockingError(LetterFindings(src, "I reduced medication errors by 30% and led 8 staff.", "")))
	assert.Error(t, BlockingError(LetterFindings(src, "I saved the hospital $2 million.", "")))
}

func TestNarrativeDatesMustMatchSourceAndEmployer(t *testing.T) {
	src := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{Position: "Nurse", Company: "City Hospital", EmploymentPeriod: "2010 - 2018"},
		{Position: "Clinician", Company: "City Clinic", EmploymentPeriod: "2019 - 2021"},
		{Position: "Assistant", Company: "Clinic", EmploymentPeriod: "2022 - 2023"},
	}, EducationDetails: []domain.EducationDetail{{Institution: "College", YearOfCompletion: "2016"}},
		Presentations: []domain.Presentation{{Year: "2024", Conference: "Care Conference"}}}

	assert.NoError(t, BlockingError(LetterFindings(src, "At City Clinic, I worked from 2019 to 2021. I graduated in 2016 and presented at a conference in 2024.", "")))
	assert.NoError(t, BlockingError(LetterFindings(src, "At Clinic, I worked from 2022 to 2023.", "")))
	assert.Contains(t, codes(LetterFindings(src, "At City Clinic, I worked from 2010 to 2018.", ""), SeverityBlocking), "misattributed_date")
	assert.Contains(t, codes(LetterFindings(src, "At City Clinic, I worked in 2023.", ""), SeverityBlocking), "misattributed_date")
	assert.Contains(t, codes(LetterFindings(src, "At City Clinic, I worked in 2024.", ""), SeverityBlocking), "misattributed_date")
	assert.Contains(t, codes(LetterFindings(src, "At City Clinic, I worked in 2025.", ""), SeverityBlocking), "unsupported_date")

	generated := src.Clone()
	generated.Summary = "At City Clinic, I worked from 2010 to 2018."
	assert.Contains(t, codes(ClaimFindings(src, &generated, ""), SeverityBlocking), "misattributed_date")
	generated = src.Clone()
	generated.ExperienceDetails[1].KeyResponsibilities = []string{"At City Clinic, I worked from 2010 to 2018."}
	assert.Contains(t, codes(ClaimFindings(src, &generated, ""), SeverityBlocking), "unsupported_date")
}

func TestEmployerAttributionKeepsAbbreviationPeriodsInSentence(t *testing.T) {
	source := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{Company: "City Hospital Ltd.", EmploymentPeriod: "2020 - 2021"},
		{Company: "Other Clinic", EmploymentPeriod: "2010 - 2012", KeyResponsibilities: []string{"Served 100 patients"}},
	}}
	text := "At City Hospital Ltd. I served 100 patients in 2010."
	letterFindings := LetterFindings(source, text, "")
	assert.Contains(t, codes(letterFindings, SeverityBlocking), "misattributed_metric")
	assert.Contains(t, codes(letterFindings, SeverityBlocking), "misattributed_date")

	generated := source.Clone()
	generated.Summary = text
	claimFindings := ClaimFindings(source, &generated, "")
	assert.Contains(t, codes(claimFindings, SeverityBlocking), "misattributed_metric")
	assert.Contains(t, codes(claimFindings, SeverityBlocking), "misattributed_date")
}
