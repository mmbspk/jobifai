package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/questions"
)

// The route, never a request field, selects the independent review role.
func (h *ApplicationAnswerHandlers) Training(review bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor := auth.UserIDFromCtx(r.Context())
		store := questions.Store{DB: h.svc.DB}
		if r.Method == http.MethodGet {
			items, err := store.TrainingChoices(r.Context(), actor, review)
			if err != nil {
				answerError(w, err)
				return
			}
			writeJSON(w, 200, items)
			return
		}
		var request struct {
			ID      string `json:"id"`
			Purpose string `json:"purpose"`
			Action  string `json:"action"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || len(request.ID) != 64 || request.Purpose != questions.TrainingPurpose {
			writeJSON(w, 400, map[string]string{"message": "Choose a valid training record and purpose."})
			return
		}
		err := store.DecideTraining(r.Context(), actor, request.ID, request.Action, review)
		if errors.Is(err, questions.ErrTrainingConflict) {
			writeJSON(w, 409, map[string]string{"message": "This record is no longer available for that action."})
			return
		}
		if err != nil {
			answerError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
