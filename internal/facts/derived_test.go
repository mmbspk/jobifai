package facts

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
)

func TestPeriodFormatsAndSafeBounds(t *testing.T) {
	for _, tc := range []struct {
		text     string
		min, max int
	}{
		{"Jan 2020 – Mar 2023", 3, 3},
		{"January 2020 - March 2023", 3, 3},
		{"June 2020 – July 2023", 3, 3},
		{"Sept 2019 – Sep 2022", 3, 3},
		{"01/2020 - 03/2023", 3, 3},
		{"2020-01 - 2023-03", 3, 3},
		{"2019 – 2022", 2, 4},
		{"2019-2022", 2, 4},
		{"Mar 2021 to Present", 5, 5},
	} {
		lo, hi, known, _, ok := CompletedYears([]string{tc.text}, testDay)
		require.True(t, ok, tc.text)
		require.True(t, known, tc.text)
		assert.Equal(t, tc.min, lo, tc.text)
		assert.Equal(t, tc.max, hi, tc.text)
	}
	for _, bad := range []string{"", "sometime", "Smarch 2020 – 2022", "Junk 2020 – 2022", "Janu 2020 – 2022", "2023 – 2020", "13/2020 - 2021"} {
		_, err := ParsePeriod(bad, testDay)
		assert.Error(t, err, bad)
	}
	_, err := ParsePeriod("2020 – Present", testDay.AddDate(-100, 0, 0).Truncate(0).AddDate(0, 0, 0))
	assert.Error(t, err, "an ongoing period cannot end before it starts")
}

func TestOverlappingRolesCountOnceAndUnreadableRolesLeaveMaximumUnknown(t *testing.T) {
	lo, hi, known, _, ok := CompletedYears([]string{"Jan 2018 – Dec 2020", "Jan 2019 – Dec 2021"}, testDay)
	require.True(t, ok)
	assert.True(t, known)
	assert.Equal(t, 4, lo)
	assert.Equal(t, 4, hi, "2018 to 2021 is four years, not six")
	lo, _, known, _, ok = CompletedYears([]string{"Jan 2018 – Dec 2020", "a while"}, testDay)
	require.True(t, ok)
	assert.Equal(t, 3, lo)
	assert.False(t, known, "an unreadable role could add more time")
}

func TestDerivedSkillDurationsFollowListedRoles(t *testing.T) {
	profile := domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{Company: "A", EmploymentPeriod: "Jan 2018 – Dec 2020", SkillsAcquired: []string{"Payroll", "Rostering"}},
		{Company: "B", EmploymentPeriod: "Jan 2021 – Present", SkillsAcquired: []string{" payroll "}},
	}, Projects: []domain.Project{{Name: "Volunteer", Technologies: []string{"Fundraising"}}}}
	p, err := Build("candidate", profile, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	payroll := scalar(p, "derived", "/derived/skill_duration/payroll")
	require.Equal(t, answerkit.Number, payroll.Value.Kind, "names are normalized and month precision is exact")
	assert.Equal(t, 8.0, *payroll.Value.Numeric)
	assert.Equal(t, "years", payroll.Value.Unit)
	assert.Equal(t, "2026-12-10", payroll.ValidUntil, "an ongoing role holds for today only")
	assert.Len(t, payroll.Dependencies, 4)
	rostering := scalar(p, "derived", "/derived/skill_duration/rostering")
	assert.Equal(t, 3.0, *rostering.Value.Numeric, "a skill counts only for roles that list it")
	assert.Empty(t, rostering.ValidUntil)
	career := scalar(p, "derived", "/derived/experience_duration")
	assert.Equal(t, 8.0, *career.Value.Numeric)
	assert.Empty(t, scalar(p, "derived", "/derived/skill_duration/fundraising").ID)

	req := answerkit.Requirement{Concept: "skill.duration", Kind: "fact", Qualifiers: map[string]string{"skill": "Payroll"}}
	got := answerkit.Render("candidate", payroll, req, answerkit.ControlSpec{Kind: answerkit.NumberControl, Unit: "years"}, testDay)
	require.Equal(t, answerkit.Supported, got.Outcome, "skill qualifiers match case-insensitively")
	assert.Equal(t, "8", got.Text)
	assert.Equal(t, answerkit.MissingFact, answerkit.Render("candidate", payroll, req, answerkit.ControlSpec{Kind: answerkit.NumberControl, Unit: "years"}, testDay.AddDate(0, 0, 1)).Outcome, "tomorrow the ongoing value must be rebuilt")
}

func TestUndatedOnlyRolesGiveNoDuration(t *testing.T) {
	p, err := Build("candidate", domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{Company: "A", SkillsAcquired: []string{"Payroll"}}}}, domain.WorkPreferences{}, nil, testDay)
	require.NoError(t, err)
	assert.Empty(t, scalar(p, "derived", "/derived/skill_duration/payroll").ID)
	assert.Empty(t, scalar(p, "derived", "/derived/experience_duration").ID)
}
