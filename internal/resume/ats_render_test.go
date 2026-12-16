package resume

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestNewResumeRendererUsesSingleReadingOrder(t *testing.T) {
	p := &domain.ResumeProfile{
		Skills:              []string{"Project planning"},
		PersonalInformation: domain.PersonalInformation{Country: "Australia"},
		ExperienceDetails:   []domain.ExperienceDetail{{Position: "Coordinator", Company: "Harbor Co", Location: "Sydney, Australia", EmploymentPeriod: "2021 to 2024"}},
		EducationDetails:    []domain.EducationDetail{{EducationLevel: "Bachelor of Arts", FieldOfStudy: "History", Institution: "City University", Location: "Melbourne, Australia", YearOfCompletion: "2020"}},
	}
	labels := DefaultSectionLabels()
	newHTML, err := renderResumeHTMLVersion(p, `.two-column { display: grid; grid-template-columns: 1fr 1fr; }`, labels, PDFRendererVersion)
	require.NoError(t, err)
	require.Contains(t, newHTML, "<h2>Skills</h2>")
	require.Contains(t, newHTML, ".two-column { display: block; }")
	require.Less(t, strings.Index(newHTML, "display: grid"), strings.Index(newHTML, ".two-column { display: block; }"))
	for _, want := range []string{"Location: Australia", "Employer: Harbor Co", "Location: Sydney, Australia", "Dates: 2021 to 2024", "Institution: City University", "Location: Melbourne, Australia", "Completion: 2020"} {
		require.Contains(t, newHTML, want)
	}

	oldHTML, err := renderResumeHTMLVersion(p, `.two-column { display: grid; }`, labels, PreviousPDFRendererVersion)
	require.NoError(t, err)
	require.NotContains(t, oldHTML, ".two-column { display: block; }")
	require.NotContains(t, oldHTML, "Employer: Harbor Co")
}

func TestTailoredHistoryCannotDropLocationsOrEducation(t *testing.T) {
	source := &domain.ResumeProfile{
		ExperienceDetails: []domain.ExperienceDetail{{Position: "Coordinator", Company: "Harbor Co", Location: "Sydney, Australia", EmploymentPeriod: "2021 to 2024"}},
		EducationDetails:  []domain.EducationDetail{{EducationLevel: "Bachelor of Arts", Institution: "City University", Location: "Melbourne, Australia", FieldOfStudy: "History", YearOfCompletion: "2020"}},
	}
	tailored := *source
	tailored.ExperienceDetails = append([]domain.ExperienceDetail(nil), source.ExperienceDetails...)
	tailored.EducationDetails = append([]domain.EducationDetail(nil), source.EducationDetails...)
	require.NoError(t, validateTailoredHistory(source, &tailored))
	tailored.ExperienceDetails[0].Location = ""
	require.ErrorContains(t, validateTailoredHistory(source, &tailored), "work history facts changed")
	tailored.ExperienceDetails[0].Location = source.ExperienceDetails[0].Location
	tailored.EducationDetails[0].Location = ""
	require.ErrorContains(t, validateTailoredHistory(source, &tailored), "education facts changed")
}
