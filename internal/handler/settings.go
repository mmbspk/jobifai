package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/profilereview"
	"gopkg.in/yaml.v3"
)

const (
	keyGeneralSettings      = "general_settings"
	keyWorkPreferences      = "work_preferences"
	keyResumeProfile        = "resume_profile"
	keyDocumentDefaultsMeta = "document_defaults_meta"
)

// SettingsHandlers groups all settings/configuration handlers.
type SettingsHandlers struct {
	svc      *Services
	reviewMu sync.Mutex
}

func NewSettingsHandlers(svc *Services) *SettingsHandlers { return &SettingsHandlers{svc: svc} }

// ── Resume profile ─────────────────────────────────────────────────────────

const keyProfileReviewResponses = "profile_review_responses"

type reviewItem struct {
	profilereview.Prompt
	Response *profilereview.Response `json:"response,omitempty"`
}

// reviewState loads the profile prompts and the candidate's stored responses.
func (h *SettingsHandlers) reviewState(userID string) ([]profilereview.Prompt, map[string]profilereview.Response, error) {
	var p domain.ResumeProfile
	if err := h.svc.Config.Get(userID, keyResumeProfile, &p); errors.Is(err, domain.ErrNotFound) {
		return nil, nil, nil
	} else if err != nil {
		return nil, nil, err
	}
	facts.EnsureRecordIDs(userID, &p)
	responses := map[string]profilereview.Response{}
	if err := h.svc.Config.Get(userID, keyProfileReviewResponses, &responses); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, nil, err
	}
	prompts := profilereview.Detect(&p, time.Now())
	if reader, ok := h.svc.ApplicationAnswers.(ConfirmedAnswersReader); ok {
		confirmed, err := reader.LoadConfirmedAnswers(context.Background(), userID)
		if err != nil {
			return nil, nil, err
		}
		prompts = profilereview.AttachConfirmed(prompts, &p, confirmed, time.Now())
	}
	return prompts, responses, nil
}

// GET /api/settings/resume/review
// Lists optional, deterministic profile gaps: open prompts and ones the
// candidate already resolved (so they can edit or withdraw). It never calls a
// provider or changes the profile.
func (h *SettingsHandlers) ResumeReview(w http.ResponseWriter, r *http.Request) {
	prompts, responses, err := h.reviewState(auth.UserIDFromCtx(r.Context()))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	open, resolved := []reviewItem{}, []reviewItem{}
	for _, p := range profilereview.VisiblePrompts(prompts, responses) {
		if resp, ok := responses[p.ID]; ok {
			// Earlier answers stay editable, but cannot be applied to changed source data.
			if p.SourceRevision != resp.SourceRevision {
				p.OriginalLine = ""
				p.OriginalValue = ""
				p.RecordID = "" // Keep the prompt ID for edits, remove the draft target.
			}
			resolved = append(resolved, reviewItem{Prompt: p, Response: &resp})
		} else {
			open = append(open, reviewItem{Prompt: p})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"prompts": open, "resolved": resolved})
}

// PUT /api/settings/resume/review/{prompt_id}
// Records, or replaces, the candidate's response. A resolved prompt is not
// asked again. The response never edits the profile or application permissions.
func (h *SettingsHandlers) ResumeReviewRespond(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var resp profilereview.Response
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&resp); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid request body"})
		return
	}
	resp.Text = strings.TrimSpace(resp.Text)
	h.reviewMu.Lock()
	defer h.reviewMu.Unlock()
	prompts, responses, err := h.reviewState(userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	id := chi.URLParam(r, "prompt_id")
	for _, p := range prompts {
		if p.ID != id {
			continue
		}
		if err := resp.Validate(p); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
			return
		}
		if resp.SourceRevision == "" || resp.SourceRevision != p.SourceRevision {
			writeJSON(w, http.StatusConflict, map[string]string{"message": "Profile changed. Review the current prompt before saving."})
			return
		}
		resp.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		responses[id] = resp
		if err := h.svc.Config.Set(userID, keyProfileReviewResponses, responses); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	notFound(w, "no such review prompt")
}

