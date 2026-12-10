package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/questions"
)

// AdminQuestionMeaningHandlers review the shared question catalog.
type AdminQuestionMeaningHandlers struct{ svc *Services }

func NewAdminQuestionMeaningHandlers(svc *Services) *AdminQuestionMeaningHandlers {
	return &AdminQuestionMeaningHandlers{svc}
}

func (h *AdminQuestionMeaningHandlers) available(w http.ResponseWriter) bool {
	if h.svc.QuestionCatalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "The question catalog is unavailable"})
		return false
	}
	return true
}

func catalogHTTPError(w http.ResponseWriter, err error) {
	if errors.Is(err, questions.ErrUnknownMeaning) {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Question meaning not found"})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "Could not update the question catalog"})
}

func (h *AdminQuestionMeaningHandlers) List(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	state := r.URL.Query().Get("state")
	switch state {
	case "", questions.StateCandidate, questions.StateVerified, questions.StateDisputed, questions.StateRetired:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Invalid meaning state"})
		return
	}
	entries, err := h.svc.QuestionCatalog.List(r.Context(), state, 100)
	if err != nil {
		catalogHTTPError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"meanings": entries})
}

func (h *AdminQuestionMeaningHandlers) Events(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	events, err := h.svc.QuestionCatalog.Events(r.Context(), 50)
	if err != nil {
		catalogHTTPError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (h *AdminQuestionMeaningHandlers) Retire(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil || strings.TrimSpace(body.Reason) == "" || len(body.Reason) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Give a short reason for retiring this meaning"})
		return
	}
	if err := h.svc.QuestionCatalog.Retire(r.Context(), chi.URLParam(r, "signature"), auth.UserIDFromCtx(r.Context()), body.Reason); err != nil {
		catalogHTTPError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Meaning retired"})
}

func (h *AdminQuestionMeaningHandlers) Reset(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	if err := h.svc.QuestionCatalog.Reset(r.Context(), chi.URLParam(r, "signature"), auth.UserIDFromCtx(r.Context())); err != nil {
		catalogHTTPError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Meaning reset for fresh confirmation"})
}
