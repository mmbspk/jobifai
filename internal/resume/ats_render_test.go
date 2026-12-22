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
	newHTML, err := renderResumeHTML(p, `.two-column { display: grid; grid-template-columns: 1fr 1fr; }`, labels)
	require.NoError(t, err)
	require.Contains(t, newHTML, "<h2>Skills</h2>")
	require.Contains(t, newHTML, ".two-column { display: block; }")
	require.Less(t, strings.Index(newHTML, "display: grid"), strings.Index(newHTML, ".two-column { display: block; }"))
	for _, want := range []string{"Location: Australia", "Employer: Harbor Co", "Location: Sydney, Australia", "Dates: 2021 to 2024", "Institution: City University", "Location: Melbourne, Australia", "Completion: 2020"} {
		require.Contains(t, newHTML, want)
	}

}

func TestResumeSectionOrderPreservesHistoryAndOtherSections(t *testing.T) {
	p := &domain.ResumeProfile{
		Summary: "Candidate summary",
		Skills:  []string{"Planning"},
		ExperienceDetails: []domain.ExperienceDetail{
			{Position: "Current role", Company: "First employer", EmploymentPeriod: "2020 - Present"},
			{Position: "Earlier role", Company: "Second employer", EmploymentPeriod: "2015 - 2019"},
		},
		Certifications:   []domain.Certification{{Name: "Current licence"}},
		EducationDetails: []domain.EducationDetail{{Institution: "Original institution"}},
		Publications:     []domain.Publication{{Title: "Research record"}},
		Languages:        []domain.Language{{Language: "Spanish"}},
	}
	cases := []struct {
		name     string
		guidance Guidance
		want     []string
	}{
		{"early", Guidance{Stage: StageEarly}, []string{"summary", "education", "work-experience"}},
		{"regulated", Guidance{Focus: FocusRegulated}, []string{"certifications", "work-experience", "education"}},
		{"academic", Guidance{Focus: FocusAcademic}, []string{"education", "publications", "work-experience"}},
		{"career-change", Guidance{CareerChange: true}, []string{"skills-technical", "education", "work-experience"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := renderResumeHTMLWithOrder(p, "", DefaultSectionLabels(), tc.guidance.SectionPriority())
			require.NoError(t, err)
			last := -1
			for _, id := range tc.want {
				at := strings.Index(got, `id="`+id+`"`)
				require.Greater(t, at, last, id)
				last = at
			}
			for _, id := range []string{"summary", "skills-technical", "work-experience", "certifications", "education", "publications", "skills-languages"} {
				require.Equal(t, 1, strings.Count(got, `id="`+id+`"`), id)
			}
			require.Less(t, strings.Index(got, "First employer"), strings.Index(got, "Second employer"))
			require.Contains(t, got, "2015 - 2019")
		})
	}
	legacy, err := renderResumeHTML(p, "", DefaultSectionLabels())
	require.NoError(t, err)
	require.Less(t, strings.Index(legacy, `id="skills-technical"`), strings.Index(legacy, `id="work-experience"`))
	for _, priority := range [][]string{{"unknown"}, {"education", "education"}} {
		_, err := renderResumeHTMLWithOrder(p, "", DefaultSectionLabels(), priority)
		require.Error(t, err)
	}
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