// DELETE /api/settings/resume/review/{prompt_id}
// Withdraws a response; the prompt becomes open again.
func (h *SettingsHandlers) ResumeReviewWithdraw(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	h.reviewMu.Lock()
	defer h.reviewMu.Unlock()
	responses := map[string]profilereview.Response{}
	if err := h.svc.Config.Get(userID, keyProfileReviewResponses, &responses); err != nil && !errors.Is(err, domain.ErrNotFound) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	delete(responses, chi.URLParam(r, "prompt_id"))
	if err := h.svc.Config.Set(userID, keyProfileReviewResponses, responses); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/settings/resume
func (h *SettingsHandlers) ResumeGet(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var p domain.ResumeProfile
	if err := h.svc.Config.Get(userID, keyResumeProfile, &p); errors.Is(err, domain.ErrNotFound) {
		notFound(w, "no resume profile saved yet")
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	facts.EnsureRecordIDs(userID, &p)
	revision := documents.ProfileSnapshotHash(&p)
	w.Header().Set("ETag", `"`+revision+`"`)
	writeJSON(w, http.StatusOK, struct {
		domain.ResumeProfile
		ProfileRevision string `json:"profile_revision"`
	}{p, revision})
}

// POST /api/settings/resume
func (h *SettingsHandlers) ResumeSet(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var request struct {
		domain.ResumeProfile
		ProfileRevision string `json:"profile_revision"`
		ImportID        string `json:"import_id,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	p := request.ResumeProfile
	facts.EnsureRecordIDs(userID, &p)
	if err := p.ApplicationDefaults.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	var saveErr error
	if h.svc.ApplicationAnswers != nil {
		expected := strings.Trim(r.Header.Get("If-Match"), `"`)
		if expected == "" {
			expected = request.ProfileRevision
		}
		saveErr = h.svc.ApplicationAnswers.SaveProfileWithImport(r.Context(), userID, &p, expected, request.ImportID)
	} else {
		saveErr = h.svc.Config.Set(userID, keyResumeProfile, p)
	}
	if errors.Is(saveErr, domain.ErrApplicationAnswerConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"message": saveErr.Error()})
		return
	}
	if saveErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": saveErr.Error()})
		return
	}
	if h.svc.Documents != nil {
		h.svc.Documents.MarkDefaultsOutdated(userID, "confirmed profile changed. Review your default documents", documents.ProfileSnapshotHash(&p), "")
	}
	okMsg(w, "resume profile saved")
}

// POST /api/settings/resume/upload
// Accepts a resume file. For YAML files that match the ResumeProfile schema,
// deserializes directly (no LLM). All other formats extract via LLM.
// Returns the profile for the caller to review before saving (do NOT auto-save).
func (h *SettingsHandlers) ResumeUpload(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "could not parse multipart form"})
		return
	}
	f, fh, err := r.FormFile("resume_file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "resume_file field missing"})
		return
	}
	defer func() { _ = f.Close() }()

	raw, err := io.ReadAll(f)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not read file: " + err.Error()})
		return
	}

	if h.svc.Documents != nil && len(raw) > 0 {
		mediaType := fh.Header.Get("Content-Type")
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		if _, storeErr := h.svc.Documents.StoreOriginalUpload(r.Context(), userID, fh.Filename, mediaType, bytes.NewReader(raw)); storeErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not store original upload: " + storeErr.Error()})
			return
		}
	}

	// Fast path: if the uploaded file is already a YAML profile (e.g. a
	// previously exported resume_profile.yaml), deserialize it directly
	// without burning an LLM call.  Fall through to LLM extraction if the
	// YAML does not unmarshal cleanly into ResumeProfile.
	ext := strings.ToLower(filepath.Ext(fh.Filename))
	if ext == ".yaml" || ext == ".yml" {
		var p domain.ResumeProfile
		if yamlErr := yaml.Unmarshal(raw, &p); yamlErr == nil && p.PersonalInformation.Name != "" {
			h.writeProfileUpload(w, r, userID, &p, nil, "cv")
			return
		}
	}

	// YAML fast path did not match — fall through to LLM extraction.
	extractor, _ := h.svc.LLMFactory(userID)
	if extractor == nil {
		unprocessable(w, "LLM not configured. Ask an admin to set the default API key under Admin → Defaults")
		return
	}

	text, err := h.svc.FileToText(bytes.NewReader(raw), fh.Filename)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not read file: " + err.Error()})
		return
	}

	h.extractProfile(w, r, userID, extractor, text, memberImport{})
}

