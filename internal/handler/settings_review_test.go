package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/handler"
)

// The answers service feeds confirmed statements into the review as context.
var _ handler.ConfirmedAnswersReader = (*applicationanswers.Service)(nil)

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

func TestSettings_ResumeReviewStaleLocationCannotTargetAnotherPeriod(t *testing.T) {
	svc, _ := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "review-period@example.com", "password123")
	const base = "/api/settings/resume"
	p := domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{Company: "Same", Position: "Teacher", EmploymentPeriod: "Jan 2020 - Dec 2021"}}}
	save := func() { require.Equal(t, 200, authPost(t, router, base, token, p).Code) }
	save()
	require.NoError(t, json.NewDecoder(authGet(t, router, base, token).Body).Decode(&p))
	type entry struct {
		ID     string
		Record string `json:"record_id"`
	}
	type result struct{ Prompts, Resolved []entry }
	read := func() result {
		var r result
		require.NoError(t, json.NewDecoder(authGet(t, router, base+"/review", token).Body).Decode(&r))
		return r
	}
	id := read().Prompts[0].ID
	path := base + "/review/" + id
	require.Equal(t, 200, authPut(t, router, path, token, map[string]string{"status": "answered", "text": "Perth"}).Code)
	require.NotEmpty(t, read().Resolved[0].Record)
	p.ExperienceDetails[0].EmploymentPeriod = "Jan 2023 - Dec 2024"
	save()
	got := read()
	require.Len(t, got.Resolved, 1)
	require.Empty(t, got.Resolved[0].Record)
	require.Equal(t, id, got.Resolved[0].ID)
	require.Equal(t, 204, authDelete(t, router, path, token).Code)
	require.Len(t, read().Prompts, 1)
}

func TestSettings_ResumeReviewResponsesPersistAndWithdraw(t *testing.T) {
	svc, _ := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "review-respond@example.com", "password123")
	profile := domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{
		Position: "Teacher", Company: "School", Location: "Perth", EmploymentPeriod: "Jan 2020 - Dec 2021",
		KeyResponsibilities: []string{"Taught classes"},
	}}}
	require.Equal(t, http.StatusOK, authPost(t, router, "/api/settings/resume", token, profile).Code)

	type item struct {
		ID       string `json:"id"`
		Response *struct {
			Status string `json:"status"`
			Text   string `json:"text"`
		} `json:"response"`
	}
	type body struct {
		Prompts  []item `json:"prompts"`
		Resolved []item `json:"resolved"`
	}
	read := func() body {
		response := authGet(t, router, "/api/settings/resume/review", token)
		require.Equal(t, http.StatusOK, response.Code)
		var b body
		require.NoError(t, json.NewDecoder(response.Body).Decode(&b))
		return b
	}
	first := read()
	require.Len(t, first.Prompts, 1)
	id := first.Prompts[0].ID
	path := "/api/settings/resume/review/" + id

	require.Equal(t, http.StatusBadRequest, authPut(t, router, path, token, map[string]string{"status": "answered", "answer_kind": "bogus", "text": "x"}).Code)
	require.Equal(t, http.StatusBadRequest, authPut(t, router, path, token, map[string]string{"status": "skipped", "text": "x"}).Code)
	require.Equal(t, http.StatusNotFound, authPut(t, router, "/api/settings/resume/review/pr_missing", token, map[string]string{"status": "skipped"}).Code)

	require.Equal(t, http.StatusOK, authPut(t, router, path, token, map[string]string{"status": "answered", "answer_kind": "qualitative", "text": "Raised attendance"}).Code)
	after := read()
	require.Empty(t, after.Prompts, "a confirmed prompt is not asked again")
	require.Len(t, after.Resolved, 1)
	require.Equal(t, "Raised attendance", after.Resolved[0].Response.Text)

	var updated domain.ResumeProfile
	require.NoError(t, json.NewDecoder(authGet(t, router, "/api/settings/resume", token).Body).Decode(&updated))
	updated.ExperienceDetails[0].KeyResponsibilities = append(updated.ExperienceDetails[0].KeyResponsibilities, "Taught  classes")
	require.Equal(t, http.StatusOK, authPost(t, router, "/api/settings/resume", token, updated).Code)
	afterEquivalent := read()
	require.Empty(t, afterEquivalent.Prompts, "an equivalent prompt added after confirmation is deduplicated")
	require.Len(t, afterEquivalent.Resolved, 1)

	require.Equal(t, http.StatusOK, authPut(t, router, path, token, map[string]string{"status": "unknown"}).Code)
	require.Equal(t, "unknown", read().Resolved[0].Response.Status)

	require.Equal(t, http.StatusNoContent, authDelete(t, router, path, token).Code)
	back := read()
	require.Len(t, back.Prompts, 1)
	require.Empty(t, back.Resolved)

	var saved domain.ResumeProfile
	require.NoError(t, json.NewDecoder(authGet(t, router, "/api/settings/resume", token).Body).Decode(&saved))
	require.Equal(t, updated.WithoutRecordIDs(), saved.WithoutRecordIDs(), "review responses do not change the updated profile")
}
