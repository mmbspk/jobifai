package historymatch

import (
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"testing"
)

func TestMultipleAnchorsPreservePromotionsAndDegrees(t *testing.T) {
	p := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{Company: "Clinic", Position: "Nurse", EmploymentPeriod: "2019 - 2022", Location: "Brisbane"},
		{Company: "Clinic", Position: "Manager", EmploymentPeriod: "2022 - 2025", Location: "Perth"},
	}, EducationDetails: []domain.EducationDetail{
		{Institution: "North", EducationLevel: "BSc", YearOfCompletion: "2017", Location: "Darwin"},
		{Institution: "North", EducationLevel: "MSc", YearOfCompletion: "2019", Location: "Sydney"},
	}}
	for _, tc := range []struct {
		row   Row
		value string
	}{
		{Row{Employer: "Clinic", Title: "Manager", Field: "location"}, "Perth"},
		{Row{Employer: "Clinic", Title: "Nurse", Field: "location"}, "Brisbane"},
		{Row{School: "North", Degree: "MSc", Field: "location"}, "Sydney"},
		{Row{School: "North", End: "2017", Field: "degree"}, "BSc"},
		{Row{School: "North", Field: "degree"}, ""},
		{Row{Employer: "Clinic", Title: "Manager", Start: "2019", Field: "location"}, ""},
		{Row{Employer: "Clinic", Title: "Manager", Start: "2022/23", Field: "location"}, ""},
		{Row{Employer: "Clinic", Title: "Manager", Field: "country"}, ""},
		{Row{School: "North", Degree: "MSc", Employer: "Clinic", Field: "location"}, ""},
	} {
		m, ok := Match(p, tc.row)
		require.Equal(t, tc.value != "", ok, "%+v", tc.row)
		require.Equal(t, tc.value, m.Value)
	}
	p.ExperienceDetails = append(p.ExperienceDetails, p.ExperienceDetails[0])
	_, ok := Match(p, Row{Employer: "Clinic", Title: "Nurse", Field: "location"})
	require.False(t, ok)
}