func (h *SettingsHandlers) extractProfile(w http.ResponseWriter, r *http.Request, userID string, extractor ResumeExtractor, text string, member memberImport) {
	var err error
	var profile *domain.ResumeProfile
	var prefill []domain.CVAnswerPrefill
	if evidenceExtractor, ok := extractor.(ResumeEvidenceExtractor); ok {
		profile, prefill, err = evidenceExtractor.ExtractWithEvidence(r.Context(), text)
	} else {
		profile, err = extractor.ExtractFromText(r.Context(), text)
	}
	if err != nil {
		unprocessable(w, "LLM extraction failed: "+err.Error())
		return
	}
	source := "cv"
	if member.Link != "" {
		source = "linkedin"
		member.apply(profile)
		for i := range prefill {
			if prefill[i].Source == "cv_evidence" {
				prefill[i].Source = "linkedin_evidence"
			}
		}
	}
	h.writeProfileUpload(w, r, userID, profile, prefill, source)
}

func (h *SettingsHandlers) writeProfileUpload(w http.ResponseWriter, r *http.Request, userID string, profile *domain.ResumeProfile, prefill []domain.CVAnswerPrefill, source string) {
	facts.EnsureRecordIDs(userID, profile)
	var importID string
	if h.svc.ApplicationAnswers != nil {
		var err error
		if importID, err = h.svc.ApplicationAnswers.CaptureImport(r.Context(), userID, profile, prefill, source); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not retain extracted answer evidence"})
			return
		}
	}
	var current domain.ResumeProfile
	if err := h.svc.Config.Get(userID, keyResumeProfile, &current); err != nil && !errors.Is(err, domain.ErrNotFound) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not read current profile revision"})
		return
	}
	facts.EnsureRecordIDs(userID, &current)
	if prefill == nil {
		prefill = []domain.CVAnswerPrefill{}
	}
	writeJSON(w, http.StatusOK, struct {
		*domain.ResumeProfile
		Prefill         []domain.CVAnswerPrefill `json:"application_answer_prefill"`
		ProfileRevision string                   `json:"profile_revision"`
		ImportID        string                   `json:"import_id,omitempty"`
	}{profile, prefill, documents.ProfileSnapshotHash(&current), importID})
}

