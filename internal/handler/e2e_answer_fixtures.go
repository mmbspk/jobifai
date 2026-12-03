package handler

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/domain"
)

// SeedAnswerReview exposes a fixed original-control fixture only in E2E mode.
// It creates a pending encounter, never a candidate confirmation or submission.
func (h *E2EFixtureHandlers) SeedAnswerReview(w http.ResponseWriter, r *http.Request) {
	if !e2eFixturesEnabled() {
		notFound(w, "not found")
		return
	}
	recorder, ok := h.svc.ApplicationAnswers.(interface {
		RecordEncounter(context.Context, string, domain.ApplicationAnswerEncounter) (string, error)
	})
	if !ok {
		writeJSON(w, 503, map[string]string{"message": "answer fixtures unavailable"})
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	view, err := h.svc.ApplicationAnswers.Get(r.Context(), userID)
	if err != nil {
		answerError(w, err)
		return
	}
	id, err := recorder.RecordEncounter(r.Context(), userID, domain.ApplicationAnswerEncounter{ID: uuid.NewString(), FieldSignature: "e2e-id-facial-consent", Question: "Do you consent to government-issued ID and facial verification for hiring?", Status: "required", Employer: "Fixture Employer", Country: "Australia", Platform: "seek", JobID: "e2e-consent-job", ProfileRevision: view.ProfileRevision, Field: &domain.ApplicationAnswerField{Version: 1, Type: "select", Options: []string{"Yes, I consent", "No, I do not consent"}, OptionValues: []string{"opaque-allow", "opaque-decline"}, Required: true}, Reason: "Isolated qualification fixture", Source: "e2e"})
	if err != nil {
		answerError(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"review_id": id})
}
