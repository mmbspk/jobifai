package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/quota"
)

// GenerateRole uses confirmed profile facts and the user's final instructions.
// It never adds a hidden role prompt or falls back to an untailored profile.
// Attachment is a separate conditional update so a changed/deleted role leaves
// the generated version in Documents without replacing another choice.
func (h *ResumeHandlers) GenerateRole(w http.ResponseWriter, r *http.Request) {
	if err := validateIdempotencyKey(r); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Idempotency-Key is required"})
		return
	}
	if h.svc.Documents == nil || h.svc.Renderer == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "document generation unavailable"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": msgBadMultipart})
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	kind, roleID := r.FormValue("kind"), strings.TrimSpace(r.FormValue("target_role_id"))
	if (kind != "resume" && kind != "cover_letter") || roleID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "a Target Role and document kind are required"})
		return
	}
	if r.FormValue("job_url") != "" || r.FormValue("job_description") != "" || len(r.MultipartForm.File) != 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "role documents use your saved profile without a job posting or uploaded file"})
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	fields := []string{kind, roleID, r.FormValue("prompt_hint"), r.FormValue("market"), r.FormValue("style"), r.FormValue("linkedin_url"), r.FormValue("github_url")}
	raw, _ := json.Marshal(fields)
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	if _, err := h.svc.DB.ExecContext(r.Context(), "INSERT OR IGNORE INTO role_document_generation_requests(user_id,request_key,input_hash) VALUES(?,?,?)", userID, key, hash); err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not start generation"})
		return
	}
	var previousHash, versionID string
	if err := h.svc.DB.QueryRowContext(r.Context(), "SELECT input_hash,version_id FROM role_document_generation_requests WHERE user_id=? AND request_key=?", userID, key).Scan(&previousHash, &versionID); err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not restore generation"})
		return
	}
	if previousHash != hash {
		writeJSON(w, 409, map[string]string{"message": "this generation request was already used with different instructions", "code": "generation_conflict"})
		return
	}
	// Preview recovery must only render the already saved version. A missing
	// mapping must never turn a page restore into a new billable AI request.
	if r.Form.Has("recover_version_id") {
		recoveryID := strings.TrimSpace(r.FormValue("recover_version_id"))
		if recoveryID == "" || recoveryID != versionID {
			writeJSON(w, http.StatusConflict, map[string]string{"message": "the saved generation cannot be restored from this request; open the version in Documents", "code": "generation_recovery_unavailable"})
			return
		}
	}
	svc := h.generationDocuments(r, "role-"+kind+"-generate")
	filename := "resume.pdf"
	if kind == "cover_letter" {
		filename = "cover-letter.pdf"
	}
	if versionID != "" {
		err := svc.CompleteInitialRender(r.Context(), userID, versionID)
		h.writeGeneratedDocument(w, r, svc, versionID, filename, err)
		return
	}
	owner := uuid.NewString()
	claim, err := h.svc.DB.ExecContext(r.Context(), "UPDATE role_document_generation_requests SET lease_owner=?,lease_until=? WHERE user_id=? AND request_key=? AND version_id='' AND lease_until<=?", owner, time.Now().Add(15*time.Minute).Unix(), userID, key, time.Now().Unix())
	if err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not start generation"})
		return
	}
	n, err := claim.RowsAffected()
	if err != nil || n == 0 {
		writeJSON(w, 409, map[string]string{"message": "this generation is already running; retry the same request when it finishes", "code": "generation_running"})
		return
	}
	ctx, cancelGeneration := context.WithCancel(r.Context())
	r = r.WithContext(ctx)
	defer cancelGeneration()
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				renewed, err := h.svc.DB.ExecContext(ctx, "UPDATE role_document_generation_requests SET lease_until=? WHERE user_id=? AND request_key=? AND lease_owner=?", time.Now().Add(15*time.Minute).Unix(), userID, key, owner)
				if err == nil {
					if count, err := renewed.RowsAffected(); err == nil && count == 0 {
						cancelGeneration()
						return
					}
				}
			}
		}
	}()
	// Release failed attempts even after request cancellation. Record a saved
	// version before the response so lost responses reuse its exact ID on retry.
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		_, _ = h.svc.DB.ExecContext(ctx, "UPDATE role_document_generation_requests SET lease_owner='',lease_until=0 WHERE user_id=? AND request_key=? AND lease_owner=?", userID, key, owner)
	}()
	var preferences domain.WorkPreferences
	if err := config.GetContext(r.Context(), h.svc.Config, userID, keyWorkPreferences, &preferences); err != nil {
		if !writeTargetRoleError(w, err) {
			writeJSON(w, 500, map[string]string{"message": "could not read Target Roles"})
		}
		return
	}
	var role *domain.TargetRole
	for i := range preferences.TargetRoles {
		if preferences.TargetRoles[i].ID == roleID {
			role = &preferences.TargetRoles[i]
			break
		}
	}
	if role == nil {
		writeJSON(w, 404, map[string]string{"message": "Target Role is no longer available; choose another role"})
		return
	}
	var confirmed domain.ResumeProfile
	err = config.GetContext(r.Context(), h.svc.Config, userID, keyResumeProfile, &confirmed)
	if errors.Is(err, domain.ErrNotFound) {
		unprocessable(w, msgNoProfile)
		return
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not read your saved profile"})
		return
	}
	profile := &confirmed
	if domain.ValidateResumeContent(profile) != nil {
		unprocessable(w, msgNoProfile)
		return
	}
	if h.svc.LLMFactory == nil {
		unprocessable(w, msgNoLLM)
		return
	}
	_, tailor := h.svc.LLMFactory(userID)
	if tailor == nil {
		unprocessable(w, msgNoLLM)
		return
	}
	if svc.Biller != nil {
		if err := svc.Biller.BeforeRender(r.Context(), userID); err != nil {
			h.writeRoleGenerationFailure(w, err)
			return
		}
	}
	if kind == "resume" {
		var tailored *domain.ResumeProfile
		tailored, err = tailor.TailorProfile(r.Context(), profile, h.marketPrefix(r, "resume")+extraContext(r))
		if err != nil {
			h.writeRoleGenerationFailure(w, err)
			return
		}
		if tailored == nil {
			h.writeRoleGenerationFailure(w, fmt.Errorf("resume generation returned no content"))
			return
		}
		if err := domain.ValidateResumeContent(tailored); err != nil {
			h.writeRoleGenerationFailure(w, err)
			return
		}
		versionID, err = svc.SaveResumeVersion(r.Context(), userID, "", role.Title+" resume", documents.SourceAIImprove, tailored, generatedRenderContext(r))
	} else {
		var gs domain.GeneralSettings
		if err := config.GetContext(r.Context(), h.svc.Config, userID, keyGeneralSettings, &gs); err != nil && !errors.Is(err, domain.ErrNotFound) {
			writeJSON(w, 500, map[string]string{"message": "could not read cover letter settings"})
			return
		}
		body, generateErr := tailor.WriteCoverLetter(r.Context(), profile, h.marketPrefix(r, "cover")+extraContext(r), gs.CoverLetterTone)
		if generateErr != nil {
			h.writeRoleGenerationFailure(w, generateErr)
			return
		}
		if validateErr := domain.ValidateReusableCover(body); validateErr != nil {
			unprocessable(w, validateErr.Error())
			return
		}
		versionID, err = svc.SaveCoverLetterWithSource(r.Context(), userID, role.Title+" cover letter", body, documents.SourceAIGeneral, generatedRenderContext(r))
	}
	if versionID != "" {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		stored, saveErr := h.svc.DB.ExecContext(ctx, "UPDATE role_document_generation_requests SET version_id=? WHERE user_id=? AND request_key=? AND lease_owner=?", versionID, userID, key, owner)
		if saveErr == nil {
			if count, countErr := stored.RowsAffected(); countErr != nil || count != 1 {
				saveErr = fmt.Errorf("generation lease lost")
			}
		}
		if saveErr != nil {
			w.Header().Set("X-Jobifai-Document-Version", versionID)
			writeJSON(w, 500, map[string]string{"message": "Generated content saved, but request recovery could not be recorded", "content_version_id": versionID})
			return
		}
	}
	h.writeGeneratedDocument(w, r, svc, versionID, filename, err)
}

