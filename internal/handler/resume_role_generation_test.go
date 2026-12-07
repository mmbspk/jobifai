package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/handler"
	"github.com/user/jobifai/internal/quota"
)

type roleGenerationTailor struct {
	countingTailor
	instructions string
	failure      error
	started      chan struct{}
	release      chan struct{}
}

func (s *roleGenerationTailor) TailorProfile(ctx context.Context, p *domain.ResumeProfile, instructions string) (*domain.ResumeProfile, error) {
	s.tailorCalls.Add(1)
	s.instructions = instructions
	if s.started != nil {
		close(s.started)
		select {
		case <-s.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if s.failure != nil {
		return nil, s.failure
	}
	copy := *p
	copy.Summary = "Role wording: " + instructions
	return &copy, nil
}
func (s *roleGenerationTailor) WriteCoverLetter(_ context.Context, _ *domain.ResumeProfile, instructions, _ string) (string, error) {
	s.coverCalls.Add(1)
	s.instructions = instructions
	if s.failure != nil {
		return "", s.failure
	}
	return "Dear hiring team, I bring relevant experience for this role.", nil
}
func newRoleGenerationFixture(t *testing.T) (http.Handler, *handler.Services, string, *roleGenerationTailor, *countingRenderer, *countingResourceStub) {
	t.Helper()
	svc, _ := newTestServices(t)
	wireDocumentService(t, svc)
	renderer, tailor, biller := &countingRenderer{}, &roleGenerationTailor{}, newCountingResourceStub()
	svc.Renderer, svc.Documents.Renderer, svc.Resource = renderer, renderer, biller
	svc.LLMFactory = func(string) (handler.ResumeExtractor, handler.ResumeTailor) { return nil, tailor }
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "role-generate@example.test", "password123")
	saveResumeProfile(t, router, token, sampleResumeProfile())
	p := rolePreferences(t, router, token)
	p.TargetRoles = []domain.TargetRole{{ID: "pm", Title: "Product Manager"}, {ID: "ba", Title: "Business Analyst"}}
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, p).Code)
	return router, svc, token, tailor, renderer, biller
}

func TestGenerateRole_ExactInstructionsVersionsAndIndependentAttachment(t *testing.T) {
	for _, kind := range []string{"resume", "cover_letter"} {
		t.Run(kind, func(t *testing.T) {
			router, _, token, tailor, renderer, biller := newRoleGenerationFixture(t)
			fields := map[string]string{"kind": kind, "target_role_id": "pm", "prompt_hint": "Use my final edited instructions"}
			first := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "once", fields)
			require.Equal(t, 200, first.Code, first.Body.String())
			require.Equal(t, "Use my final edited instructions", tailor.instructions)
			id := first.Header().Get("X-Jobifai-Document-Version")
			require.NotEmpty(t, id)
			// Retries return the very same immutable version without AI/render work.
			retry := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "once", fields)
			require.Equal(t, 200, retry.Code, retry.Body.String())
			require.Equal(t, id, retry.Header().Get("X-Jobifai-Document-Version"))
			require.Equal(t, first.Body.Bytes(), retry.Body.Bytes())
			require.Equal(t, int32(1), tailor.tailorCalls.Load()+tailor.coverCalls.Load())
			require.Equal(t, int32(1), renderer.resumeCalls.Load()+renderer.coverCalls.Load())
			require.Equal(t, int32(1), biller.recordN.Load())
			p := rolePreferences(t, router, token)
			require.Empty(t, p.TargetRoles[0].ResumeVersionID)
			require.Empty(t, p.TargetRoles[0].CoverVersionID)
			attach := map[string]string{"kind": kind, "content_version_id": id, "expected_version_id": ""}
			for i := 0; i < 2; i++ {
				require.Equal(t, 200, authPut(t, router, "/api/settings/preferences/roles/pm/documents", token, attach).Code, "attachment retry must be idempotent")
			}
			p = rolePreferences(t, router, token)
			if kind == "resume" {
				require.Equal(t, id, p.TargetRoles[0].ResumeVersionID)
				require.Empty(t, p.TargetRoles[0].CoverVersionID)
			} else {
				require.Equal(t, id, p.TargetRoles[0].CoverVersionID)
				require.Empty(t, p.TargetRoles[0].ResumeVersionID)
			}
			profile := authGet(t, router, "/api/settings/resume", token)
			require.NotContains(t, profile.Body.String(), "Role wording")
			list := authGet(t, router, "/api/documents", token)
			var library documents.ListResponse
			require.NoError(t, json.Unmarshal(list.Body.Bytes(), &library))
			require.Empty(t, library.Defaults.ResumeVersionID)
			require.Empty(t, library.Defaults.CoverLetterVersionID)
		})
	}
}

