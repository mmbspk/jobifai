package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/domain"
)

type ApplicationAnswerHandlers struct{ svc *Services }

func NewApplicationAnswerHandlers(svc *Services) *ApplicationAnswerHandlers {
	return &ApplicationAnswerHandlers{svc: svc}
}

func answerError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrApplicationAnswerConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"message": err.Error()})
	case errors.Is(err, domain.ErrNotFound):
		notFound(w, "answer review not found")
	case errors.Is(err, applicationanswers.ErrInvalidInput), errors.Is(err, domain.ErrInvalidAnswerField):
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "Could not complete the application answer request."})
	}
}

func (h *ApplicationAnswerHandlers) available(w http.ResponseWriter) bool {
	if h.svc.ApplicationAnswers != nil {
		return true
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "application answers unavailable"})
	return false
}

func (h *ApplicationAnswerHandlers) Get(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	out, err := h.svc.ApplicationAnswers.Get(r.Context(), auth.UserIDFromCtx(r.Context()))
	if err != nil {
		answerError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (h *ApplicationAnswerHandlers) Patch(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var request domain.ApplicationAnswersPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&request); err != nil {
		writeJSON(w, 400, map[string]string{"message": "invalid answer update"})
		return
	}
	out, err := h.svc.ApplicationAnswers.Patch(r.Context(), auth.UserIDFromCtx(r.Context()), request)
	if err != nil {
		answerError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (h *ApplicationAnswerHandlers) List(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	out, err := h.svc.ApplicationAnswers.ListReviews(r.Context(), auth.UserIDFromCtx(r.Context()), r.URL.Query().Get("cursor"), r.URL.Query().Get("state"), limit)
	if err != nil {
		answerError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (h *ApplicationAnswerHandlers) Detail(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	out, err := h.svc.ApplicationAnswers.GetReview(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		answerError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (h *ApplicationAnswerHandlers) Confirm(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var request domain.ApplicationAnswerConfirmation
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&request); err != nil {
		writeJSON(w, 400, map[string]string{"message": "invalid answer confirmation"})
		return
	}
	out, err := h.svc.ApplicationAnswers.Confirm(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"), request)
	if err != nil {
		answerError(w, err)
		return
	}
	if h.svc.ApplicationInput != nil {
		h.svc.ApplicationInput.ReviewConfirmed(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"))
	}
	writeJSON(w, 200, map[string]any{"value": out.ApplicationDefaults, "revision": out.Revision})
}
func (h *ApplicationAnswerHandlers) Dismiss(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var request struct {
		Revision int64 `json:"revision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
		writeJSON(w, 400, map[string]string{"message": "invalid review dismissal"})
		return
	}
	if err := h.svc.ApplicationAnswers.Dismiss(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"), request.Revision); err != nil {
		answerError(w, err)
		return
	}
	w.WriteHeader(204)
}

func (h *ApplicationAnswerHandlers) UpdateMeaning(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var request domain.ConfirmedAnswerUpdate
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeJSON(w, 400, map[string]string{"message": "invalid confirmed information update"})
		return
	}
	svc, ok := h.svc.ApplicationAnswers.(interface {
		UpdateConfirmedAnswer(context.Context, string, string, domain.ConfirmedAnswerUpdate) (domain.ConfirmedApplicationAnswer, error)
	})
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "confirmed information unavailable"})
		return
	}
	out, err := svc.UpdateConfirmedAnswer(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"), request)
	if err != nil {
		answerError(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (h *ApplicationAnswerHandlers) AdoptMeaning(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var request struct {
		Revision int64                            `json:"revision"`
		Reuse    domain.AnswerMeaningConfirmation `json:"reuse"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeJSON(w, 400, map[string]string{"message": "invalid legacy meaning confirmation"})
		return
	}
	svc, ok := h.svc.ApplicationAnswers.(interface {
		AdoptLegacyMeaning(context.Context, string, string, int64, domain.AnswerMeaningConfirmation) (domain.ConfirmedApplicationAnswer, error)
	})
	if !ok {
		writeJSON(w, 503, map[string]string{"message": "confirmed information unavailable"})
		return
	}
	out, err := svc.AdoptLegacyMeaning(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"), request.Revision, request.Reuse)
	if err != nil {
		answerError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (h *ApplicationAnswerHandlers) Read(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	if err := h.svc.ApplicationAnswers.MarkRead(r.Context(), auth.UserIDFromCtx(r.Context())); err != nil {
		answerError(w, err)
		return
	}
	w.WriteHeader(204)
}
