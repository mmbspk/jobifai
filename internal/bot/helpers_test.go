package bot

// White-box tests for pure helper functions that don't require a browser.
// Uses package bot (not bot_test) to access unexported functions.

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/quota"
)

// ── deduplicateTitle ─────────────────────────────────────────────────────────

func TestDeduplicateTitle(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"no newline", "Senior Analyst", "Senior Analyst"},
		{"duplicated lines", "Senior Analyst\nSenior Analyst", "Senior Analyst"},
		{"different lines", "Senior Analyst\nJunior Analyst", "Senior Analyst\nJunior Analyst"},
		{"empty", "", ""},
		{"leading space", "  Manager\n  Manager", "Manager"},
		{"three lines no duplicate", "a\nb\nc", "a\nb\nc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, deduplicateTitle(tc.input))
		})
	}
}

// ── parseEmploymentYears ──────────────────────────────────────────────────────

func TestParseEmploymentYears(t *testing.T) {
	currentYear := time.Now().Year()
	cases := []struct {
		name      string
		period    string
		wantStart int
		wantEnd   int
	}{
		{"empty", "", 0, 0},
		{"full range", "Jan 2019 - Mar 2023", 2019, 2023},
		{"present", "2020 - Present", 2020, currentYear},
		{"current", "2018 - current", 2018, currentYear},
		{"now", "2017 - now", 2017, currentYear},
		{"single year only", "2021", 2021, 2021},
		{"single year present", "2021 - present", 2021, currentYear},
		{"year range no month", "2015 - 2019", 2015, 2019},
		{"no years in string", "Not applicable", 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start, end := parseEmploymentYears(tc.period, currentYear)
			assert.Equal(t, tc.wantStart, start, "start year")
			assert.Equal(t, tc.wantEnd, end, "end year")
		})
	}
}

// ── totalExperienceYears ──────────────────────────────────────────────────────

func TestTotalExperienceYears(t *testing.T) {
	currentYear := time.Now().Year()

	t.Run("nil profile", func(t *testing.T) {
		assert.Equal(t, 0, totalExperienceYears(nil))
	})

	t.Run("two non-overlapping roles", func(t *testing.T) {
		p := &domain.ResumeProfile{
			ExperienceDetails: []domain.ExperienceDetail{
				{EmploymentPeriod: "2015 - 2018"}, // 3 years
				{EmploymentPeriod: "2019 - 2022"}, // 3 years
			},
		}
		assert.Equal(t, 6, totalExperienceYears(p))
	})

	t.Run("one role to present", func(t *testing.T) {
		p := &domain.ResumeProfile{
			ExperienceDetails: []domain.ExperienceDetail{
				{EmploymentPeriod: "2020 - Present"},
			},
		}
		want := currentYear - 2020
		assert.Equal(t, want, totalExperienceYears(p))
	})

	t.Run("empty experience", func(t *testing.T) {
		p := &domain.ResumeProfile{}
		assert.Equal(t, 0, totalExperienceYears(p))
	})
}

// ── extractFirstNumber ────────────────────────────────────────────────────────

func TestExtractFirstNumber(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"14 years", "14"},
		{"3.5 years experience", "3.5"},
		{"No number here", "0"}, // no digit → "0" (safe default for numeric form fields)
		{"42", "42"},
		{"365", "0"},
		{"Microsoft Dynamics 365", "0"},
		{"about 7 to 10 years", "7"},
		{"", "0"}, // empty → "0"
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			assert.Equal(t, tc.want, extractFirstNumber(tc.input))
		})
	}
}

func TestSanitizeNumericFieldAnswer(t *testing.T) {
	q := "How many years of work experience do you have with Microsoft Dynamics 365?"
	assert.Equal(t, "0", sanitizeNumericFieldAnswer("365", q))
	assert.Equal(t, "0", sanitizeNumericFieldAnswer("Microsoft Dynamics 365", q))
	assert.Equal(t, "9", sanitizeNumericFieldAnswer("9 years", q))
	assert.Equal(t, "14", sanitizeNumericFieldAnswer("14", "How many years with Microsoft SQL Server?"))
}

