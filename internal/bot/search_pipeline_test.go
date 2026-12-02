package bot

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestCollectSearchResults_SEEKExperienceFilterBeforeCap(t *testing.T) {
	req := searchFixtureRequest("seek")
	html := searchFixtureHTML("seek", "111", "Junior Engineer", "First employer", "article")
	second := `<article role="article"><h2><a data-part="title" href="https://au.seek.com/job/222">Senior Engineer</a></h2><p data-part="employer">Second employer</p><span data-part="location">Adelaide</span><span>Easy Apply</span></article>`
	html = strings.Replace(html, "</section>", second+"</section>", 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	model := &searchFixtureModel{}
	b := New(Config{UserID: "search-preferences", RecoveryModel: model, Preferences: domain.WorkPreferences{ExperienceLevel: domain.ExperienceLevelConfig{Senior: true}}})
	jobs, err := b.collectSearchResults(t.Context(), page, req, 1, "Adelaide")
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	require.Equal(t, "222", jobs[0].ID)
	require.Equal(t, "Senior Engineer", jobs[0].Title)
}
