package documents

import (
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"testing"
)

func TestReadinessDistinguishesRepairedLocationsFromMissingFields(t *testing.T) {
	saved := domain.ResumeProfile{
		ExperienceDetails: []domain.ExperienceDetail{{Company: "Clinic", Position: "Nurse", EmploymentPeriod: "2022 - 2023"}},
		EducationDetails:  []domain.EducationDetail{{Institution: "College", EducationLevel: "BA", YearOfCompletion: "2021"}},
	}
	live := saved.Clone()
	live.ExperienceDetails[0].ID = "job"
	live.ExperienceDetails[0].Location = "Private City"
	live.EducationDetails[0].ID = "degree"
	live.EducationDetails[0].Location = "Private City"
	var report ReadinessReport
	report.history(&saved, &live)
	require.Len(t, report.Findings, 2)
	for _, f := range report.Findings {
		require.Contains(t, f.Action, "already includes")
		require.NotContains(t, f.Action, "Private City")
		require.False(t, f.Blocking)
	}
	require.Empty(t, saved.ExperienceDetails[0].Location)
	require.Empty(t, saved.EducationDetails[0].Location)
	live.ExperienceDetails = append(live.ExperienceDetails, live.ExperienceDetails[0])
	live.EducationDetails[0].Location = " "
	var ambiguous ReadinessReport
	ambiguous.history(&saved, &live)
	for _, f := range ambiguous.Findings {
		require.NotContains(t, f.Action, "already includes")
	}
}

func TestReadinessAssociatesOnlyUniqueHistory(t *testing.T) {
	r := domain.ExperienceDetail{Position: "Nurse", Company: "Clinic", EmploymentPeriod: "2020 - 2021", KeyResponsibilities: []string{"Assisted patients", " Assisted  patients "}}
	e := domain.EducationDetail{Institution: "Uni", EducationLevel: "Degree", YearOfCompletion: "2021"}
	saved := domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{r}, EducationDetails: []domain.EducationDetail{e}}
	current := saved.Clone()
	current.ExperienceDetails[0].ID = "work"
	current.EducationDetails[0].ID = "edu"
	var report ReadinessReport
	report.history(&saved, &current)
	require.Equal(t, 6, report.Present)
	require.Equal(t, 8, report.Total)
	require.Len(t, report.Findings, 3)
	require.Equal(t, "work", report.Findings[0].Record)
	require.Equal(t, "duplicate", report.Findings[1].Group)
	require.Equal(t, "edu", report.Findings[2].Record)
	current.ExperienceDetails = append(current.ExperienceDetails, r)
	var next ReadinessReport
	next.history(&saved, &current)
	require.Empty(t, next.Findings[0].Record)
	require.Empty(t, saved.ExperienceDetails[0].ID)
}