func TestSanitizePhoneAnswer(t *testing.T) {
	assert.Equal(t, "0412345678", sanitizePhoneAnswer("0412 345 678"))
	assert.Equal(t, "0412345678", sanitizePhoneAnswer("My mobile phone number is 0412 345 678"))
	assert.Equal(t, "+61412345678", sanitizePhoneAnswer("+61 412 345 678"))
}

func TestProfileContactAnswer(t *testing.T) {
	pi := domain.PersonalInformation{
		Name:    "Jane",
		Surname: "Doe",
		Email:   "jane.doe@example.com",
		Phone:   "0412 345 678",
		City:    "Sydney",
		Country: "Australia",
		Address: "Sydney, NSW",
	}
	assert.Equal(t, "0412345678", profileContactAnswer("Mobile phone number", "tel", &pi))
	assert.Equal(t, "jane.doe@example.com", profileContactAnswer("Email address", "email", &pi))
	assert.Equal(t, "Jane", profileContactAnswer("First name", "text", &pi))
	assert.Equal(t, "Doe", profileContactAnswer("Last name", "text", &pi))
	assert.Equal(t, "Sydney", profileContactAnswer("Location (city)", "text", &pi))
	assert.Equal(t, "Sydney", profileContactAnswer("City", "text", &pi))
	assert.Equal(t, "Australia", profileContactAnswer("Country", "text", &pi))
	assert.Equal(t, "Sydney, Australia", profileContactAnswer("Current location", "text", &pi), "an address cannot replace the declared city and country")
	assert.Equal(t, "", profileContactAnswer("How many years of experience with mobile apps?", "text", &pi))
}

// ── containsAny ───────────────────────────────────────────────────────────────

func TestContainsAny(t *testing.T) {
	assert.True(t, containsAny("hello world", "world", "foo"))
	assert.True(t, containsAny("hello world", "hello"))
	assert.False(t, containsAny("hello world", "xyz", "abc"))
	assert.False(t, containsAny("hello" /* no subs */))
}

// ── pickFormOption ────────────────────────────────────────────────────────────

func TestPickFormOption(t *testing.T) {
	options := []string{"Yes, I require sponsorship", "No sponsorship needed", "Not sure"}

	assert.Equal(t, "No sponsorship needed", pickFormOption(options, "No sponsorship"))
	assert.Equal(t, "Yes, I require sponsorship", pickFormOption(options, "require sponsorship"))
	// Missing or ambiguous matches do not guess the first option.
	assert.Empty(t, pickFormOption(options, "nomatch"))
	assert.Empty(t, pickFormOption(options, "sponsorship"))
	// nil options → needle is returned as-is
	assert.Equal(t, "anything", pickFormOption(nil, "anything"))
}

// ── isSeekLoginPage ───────────────────────────────────────────────────────────

func TestIsSeekLoginPage(t *testing.T) {
	assert.True(t, isSeekLoginPage("https://www.seek.com.au/login"))
	assert.True(t, isSeekLoginPage("https://www.seek.com.au/oauth/authorize"))
	assert.True(t, isSeekLoginPage("https://id.seek.com/sign-in"))
	assert.False(t, isSeekLoginPage("https://au.seek.com/jobs?keywords=analyst"))
	assert.False(t, isSeekLoginPage(""))
}

func TestSeekDetailPageExternalApply(t *testing.T) {
	assert.True(t, seekDetailPageExternalApply(`<a href="https://jobs.smartrecruiters.com/oneclick-ui/company/AFCA">Apply</a>`))
	assert.True(t, seekDetailPageExternalApply(`<script src="https://boards.greenhouse.io/embed.js"></script>`))
	assert.False(t, seekDetailPageExternalApply(`<button data-automation="job-detail-apply">Quick Apply</button>`))
}

