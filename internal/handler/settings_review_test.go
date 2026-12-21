package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/handler"
)

func TestSettings_ResumeReviewListsGapsWithoutChangingProfile(t *testing.T) {
	svc, _ := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "review@example.com", "password123")

	type reviewBody struct {
		Prompts []struct {
			Kind     string `json:"kind"`
			RecordID string `json:"record_id"`
		} `json:"prompts"`
	}
	read := func() reviewBody {
		response := authGet(t, router, "/api/settings/resume/review", token)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body reviewBody
		require.NoError(t, json.NewDecoder(response.Body).Decode(&body))
		return body
	}
	require.Empty(t, read().Prompts)

	profile := domain.ResumeProfile{
		PersonalInformation: domain.PersonalInformation{Name: "Candidate", City: "Perth"},
		ExperienceDetails:   []domain.ExperienceDetail{{Position: "Teacher", Company: "School", EmploymentPeriod: "2019 - 2021"}},
	}
	require.Equal(t, http.StatusOK, authPost(t, router, "/api/settings/resume", token, profile).Code)
	first := read()
	kinds := map[string]bool{}
	for _, p := range first.Prompts {
		require.NotEmpty(t, p.RecordID)
		kinds[p.Kind] = true
	}
	require.True(t, kinds["missing_location"] && kinds["partial_dates"], kinds)
	require.Equal(t, first, read())

	response := authGet(t, router, "/api/settings/resume", token)
	var saved domain.ResumeProfile
	require.NoError(t, json.NewDecoder(response.Body).Decode(&saved))
	require.Equal(t, profile, saved.WithoutRecordIDs())
}