// GET /api/settings/resume/download
func (h *SettingsHandlers) ResumeDownload(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var p domain.ResumeProfile
	if err := h.svc.Config.Get(userID, keyResumeProfile, &p); errors.Is(err, domain.ErrNotFound) {
		notFound(w, "no resume profile saved yet")
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	facts.EnsureRecordIDs(userID, &p)
	out, err := yaml.Marshal(p)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/x-yaml")
	w.Header().Set("Content-Disposition", `attachment; filename="resume_profile.yaml"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// ── General settings ───────────────────────────────────────────────────────

var defaultGeneralSettings = domain.GeneralSettings{
	LLM: domain.LLMConfig{
		Provider: "claude",
		Model:    "claude-sonnet-4-6",
		UseProxy: false,
	},
	Browser: domain.BrowserConfig{
		ShowBrowser:      true,
		UseChromeProfile: true,
		RemoteDebugPort:  0,
	},
	HumanBehavior: domain.HumanBehaviorConfig{
		DailyApplicationLimit: 40,
		JobReadTimeMin:        10,
		JobReadTimeMax:        30,
		PauseBetweenJobsMin:   5,
		PauseBetweenJobsMax:   15,
	},
	JobSuitabilityScore: 7,
	MaxJobsPerKeyword:   25,
}

func (h *SettingsHandlers) isAdmin(r *http.Request) bool {
	if h.svc.Users == nil {
		return false
	}
	u, err := h.svc.Users.ByID(auth.UserIDFromCtx(r.Context()))
	return err == nil && u.IsAdmin
}

func userFacingGeneral(s domain.GeneralSettings) domain.GeneralSettings {
	out := domain.GeneralSettings{
		DefaultResumeMarket: s.DefaultResumeMarket,
		RequireReview:       s.RequireReview, RequireAIApplyReview: s.RequireAIApplyReview,
		JobSuitabilityScore:   s.JobSuitabilityScore,
		MaxJobsPerKeyword:     s.MaxJobsPerKeyword,
		HalalJobFilter:        s.HalalJobFilter,
		GenerateNewResumeDocs: s.GenerateNewResumeDocs,
		CoverLetterTone:       s.CoverLetterTone,
		DocumentPolicies:      s.DocumentPolicies,
	}
	if s.HumanBehavior.DailyApplicationLimit > 0 {
		out.HumanBehavior = domain.HumanBehaviorConfig{
			DailyApplicationLimit: s.HumanBehavior.DailyApplicationLimit,
		}
	}
	return out
}

func mergeUserGeneralUpdate(stored, incoming domain.GeneralSettings) domain.GeneralSettings {
	out := stored
	out.DefaultResumeMarket = incoming.DefaultResumeMarket
	out.RequireReview = incoming.RequireReview
	if incoming.RequireAIApplyReview != nil {
		out.RequireAIApplyReview = incoming.RequireAIApplyReview
	}
	out.JobSuitabilityScore = incoming.JobSuitabilityScore
	out.MaxJobsPerKeyword = incoming.MaxJobsPerKeyword
	out.HalalJobFilter = incoming.HalalJobFilter
	out.GenerateNewResumeDocs = incoming.GenerateNewResumeDocs
	out.CoverLetterTone = incoming.CoverLetterTone
	if incoming.DocumentPolicies.ResumeMode != "" || incoming.DocumentPolicies.CoverMode != "" {
		out.DocumentPolicies = incoming.DocumentPolicies
		out.DocumentPolicies.Version = domain.DocumentPolicyMigrationVersion
	}
	if incoming.HumanBehavior.DailyApplicationLimit > 0 {
		out.HumanBehavior.DailyApplicationLimit = clampDailyApplicationLimit(incoming.HumanBehavior.DailyApplicationLimit)
	}
	return out
}

func clampDailyApplicationLimit(n int) int {
	if n < 1 {
		return 1
	}
	if n > 200 {
		return 200
	}
	return n
}

// GET /api/settings/general
func (h *SettingsHandlers) GeneralGet(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var s domain.GeneralSettings
	if err := h.svc.Config.Get(userID, keyGeneralSettings, &s); errors.Is(err, domain.ErrNotFound) {
		s = defaultGeneralSettings
		config.ApplyPoliciesForNewUser(&s)
		writeJSON(w, http.StatusOK, userFacingGeneral(s))
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	before := s.DocumentPolicies.Version
	config.EnsureDocumentPolicies(&s)
	if s.DocumentPolicies.Version != before {
		_ = h.svc.Config.Set(userID, keyGeneralSettings, s)
	}
	if !h.isAdmin(r) {
		s = config.ApplyUnsetUserApplicationFields(s)
		config.EnsureDocumentPolicies(&s)
		writeJSON(w, http.StatusOK, userFacingGeneral(s))
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// POST /api/settings/general
func (h *SettingsHandlers) GeneralSet(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var incoming domain.GeneralSettings
	if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}

	var stored domain.GeneralSettings
	if err := h.svc.Config.Get(userID, keyGeneralSettings, &stored); errors.Is(err, domain.ErrNotFound) {
		stored = defaultGeneralSettings
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	if incoming.RequireAIApplyReview == nil {
		incoming.RequireAIApplyReview = stored.RequireAIApplyReview
	}
	toSave := incoming
	if !h.isAdmin(r) {
		toSave = mergeUserGeneralUpdate(stored, incoming)
	}

	if err := h.svc.Config.Set(userID, keyGeneralSettings, toSave); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	if h.svc.Documents != nil && stored.DefaultResumeMarket != toSave.DefaultResumeMarket {
		h.svc.Documents.MarkDefaultsOutdated(userID, "default resume market changed. Review your default documents", "", toSave.DefaultResumeMarket)
	}
	okMsg(w, "general settings saved")
}

// ── Work preferences ───────────────────────────────────────────────────────

// GET /api/settings/preferences
func (h *SettingsHandlers) PreferencesGet(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var p domain.WorkPreferences
	if err := config.GetContext(r.Context(), h.svc.Config, userID, keyWorkPreferences, &p); errors.Is(err, domain.ErrNotFound) {
		writeJSON(w, http.StatusOK, p)
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	p.Normalize()
	writeJSON(w, http.StatusOK, p)
}

// POST /api/settings/preferences
func (h *SettingsHandlers) PreferencesSet(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var p domain.WorkPreferences
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	p.Normalize()
	if err := h.svc.Config.Set(userID, keyWorkPreferences, p); err != nil {
		if writeTargetRoleError(w, err) {
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	okMsg(w, "work preferences saved")
}

// ── Secrets ────────────────────────────────────────────────────────────────

// GET /api/settings/secrets
func (h *SettingsHandlers) SecretsGet(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	out := domain.SecretsConfig{}
	if h.isAdmin(r) && h.svc.Secrets.Has(userID, "llm_api_key") {
		out.LLMAPIKey = "****"
	}
	for _, p := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
		if h.svc.Secrets.Has(userID, "cred:"+string(p)) {
			out.CredentialPlatforms = append(out.CredentialPlatforms, p)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /api/settings/secrets/api-key
func (h *SettingsHandlers) SecretsSetAPIKey(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var req struct {
		KeyType string `json:"key_type"`
		Value   string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	if req.KeyType != "llm_api_key" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "key_type must be llm_api_key"})
		return
	}
	if err := h.svc.Secrets.Set(userID, req.KeyType, req.Value); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	okMsg(w, "API key saved")
}

// DELETE /api/settings/secrets/api-key
func (h *SettingsHandlers) SecretsDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	if err := h.svc.Secrets.Delete(userID, "llm_api_key"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	okMsg(w, "API key deleted")
}

// POST /api/settings/secrets/credentials
func (h *SettingsHandlers) SecretsSetCredentials(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var req struct {
		Platform string `json:"platform"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	type cred struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	raw, _ := json.Marshal(cred{Email: req.Email, Password: req.Password})
	if err := h.svc.Secrets.Set(userID, "cred:"+req.Platform, string(raw)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	okMsg(w, "credentials saved")
}

// DELETE /api/settings/secrets/credentials?platform=<platform>
func (h *SettingsHandlers) SecretsDeleteCredentials(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	platform := r.URL.Query().Get("platform")
	if platform == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "platform is required"})
		return
	}
	if err := h.svc.Secrets.Delete(userID, "cred:"+platform); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	okMsg(w, "credentials deleted")
}

