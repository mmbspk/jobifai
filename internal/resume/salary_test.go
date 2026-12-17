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

func TestSalaryResearcher_SuggestSalaryBuildsPromptFromJobContext(t *testing.T) {
	response := "```json\n" + `{"range":"80,000 - 100,000","currency":"AUD","pay_period":"year","reasoning":"Estimated for the role.","confidence":"low"}` + "\n```"
	srv := mockLLMServer(t, response)
	t.Cleanup(srv.Close)

	got, err := resume.NewSalaryResearcher(newTestClient(t, srv)).SuggestSalary(context.Background(), "Job URL: https://example.com/job/1", "Australia", "Senior level")
	require.NoError(t, err)
	assert.Equal(t, "80,000 - 100,000", got.Range)

	input, err := json.Marshal(map[string]string{"job_context": "Job URL: https://example.com/job/1", "market": "Australia", "instructions": "Senior level"})
	require.NoError(t, err)
	messages, err := resume.ProviderMessages(domain.TaskSalaryResearch, input)
	require.NoError(t, err)
	assert.Contains(t, messages[0].Content, "https://example.com/job/1")
	assert.Contains(t, messages[0].Content, "What salary range would be appropriate")
}

func TestSalaryResearcher_RejectsMalformedResponse(t *testing.T) {
	srv := mockLLMServer(t, "not json")
	t.Cleanup(srv.Close)

	_, err := resume.NewSalaryResearcher(newTestClient(t, srv)).SuggestSalary(context.Background(), "Role", "", "")
	require.ErrorContains(t, err, "parse response")
}
