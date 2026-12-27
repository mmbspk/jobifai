package resume

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestNoInventedMonthPrecision(t *testing.T) {
	p := claimSource()
	p.ExperienceDetails[0].EmploymentPeriod = "Jan 2020 - Jun 2022"
	p.ExperienceDetails[1].EmploymentPeriod = "2020 - 2022"
	for _, date := range []string{"January 2020", "01/2020", "2020-01", "2020"} {
		require.NoError(t, BlockingError(LetterFindings(p, "At City Hospital in "+date+", I cared for patients.", "")))
	}
	require.Error(t, BlockingError(LetterFindings(p, "At Clinic in January 2020, I cared for patients.", "")))
	for _, date := range []string{"July 2022", "2020-11", "02/2020"} {
		g := p.Clone()
		g.Summary = "Active from " + date
		require.Error(t, BlockingError(ClaimFindings(p, &g, "")))
		g.Summary = ""
		g.ExperienceDetails[0].KeyResponsibilities = []string{"Joined in " + date}
		require.Error(t, BlockingError(ClaimFindings(p, &g, "")))
	}
}

func TestRejectMutatedHistoryAndEducation(t *testing.T) {
	p := claimSource()
	p.ExperienceDetails[0].EmploymentPeriod = "2020 - 2021"
	p.ExperienceDetails[1].Company = p.ExperienceDetails[0].Company
	p.EducationDetails = []domain.EducationDetail{{Institution: "College", EducationLevel: "BA", YearOfCompletion: "2019"}, {Institution: "College", EducationLevel: "MA", YearOfCompletion: "2022"}}
	require.NoError(t, validateTailoredHistory(p, p))
	for _, change := range []func(*domain.ResumeProfile){
		func(g *domain.ResumeProfile) { g.ExperienceDetails[0].EmploymentPeriod = "2020 - 2022" },
		func(g *domain.ResumeProfile) { g.ExperienceDetails = g.ExperienceDetails[1:] },
		func(g *domain.ResumeProfile) {
			g.ExperienceDetails[0], g.ExperienceDetails[1] = g.ExperienceDetails[1], g.ExperienceDetails[0]
		},
		func(g *domain.ResumeProfile) { g.EducationDetails[0].YearOfCompletion = "2020" },
		func(g *domain.ResumeProfile) { g.EducationDetails = g.EducationDetails[1:] },
		func(g *domain.ResumeProfile) {
			g.EducationDetails[0], g.EducationDetails[1] = g.EducationDetails[1], g.EducationDetails[0]
		},
	} {
		g := p.Clone()
		change(&g)
		require.Error(t, validateTailoredHistory(p, &g))
	}
}