// ── Styles ─────────────────────────────────────────────────────────────────

// GET /api/settings/styles
func (h *SettingsHandlers) StylesList(w http.ResponseWriter, r *http.Request) {
	stylesDir := h.svc.StylesDir
	if stylesDir == "" {
		writeJSON(w, http.StatusOK, []domain.ResumeStyle{})
		return
	}
	entries, err := os.ReadDir(stylesDir)
	if err != nil {
		// dir doesn't exist yet, return empty list
		writeJSON(w, http.StatusOK, []domain.ResumeStyle{})
		return
	}
	var styles []domain.ResumeStyle
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), "_") || !strings.HasSuffix(e.Name(), ".css") {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".css")
		name := strings.ReplaceAll(strings.TrimPrefix(stem, "style_"), "_", " ")
		// Title-case each word
		words := strings.Fields(name)
		for i, w := range words {
			if len(w) > 0 {
				words[i] = strings.ToUpper(w[:1]) + w[1:]
			}
		}
		styles = append(styles, domain.ResumeStyle{
			Name:        strings.Join(words, " "),
			DisplayName: styleDisplayName(strings.Join(words, " ")),
			CSSFile:     filepath.Join(stylesDir, e.Name()),
		})
	}
	if styles == nil {
		styles = []domain.ResumeStyle{}
	}
	writeJSON(w, http.StatusOK, styles)
}

