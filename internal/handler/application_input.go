package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/domain"
)

type ApplicationInputHandlers struct{ svc *Services }

func NewApplicationInputHandlers(svc *Services) *ApplicationInputHandlers {
	return &ApplicationInputHandlers{svc: svc}
}

func applicationInputError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		notFound(w, "application question not found")
	case errors.Is(err, applicationinput.ErrNotQueued):
		conflict(w, "This application is not ready to queue. Check its status in Jobs.")
	case errors.Is(err, applicationinput.ErrAnswersPending):
		conflict(w, "Answer the other questions for this application before retrying it.")
	case errors.Is(err, domain.ErrApplicationAnswerConflict):
		conflict(w, "This question changed. Reload it before answering.")
	case errors.Is(err, applicationanswers.ErrInvalidInput), errors.Is(err, domain.ErrInvalidAnswerField),
		errors.Is(err, applicationinput.ErrInvalidInput), errors.Is(err, domain.ErrInvalidApplicationInputSettings):
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "Could not complete the request."})
	}
}

func (h *ApplicationInputHandlers) available(w http.ResponseWriter) bool {
	if h.svc.ApplicationInput != nil {
		return true
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "application questions unavailable"})
	return false
}

// GET /api/application-input/summary
func (h *ApplicationInputHandlers) Summary(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	out, err := h.svc.ApplicationInput.Summary(r.Context(), auth.UserIDFromCtx(r.Context()))
	if err != nil {
		applicationInputError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/application-input/requests
func (h *ApplicationInputHandlers) List(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	items, err := h.svc.ApplicationInput.List(r.Context(), auth.UserIDFromCtx(r.Context()))
	if err != nil {
		applicationInputError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func decodeInputBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid request body"})
		return false
	}
	return true
}

// POST /api/application-input/requests/{id}/answer
func (h *ApplicationInputHandlers) Answer(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var body applicationinput.AnswerRequest
	if !decodeInputBody(w, r, &body) {
		return
	}
	out, err := h.svc.ApplicationInput.Answer(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"), body)
	if err != nil {
		applicationInputError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type inputRevisionBody struct {
	Revision int64 `json:"revision"`
}

// POST /api/application-input/requests/{id}/later
func (h *ApplicationInputHandlers) Later(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var body inputRevisionBody
	if !decodeInputBody(w, r, &body) {
		return
	}
	out, err := h.svc.ApplicationInput.Later(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"), body.Revision)
	if err != nil {
		applicationInputError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /api/application-input/requests/{id}/skip
func (h *ApplicationInputHandlers) Skip(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var body inputRevisionBody
	if !decodeInputBody(w, r, &body) {
		return
	}
	out, err := h.svc.ApplicationInput.Skip(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"), body.Revision)
	if err != nil {
		applicationInputError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /api/application-input/requests/{id}/retry
func (h *ApplicationInputHandlers) Retry(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var body inputRevisionBody
	if !decodeInputBody(w, r, &body) {
		return
	}
	jobs := &JobHandlers{svc: h.svc}
	enqueue := func(ctx context.Context, tx *sql.Tx, userID, jobID string) error {
		err := jobs.enqueueCannotApplyRetryTx(ctx, tx, userID, jobID)
		if errors.Is(err, errCannotApplyNotFound) || errors.Is(err, errCannotApplyUnsafe) {
			return applicationinput.ErrNotQueued
		}
		return err
	}
	queued, err := h.svc.ApplicationInput.Retry(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "id"), body.Revision, enqueue)
	if err != nil {
		applicationInputError(w, err)
		return
	}
	message := "The application is queued for the next bot run with your saved answers."
	if queued == 0 {
		message = "This application is already queued for the next bot run."
	}
	if queued > 1 {
		message = fmt.Sprintf("%d applications are queued for the next bot run with your saved answers.", queued)
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"message": message})
}

// GET /api/settings/application-input
func (h *ApplicationInputHandlers) SettingsGet(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	writeJSON(w, http.StatusOK, h.svc.ApplicationInput.LoadSettings(auth.UserIDFromCtx(r.Context())))
}

// PUT /api/settings/application-input
func (h *ApplicationInputHandlers) SettingsSet(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var body domain.ApplicationInputSettings
	if !decodeInputBody(w, r, &body) {
		return
	}
	out, err := h.svc.ApplicationInput.SaveSettings(auth.UserIDFromCtx(r.Context()), body)
	if err != nil {
		applicationInputError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