func TestGenerateRole_ValidationFailureNeverFallsBack(t *testing.T) {
	for _, tc := range []struct {
		name, role, prompt, key string
		failure                 error
		want                    int
	}{
		{name: "removed role", role: "removed", key: "removed", want: 404},
		{name: "missing key", role: "pm", want: 400},
		{name: "overlong key", role: "pm", key: strings.Repeat("k", 129), want: 400},
		{name: "AI failure", role: "pm", key: "failure", failure: errors.New("rewriting failed"), want: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router, _, token, tailor, renderer, biller := newRoleGenerationFixture(t)
			tailor.failure = tc.failure
			w := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, tc.key, map[string]string{"kind": "resume", "target_role_id": tc.role, "prompt_hint": tc.prompt})
			require.Equal(t, tc.want, w.Code, w.Body.String())
			require.Empty(t, w.Header().Get("X-Jobifai-Document-Version"))
			require.Zero(t, renderer.resumeCalls.Load())
			require.Zero(t, biller.recordN.Load())
			require.Empty(t, rolePreferences(t, router, token).TargetRoles[0].ResumeVersionID)
		})
	}
}

func TestGenerateRole_EmptyInstructionsAndChangedKey(t *testing.T) {
	router, _, token, tailor, _, _ := newRoleGenerationFixture(t)
	fields := map[string]string{"kind": "resume", "target_role_id": "pm"}
	first := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "empty", fields)
	require.Equal(t, 200, first.Code, first.Body.String())
	require.Empty(t, tailor.instructions, "removed wording must not be reinserted")
	fields["prompt_hint"] = "changed"
	conflict := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "empty", fields)
	require.Equal(t, 409, conflict.Code)
	require.Equal(t, int32(1), tailor.tailorCalls.Load())
	fields["job_url"] = "https://example.test/job"
	bad := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "other", fields)
	require.Equal(t, 400, bad.Code)
}

func TestGenerateRole_ConcurrentClaimAndDeletedRoleKeepsSavedVersion(t *testing.T) {
	router, _, token, tailor, _, _ := newRoleGenerationFixture(t)
	tailor.started, tailor.release = make(chan struct{}), make(chan struct{})
	result := make(chan *httptest.ResponseRecorder, 1)
	fields := map[string]string{"kind": "resume", "target_role_id": "pm", "prompt_hint": "role instructions"}
	go func() {
		result <- authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "concurrent", fields)
	}()
	<-tailor.started
	retry := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "concurrent", fields)
	require.Equal(t, 409, retry.Code)
	p := rolePreferences(t, router, token)
	p.TargetRoles = p.TargetRoles[1:]
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, p).Code)
	close(tailor.release)
	w := <-result
	require.Equal(t, 200, w.Code, w.Body.String())
	id := w.Header().Get("X-Jobifai-Document-Version")
	require.Equal(t, 404, authPut(t, router, "/api/settings/preferences/roles/pm/documents", token, map[string]string{"kind": "resume", "content_version_id": id, "expected_version_id": ""}).Code)
	require.Equal(t, 200, authGet(t, router, "/api/documents/versions/"+id, token).Code)
	require.Equal(t, int32(1), tailor.tailorCalls.Load())
}

func TestGenerateRole_RenderRetryUsesSavedContentWithoutAI(t *testing.T) {
	router, svc, token, tailor, renderer, biller := newRoleGenerationFixture(t)
	svc.Documents.Renderer = failedGenerationRenderer{}
	fields := map[string]string{"kind": "resume", "target_role_id": "pm", "prompt_hint": "final role wording"}
	failed := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "retry-render", fields)
	require.Equal(t, 500, failed.Code)
	id := failed.Header().Get("X-Jobifai-Document-Version")
	require.NotEmpty(t, id)
	fields["recover_version_id"] = id
	svc.Documents.Renderer = renderer
	recovered := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "retry-render", fields)
	require.Equal(t, 200, recovered.Code, recovered.Body.String())
	require.Equal(t, id, recovered.Header().Get("X-Jobifai-Document-Version"))
	require.Equal(t, int32(1), tailor.tailorCalls.Load())
	require.Equal(t, int32(1), biller.recordN.Load())
}