func styleDisplayName(name string) string {
	switch strings.ToLower(name) {
	case "au":
		return "Australia"
	case "de":
		return "Germany"
	case "fr":
		return "France"
	case "in":
		return "India"
	case "nordics":
		return "Nordic countries"
	case "pk":
		return "Pakistan"
	case "uk":
		return "United Kingdom"
	case "us":
		return "United States"
	default:
		return name
	}
}

// ── Markets ────────────────────────────────────────────────────────────────

// GET /api/settings/markets
func (h *SettingsHandlers) MarketsList(w http.ResponseWriter, r *http.Request) {
	entries, err := os.ReadDir(h.svc.MarketDir)
	if err != nil {
		writeJSON(w, http.StatusOK, []domain.ResumeMarket{})
		return
	}
	var markets []domain.ResumeMarket
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".yaml" {
			continue
		}
		m, err := h.svc.MarketLoader(filepath.Join(h.svc.MarketDir, e.Name()), e.Name())
		if err != nil {
			continue
		}
		markets = append(markets, *m)
	}
	if markets == nil {
		markets = []domain.ResumeMarket{}
	}
	writeJSON(w, http.StatusOK, markets)
}

// ── Location suggest ───────────────────────────────────────────────────────

func (h *SettingsHandlers) LocationSuggest(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) < 2 {
		writeJSON(w, http.StatusOK, []string{})
		return
	}
	results, err := fetchLocationSuggestions(r.Context(), q, h.svc.HTTPClient)
	if err != nil || len(results) == 0 {
		writeJSON(w, http.StatusOK, []string{})
		return
	}
	writeJSON(w, http.StatusOK, results)
}

func fetchLocationSuggestions(ctx context.Context, q string, client *http.Client) ([]string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	// fetch=10 so we have room to filter by importance; accept-language=en avoids Arabic-script display names
	u := "https://nominatim.openstreetmap.org/search?format=json&limit=10&addressdetails=1&featuretype=city&accept-language=en&q=" + url.QueryEscape(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "jobifai/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var hits []struct {
		DisplayName string  `json:"display_name"`
		Importance  float64 `json:"importance"`
		Address     struct {
			City    string `json:"city"`
			Town    string `json:"town"`
			Village string `json:"village"`
			State   string `json:"state"`
			Country string `json:"country"`
		} `json:"address"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&hits); err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var out []string
	for _, hit := range hits {
		// Skip low-importance results (small villages, obscure places) — major cities like Adelaide score ~0.7+
		if hit.Importance < 0.45 {
			continue
		}
		city := hit.Address.City
		if city == "" {
			city = hit.Address.Town
		}
		if city == "" {
			city = hit.Address.Village
		}
		label := hit.DisplayName
		if city != "" && hit.Address.State != "" && hit.Address.Country != "" {
			label = city + ", " + hit.Address.State + ", " + hit.Address.Country
		}
		if !seen[label] {
			seen[label] = true
			out = append(out, label)
		}
	}
	return out, nil
}
