package handler_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/handler"
	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

func TestTrainingConsentHTTP(t *testing.T) {
	for _, end := range []string{"withdraw_pending", "reject", "withdraw_approved", "delete"} {
		t.Run(end, func(t *testing.T) {
			svc, db := newTestServices(t)
			answers := applicationanswers.NewService(db, svc.Config.(*config.Store))
			svc.ApplicationAnswers = answers
			router := handler.NewRouter(svc)
			owner := registerAndLogin(t, router, "owner@fixture.test", "password123")
			other := registerAndLogin(t, router, "review@fixture.test", "password123")
			const path = "/api/settings/application-answers/training"
			const queue = "/api/admin/answer-training"
			var user, admin string
			require.NoError(t, db.QueryRow("SELECT id FROM users WHERE email='owner@fixture.test'").Scan(&user))
			require.NoError(t, db.QueryRow("SELECT id FROM users WHERE email='review@fixture.test'").Scan(&admin))
			profile := domain.ResumeProfile{Summary: "Fixture"}
			require.NoError(t, svc.Config.Set(user, "resume_profile", profile))
			id, err := answers.RecordEncounter(t.Context(), user, domain.ApplicationAnswerEncounter{ID: "original", Question: "Notice period", FieldSignature: "notice", Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&profile), Field: &domain.ApplicationAnswerField{Version: 1, Type: "text"}})
			require.NoError(t, err)
			_, err = answers.Confirm(t.Context(), user, id, domain.ApplicationAnswerConfirmation{Revision: 1, Answer: "3 months"})
			require.NoError(t, err)
			list := func(token, url string) []questions.TrainingChoice {
				response := authGet(t, router, url, token)
				require.Equal(t, 200, response.Code, response.Body.String())
				for _, secret := range []string{"3 months", "owner@fixture.test", user, "Notice period", "receipt_digest"} {
					require.NotContains(t, response.Body.String(), secret)
				}
				var choices []questions.TrainingChoice
				require.NoError(t, json.Unmarshal(response.Body.Bytes(), &choices))
				return choices
			}
			choices := list(owner, path)
			require.Len(t, choices, 1)
			require.Equal(t, "available", choices[0].State)
			require.Empty(t, list(other, path))
			require.Equal(t, 403, authGet(t, router, queue, owner).Code)
			setUserAdmin(t, db, "review@fixture.test")
			require.Empty(t, list(other, queue))
			act := func(token, url, action string, want int) {
				response := authPost(t, router, url, token, map[string]string{"purpose": questions.TrainingPurpose, "id": choices[0].ID, "action": action})
				require.Equal(t, want, response.Code, response.Body.String())
			}
			act(other, path, "consent", 409)
			act(other, queue, "approve", 409)
			act(owner, path, "consent", 204)
			act(owner, path, "consent", 409)
			act(owner, path, "approve", 409)
			require.Len(t, list(other, queue), 1)
			setUserAdmin(t, db, "owner@fixture.test")
			act(owner, queue, "approve", 409)
			export := func() knowledge.TrainingDataset {
				data, err := knowledge.ExportTraining(t.Context(), db, admin)
				require.NoError(t, err)
				return data
			}
			require.Empty(t, export().Authorized)
			switch end {
			case "withdraw_pending":
				act(owner, path, "withdraw", 204)
			case "reject":
				act(other, queue, "reject", 204)
			default:
				act(other, queue, "approve", 204)
				data := export()
				require.Len(t, data.Authorized, 1)
				if end == "delete" {
					_, err = db.Exec("DELETE FROM confirmed_application_answers WHERE user_id=?", user)
					require.NoError(t, err)
					require.Empty(t, list(owner, path))
				} else {
					act(other, path, "withdraw", 409)
					act(owner, path, "withdraw", 204)
				}
				require.False(t, data.Current(t.Context(), db, admin))
			}
			require.Empty(t, export().Authorized)
			if end != "delete" {
				require.Equal(t, 1, export().Counts.Rejected)
			}
			require.Empty(t, list(other, queue))
			act(other, queue, "approve", 409)
			act(owner, path, "consent", 409)
		})
	}
}