func TestSeekApplyBlockedReason(t *testing.T) {
	assert.Contains(t, seekApplyBlockedReasonFromURL("https://geo.captcha-delivery.com/captcha/"), "captcha")
	assert.Contains(t, seekApplyBlockedReasonFromURL("https://jobs.smartrecruiters.com/oneclick-ui/company/AFCA/publication/abc"), "SmartRecruiters")

	html, err := os.ReadFile("../../debug_seek_upload_stepup_no_form.html")
	if err == nil {
		reason := seekApplyBlockedReasonFromHTML(string(html))
		assert.Contains(t, reason, "SmartRecruiters")
		assert.Contains(t, reason, "captcha")
	}

	assert.False(t, isSeekSessionExpiredError(fmt.Errorf("seek apply blocked: SmartRecruiters captcha")))
	assert.True(t, isSeekSessionExpiredError(fmt.Errorf("seek session expired — Quick Apply redirected to login")))
	assert.True(t, isSeekApplyBlockedError(fmt.Errorf("seek apply blocked: external site")))
}

func TestSkipReasonBelongsInTopMatches(t *testing.T) {
	assert.True(t, skipReasonBelongsInTopMatches("seek apply: seek apply blocked: SmartRecruiters captcha"))
	assert.True(t, skipReasonBelongsInTopMatches("quick apply: bot-protection captcha blocked"))
	assert.True(t, skipReasonBelongsInTopMatches("quick apply: external application"))
	assert.True(t, skipReasonBelongsInTopMatches("easy apply: failed: application was not confirmed on the job page (only Easy/Quick Apply is supported)"))
	assert.False(t, skipReasonBelongsInTopMatches("seek apply: required screening questions could not be filled"))
	assert.False(t, skipReasonBelongsInTopMatches("score 4 < 6"))
	assert.False(t, skipReasonBelongsInTopMatches("quick apply: navigate apply href: navigation failed: net::ERR_NAME_NOT_RESOLVED"))
}

// ── isBlacklisted / isSeekJobBlacklisted ─────────────────────────────────────

func newBotWithPrefs(prefs domain.WorkPreferences) *Bot {
	return &Bot{
		cfg:    Config{Preferences: prefs},
		stopCh: make(chan struct{}),
	}
}

func TestIsBlacklisted_Company(t *testing.T) {
	prefs := domain.WorkPreferences{
		CompanyBlacklist: []string{"BadCorp", "Evil Inc"},
	}
	b := newBotWithPrefs(prefs)

	assert.True(t, b.isBlacklisted(linkedInJob{Company: "BadCorp", Title: "Manager"}))
	assert.True(t, b.isBlacklisted(linkedInJob{Company: "badcorp", Title: "Manager"}), "case-insensitive")
	assert.True(t, b.isBlacklisted(linkedInJob{Company: "The Evil Inc Holdings", Title: "Director"}), "substring match")
	assert.False(t, b.isBlacklisted(linkedInJob{Company: "GoodCorp", Title: "Manager"}))
}

func TestIsBlacklisted_Title(t *testing.T) {
	prefs := domain.WorkPreferences{
		TitleBlacklist: []string{"intern", "trainee"},
	}
	b := newBotWithPrefs(prefs)

	assert.True(t, b.isBlacklisted(linkedInJob{Company: "Acme", Title: "Software Intern"}))
	assert.True(t, b.isBlacklisted(linkedInJob{Company: "Acme", Title: "TRAINEE Analyst"}), "case-insensitive")
	assert.False(t, b.isBlacklisted(linkedInJob{Company: "Acme", Title: "Senior Analyst"}))
}

func TestIsBlacklisted_Empty(t *testing.T) {
	b := newBotWithPrefs(domain.WorkPreferences{})
	assert.False(t, b.isBlacklisted(linkedInJob{Company: "AnyCompany", Title: "Any Role"}))
}

func TestIsBlacklisted_Location(t *testing.T) {
	prefs := domain.WorkPreferences{
		LocationBlacklist: []string{"India", "Perth"},
	}
	b := newBotWithPrefs(prefs)

	assert.True(t, b.isBlacklisted(linkedInJob{Company: "Acme", Title: "Dev", Location: "Remote - India"}))
	assert.True(t, b.isBlacklisted(linkedInJob{Company: "Acme", Title: "Dev", Location: "Perth WA"}))
	assert.False(t, b.isBlacklisted(linkedInJob{Company: "Acme", Title: "Dev", Location: "Melbourne VIC"}))
}