func (h *ResumeHandlers) writeRoleGenerationFailure(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, quota.ErrExceeded) {
		status = http.StatusPaymentRequired
	}
	writeJSON(w, status, map[string]string{"message": err.Error()})
}

// RoleGenerationEstimate uses the same AI token estimates as document review.
// Unknown provider/model pricing is reported as unknown, never as free AI work.
func (h *ResumeHandlers) RoleGenerationEstimate(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind != "resume" && kind != "cover_letter" {
		writeJSON(w, 400, map[string]string{"message": "document kind is required"})
		return
	}
	var gs domain.GeneralSettings
	if err := config.GetContext(r.Context(), h.svc.Config, auth.UserIDFromCtx(r.Context()), keyGeneralSettings, &gs); err != nil && !errors.Is(err, domain.ErrNotFound) {
		writeJSON(w, 500, map[string]string{"message": "could not estimate generation credits"})
		return
	}
	var aiCredits, renderCredits, total *int64
	model, taskName := gs.LLM.Model, "tailoring"
	if kind == "cover_letter" {
		taskName = "cover_letter"
	}
	if task, ok := gs.LLM.TaskModels[taskName]; ok && strings.TrimSpace(task.Model) != "" {
		model = task.Model
	}
	if h.svc.Quota != nil && strings.TrimSpace(model) != "" {
		task := documents.AITaskTailorResume
		if kind == "cover_letter" {
			task = documents.AITaskGenerateCover
		}
		tokens := documents.DefaultAITokenEstimates[task]
		estimate := h.svc.Quota.EstimateLLMCredits(model, tokens[0], tokens[1])
		if estimate > 0 {
			aiCredits = &estimate
		}
	}
	if h.svc.Resource != nil {
		if estimate, err := h.svc.Resource.EstimateRenderCredits(); err == nil {
			renderCredits = &estimate
		}
	}
	if aiCredits != nil && renderCredits != nil {
		sum := *aiCredits + *renderCredits
		total = &sum
	}
	writeJSON(w, 200, map[string]*int64{"ai_credits": aiCredits, "render_credits": renderCredits, "credits_estimate": total})
}
