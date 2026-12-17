package bot

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsSeekHostedApplyHref(t *testing.T) {
	assert.True(t, isSeekHostedApplyHref("/job/12345678/apply"))
	assert.Equal(t, "https://www.seek.com.au/job/12345678/apply", resolveSeekHref("/job/12345678/apply"))
	assert.True(t, isSeekHostedApplyHref("https://www.seek.com.au/job/12345678/apply"))
	assert.True(t, isSeekHostedApplyHref("https://www.seek.com.au/job/12345678/application"))
	assert.False(t, isSeekHostedApplyHref("https://jobs.smartrecruiters.com/apply"))
	assert.False(t, isSeekHostedApplyHref(""))
}

func TestIsExternalApplyHref(t *testing.T) {
	assert.True(t, isExternalApplyHref("https://jobs.smartrecruiters.com/oneclick-ui/company"))
	assert.False(t, isExternalApplyHref("/job/123/apply"))
	assert.False(t, isExternalApplyHref("https://www.seek.com.au/job/123/apply"))
}

func TestIsSeekHostedApplyHref_RejectsLookalikesAndEmbeddedDestinations(t *testing.T) {
	for _, raw := range []string{"https://seek.com.attacker.test/job/12345678/apply", "https://seek.com@attacker.test/job/12345678/apply", "https://attacker.test/apply?site=seek.com", "http://www.seek.com.au/job/12345678/apply"} {
		assert.False(t, isSeekHostedApplyHref(raw), raw)
		assert.True(t, isExternalApplyHref(raw), raw)
	}
	assert.Empty(t, seekJobIDFromURL("https://au.seek.com/oauth/login?returnTo=/job/12345678/apply"))
}

func TestDetectSeekEasyApplyRequiresNativeControl(t *testing.T) {
	cases := map[string]struct {
		html string
		want bool
	}{
		"native-link":           {`<a data-automation="job-detail-apply" href="/job/123/apply">Apply</a>`, true},
		"native-button":         {`<button data-automation="job-detail-apply">Quick Apply</button>`, true},
		"external":              {`<a data-automation="job-detail-apply" href="https://employer.example/apply?ref=seek.com">Apply</a>`, false},
		"lookalike":             {`<a data-automation="job-detail-apply" href="https://seek.com.employer.example/apply">Quick Apply</a>`, false},
		"unknown-button":        {`<button data-automation="job-detail-apply">Apply</button>`, false},
		"unrelated-quick-apply": {`<p>Use Quick Apply for other jobs</p><a data-automation="job-detail-apply" href="https://employer.example/apply">Apply</a>`, false},
	}
	const prefix = "https://au.seek.com/job/123?fixture="
	br := workerFixtureBrowser(t, func(raw string) string {
		return "<html><body>" + cases[strings.TrimPrefix(raw, prefix)].html + "</body></html>"
	})
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			page := navigateAndWait(t, br, prefix+name)
			assert.Equal(t, tc.want, detectSeekEasyApply(page))
		})
	}
}