func TestIsSeekJobBlacklisted(t *testing.T) {
	prefs := domain.WorkPreferences{
		CompanyBlacklist: []string{"ToxicCo"},
		TitleBlacklist:   []string{"unpaid"},
	}
	b := newBotWithPrefs(prefs)

	assert.True(t, b.isSeekJobBlacklisted(seekJob{Company: "ToxicCo", Title: "Analyst"}))
	assert.True(t, b.isSeekJobBlacklisted(seekJob{Company: "Good", Title: "Unpaid Research Assistant"}))
	assert.False(t, b.isSeekJobBlacklisted(seekJob{Company: "GoodCo", Title: "Senior Analyst"}))

	bLoc := newBotWithPrefs(domain.WorkPreferences{LocationBlacklist: []string{"Perth"}})
	assert.True(t, bLoc.isSeekJobBlacklisted(seekJob{Company: "GoodCo", Title: "Analyst", Location: "Perth WA"}))
	assert.False(t, bLoc.isSeekJobBlacklisted(seekJob{Company: "GoodCo", Title: "Analyst", Location: "Sydney NSW"}))
}

// ── unmarshalHalalVerdict ─────────────────────────────────────────────────────

func TestUnmarshalHalalVerdict(t *testing.T) {
	t.Run("nil on empty", func(t *testing.T) {
		assert.Nil(t, unmarshalHalalVerdict(nil))
		assert.Nil(t, unmarshalHalalVerdict([]byte("")))
	})

	t.Run("valid verdict", func(t *testing.T) {
		raw := []byte(`{"verdict":"HALAL","confidence":"HIGH","summary":"All good","reasons":["no interest"]}`)
		v := unmarshalHalalVerdict(raw)
		assert.NotNil(t, v)
		assert.Equal(t, "HALAL", v.Verdict)
		assert.Equal(t, "HIGH", v.Confidence)
		assert.Equal(t, []string{"no interest"}, v.Reasons)
	})

	t.Run("nil on invalid JSON", func(t *testing.T) {
		assert.Nil(t, unmarshalHalalVerdict([]byte("not json")))
	})
}

// ── seekLocationPath ─────────────────────────────────────────────────────────

func TestSeekLocationPath(t *testing.T) {
	// Known slug
	path := seekLocationPath("Sydney")
	assert.Contains(t, path, "/jobs/in-")
	assert.NotEmpty(t, path)

	// Unknown location → path-escaped fallback
	custom := seekLocationPath("Wollongong")
	assert.Equal(t, "/jobs/in-Wollongong", custom)

	// Empty → base path
	assert.Equal(t, "/jobs", seekLocationPath(""))
	assert.Equal(t, "/jobs", seekLocationPath("All Australia"))

	assert.Contains(t, seekLocationPath("All Melbourne VIC"), "Melbourne")
}

func TestPickBestLocationOption(t *testing.T) {
	opts := []string{"South Australia SA", "All Melbourne VIC", "Melbourne VIC"}
	assert.Equal(t, "All Melbourne VIC", pickBestLocationOption("All Melbourne VIC", opts))
	assert.Equal(t, "All Melbourne VIC", pickBestLocationOption("Melbourne", opts))
	assert.Equal(t, "", pickBestLocationOption("Melbourne", []string{"South Australia SA", "Perth WA"}))
	assert.Equal(t, "Adelaide SA", pickBestLocationOption("Adelaide", []string{"Adelaide SA", "South Australia SA"}))
}

func TestScoreLocationMatch(t *testing.T) {
	assert.Greater(t, scoreLocationMatch("All Melbourne VIC", "All Melbourne VIC"), scoreLocationMatch("All Melbourne VIC", "South Australia SA"))
	assert.Equal(t, 0, scoreLocationMatch("Melbourne", "South Australia SA"))
}

