package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/knowledge"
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

func (h *AdminQuestionMeaningHandlers) Approve(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	if err := h.svc.QuestionCatalog.Approve(r.Context(), chi.URLParam(r, "signature"), auth.UserIDFromCtx(r.Context())); err != nil {
		catalogHTTPError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Meaning approved"})
}

// Settings returns the deployment-wide shared meaning settings.
func (h *AdminQuestionMeaningHandlers) Settings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, domain.QuestionMeaningSettings{SampleRate: knowledge.LoadSampleRate(h.svc.Config)})
}

// SetSettings replaces the shared meaning settings. Bot runs read them when
// they start, so a change applies without a restart.
func (h *AdminQuestionMeaningHandlers) SetSettings(w http.ResponseWriter, r *http.Request) {
	if h.svc.Config == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "Settings are unavailable"})
		return
	}
	var body struct {
		SampleRate *float64 `json:"sample_rate"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil || body.SampleRate == nil || !domain.ValidQuestionSampleRate(*body.SampleRate) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": fmt.Sprintf("Sample rate must be a number from 0 to %g", domain.MaxQuestionSampleRate)})
		return
	}
	settings := domain.QuestionMeaningSettings{SampleRate: *body.SampleRate}
	if err := h.svc.Config.Set(domain.SystemUserID, knowledge.SettingsKey, settings); err != nil {
		log.Error().Err(err).Msg("question meanings: settings not saved")
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "Could not save the settings"})
		return
	}
	log.Info().Str("admin_id", auth.UserIDFromCtx(r.Context())).Float64("sample_rate", settings.SampleRate).Msg("question meanings: sample rate changed")
	writeJSON(w, http.StatusOK, settings)
}
