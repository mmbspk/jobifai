package resume_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/resume"
)

func TestSalaryResearcher_SuggestSalaryBuildsContextualPrompt(t *testing.T) {
	response := `{"currency":"AUD","pay_period":"year","posted_range":"Not stated in the supplied posting","company_comparison":"Evidence insufficient","market_range":"A$80,000-A$100,000","reasoning":"An estimate for Melbourne.","confidence":"low"}`
	srv := mockLLMServer(t, response)
	t.Cleanup(srv.Close)

	researcher := resume.NewSalaryResearcher(newTestClient(t, srv))
	got, err := researcher.SuggestSalary(context.Background(), "Store Manager role", "Melbourne, Australia", "Australia", "Senior level")
	require.NoError(t, err)
	assert.Equal(t, "A$80,000-A$100,000", got.MarketRange)

	input, err := json.Marshal(map[string]string{
		"job_context": "Store Manager role", "location": "Melbourne, Australia",
		"market": "Australia", "instructions": "Senior level",
	})
	require.NoError(t, err)
	messages, err := resume.ProviderMessages(domain.TaskSalaryResearch, input)
	require.NoError(t, err)
	assert.Contains(t, messages[0].Content, "Melbourne, Australia")
	assert.Contains(t, messages[0].Content, "do not claim to have performed a live web search")
}

func TestSalaryResearcher_RejectsMalformedResponse(t *testing.T) {
	srv := mockLLMServer(t, "not json")
	t.Cleanup(srv.Close)

	_, err := resume.NewSalaryResearcher(newTestClient(t, srv)).SuggestSalary(context.Background(), "Role", "", "", "")
	require.ErrorContains(t, err, "parse response")
}