func TestSeekWhereCanonical(t *testing.T) {
	assert.Equal(t, "All Melbourne VIC", domain.FormatSearchLocation("All Melbourne VIC", domain.PlatformSeek))
	assert.Equal(t, "All Adelaide SA", domain.FormatSearchLocation("All Adelaide SA", domain.PlatformSeek))
	assert.Equal(t, "All Sydney NSW", domain.FormatSearchLocation("Sydney NSW", domain.PlatformSeek))
	where, ok := domain.SeekSearchLocation("Melbourne, Victoria, Australia")
	assert.True(t, ok)
	assert.Equal(t, "All Melbourne VIC", where)
}

func TestIsJobifaiQuotaExceeded(t *testing.T) {
	assert.False(t, isJobifaiQuotaExceeded(nil))
	assert.True(t, isJobifaiQuotaExceeded(quota.ErrExceeded))
	assert.True(t, isJobifaiQuotaExceeded(&quota.ExceededError{Code: "trial_exhausted", Scope: "trial"}))
	assert.True(t, isJobifaiQuotaExceeded(fmt.Errorf("scorer: llm: %w", quota.ErrExceeded)))
	assert.False(t, isJobifaiQuotaExceeded(fmt.Errorf("openai quota exceeded")))
	assert.False(t, isJobifaiQuotaExceeded(fmt.Errorf("connection refused")))
}

func TestLlmAbortReason_JobifaiVsProviderQuota(t *testing.T) {
	jobifai := llmAbortReason(fmt.Errorf("scorer: llm: %w", quota.ErrExceeded))
	assert.Contains(t, jobifai, "Settings → Plan")
	assert.NotContains(t, jobifai, "provider")

	provider := llmAbortReason(fmt.Errorf("llm http 429: rate limit"))
	assert.Contains(t, provider, "provider")
	assert.NotContains(t, provider, "Settings → Plan")
}

func TestResolveFormFieldAnswer_QuotaBlocksFallback(t *testing.T) {
	qErr := fmt.Errorf("form question: %w", quota.ErrExceeded)
	ans, err := resolveFormFieldAnswer("", qErr, "first option")
	assert.Error(t, err)
	assert.True(t, isJobifaiQuotaExceeded(err))
	assert.Empty(t, ans)
}

func TestShouldAdvanceApplyForm_BlocksOnJobifaiQuota(t *testing.T) {
	assert.True(t, shouldAdvanceApplyForm(nil))
	assert.False(t, shouldAdvanceApplyForm(fmt.Errorf("form: %w", quota.ErrExceeded)))
	assert.False(t, shouldAdvanceApplyForm(fmt.Errorf("form question: llm http 429: rate limit")))
}

// ── linkedInJobPath ───────────────────────────────────────────────────────────

func TestLinkedInJobPath(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"https://www.linkedin.com/jobs/view/123456789", "/jobs/view/123456789"},
		{"https://www.linkedin.com/jobs/view/123456789/", "/jobs/view/123456789"},
		{"https://www.linkedin.com/jobs/view/123456789?refId=abc&openSDUIApplyFlow=true", "/jobs/view/123456789"},
		{"https://www.linkedin.com/jobs/view/123456789/apply?foo=bar", "/jobs/view/123456789"},
		{"https://www.linkedin.com/jobs/view/coordinator-at-company-123456789", "/jobs/view/123456789"},
		{"https://www.linkedin.com/jobs/view/coordinator-at-company-123456789/apply", "/jobs/view/123456789"},
		{"https://www.linkedin.com/jobs/view/no-numeric-id", ""},
		{"https://www.linkedin.com/jobs/view/-123456789", ""},
		{"https://www.linkedin.com/jobs/collections/recommended/?currentJobId=999", ""},
		{"https://www.seek.com.au/job/12345", ""},
		{"not-a-url", ""},
		{"", ""},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			assert.Equal(t, tc.want, linkedInJobPath(tc.input))
		})
	}
}