func TestGenerateRole_PreviewRecoveryCannotRestartAIWithMissingMapping(t *testing.T) {
	router, svc, token, tailor, renderer, biller := newRoleGenerationFixture(t)
	fields := map[string]string{"kind": "resume", "target_role_id": "pm", "prompt_hint": "final wording"}
	w := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "lost-mapping", fields)
	require.Equal(t, 200, w.Code, w.Body.String())
	fields["recover_version_id"] = w.Header().Get("X-Jobifai-Document-Version")
	_, err := svc.DB.Exec("UPDATE role_document_generation_requests SET version_id='' WHERE user_id=? AND request_key='lost-mapping'", userIDFromToken(t, router, token))
	require.NoError(t, err)
	recovery := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "lost-mapping", fields)
	require.Equal(t, 409, recovery.Code, recovery.Body.String())
	require.Contains(t, recovery.Body.String(), "generation_recovery_unavailable")
	fields["recover_version_id"] = " "
	invalidRecovery := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "lost-mapping", fields)
	require.Equal(t, 409, invalidRecovery.Code)
	require.Equal(t, int32(1), tailor.tailorCalls.Load())
	require.Equal(t, int32(1), renderer.resumeCalls.Load())
	require.Equal(t, int32(1), biller.recordN.Load())
	require.Equal(t, 200, authGet(t, router, "/api/documents/versions/"+w.Header().Get("X-Jobifai-Document-Version"), token).Code)
}

func TestGenerateRole_NewerChoiceAndOwnershipRemainProtected(t *testing.T) {
	router, _, token, _, _, _ := newRoleGenerationFixture(t)
	w := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "choice", map[string]string{"kind": "resume", "target_role_id": "pm"})
	require.Equal(t, 200, w.Code)
	id := w.Header().Get("X-Jobifai-Document-Version")
	upload := roleUpload(t, router, token, "pm", "resume", "chosen.txt", "A newer explicitly chosen document.", "")
	require.Equal(t, 201, upload.Code, upload.Body.String())
	attach := map[string]string{"kind": "resume", "content_version_id": id, "expected_version_id": ""}
	require.Equal(t, 409, authPut(t, router, "/api/settings/preferences/roles/pm/documents", token, attach).Code)
	require.NotEqual(t, id, rolePreferences(t, router, token).TargetRoles[0].ResumeVersionID)
	other := registerAndLogin(t, router, "other-role-gen@example.test", "password123")
	p := rolePreferences(t, router, other)
	p.TargetRoles = []domain.TargetRole{{ID: "pm", Title: "Product Manager"}}
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", other, p).Code)
	require.Equal(t, 404, authPut(t, router, "/api/settings/preferences/roles/pm/documents", other, attach).Code)
	require.Equal(t, 200, authGet(t, router, "/api/documents/versions/"+id, token).Code)
}

func TestGenerateRole_MissingConfirmedProfileDoesNotUseAI(t *testing.T) {
	router, svc, token, tailor, renderer, biller := newRoleGenerationFixture(t)
	_, err := svc.DB.Exec("DELETE FROM settings WHERE user_id=? AND key='resume_profile'", userIDFromToken(t, router, token))
	require.NoError(t, err)
	w := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "no-profile", map[string]string{"kind": "resume", "target_role_id": "pm"})
	require.Equal(t, 422, w.Code)
	require.Zero(t, tailor.tailorCalls.Load())
	require.Zero(t, renderer.resumeCalls.Load())
	require.Zero(t, biller.recordN.Load())
}

type blockedRoleResource struct{ *countingResourceStub }

func (blockedRoleResource) BeforeRender(context.Context, string) error { return quota.ErrExceeded }

func TestGenerateRole_QuotaAndMissingAIConfigurationLeaveSlotsUntouched(t *testing.T) {
	for _, blocked := range []bool{true, false} {
		router, svc, token, tailor, renderer, biller := newRoleGenerationFixture(t)
		want := 422
		if blocked {
			svc.Resource = blockedRoleResource{biller}
			want = 402
		} else {
			svc.LLMFactory = nil
		}
		w := authPostMultipartWithIdempotencyKey(t, router, "/api/resume/generate-role", token, "blocked", map[string]string{"kind": "resume", "target_role_id": "pm"})
		require.Equal(t, want, w.Code, w.Body.String())
		require.Zero(t, tailor.tailorCalls.Load())
		require.Zero(t, renderer.resumeCalls.Load())
		require.Zero(t, biller.recordN.Load())
		require.Empty(t, rolePreferences(t, router, token).TargetRoles[0].ResumeVersionID)
	}
}
