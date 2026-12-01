package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/browser"
	"github.com/user/jobifai/internal/domain"
)

// AuthHandlers groups all auth-related handlers.
type AuthHandlers struct{ svc *Services }

func NewAuthHandlers(svc *Services) *AuthHandlers { return &AuthHandlers{svc: svc} }

// POST /api/auth/launch-browser
func (h *AuthHandlers) LaunchBrowser(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var req struct {
		Platform    string `json:"platform"`
		UseProfile  bool   `json:"use_profile"`
		ProfilePath string `json:"profile_path"`
		Force       bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid JSON"})
		return
	}
	if req.Platform == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "platform is required"})
		return
	}
	defer h.svc.lockBrowserWork(userID)()

	// Always use a persistent Chrome profile for Connect browser so Auth0 SPA
	// localStorage survives. Prefer General settings path; otherwise ProfileDir default.
	profilePath := req.ProfilePath
	var gs domain.GeneralSettings
	if err := h.svc.Config.Get(userID, keyGeneralSettings, &gs); err == nil && profilePath == "" {
		profilePath = gs.Browser.ChromeProfilePath
	}
	// req.UseProfile is accepted for API compatibility but session capture always
	// persists a profile — cookie-only sessions are unreliable for Seek Auth0.
	_ = req.UseProfile

	// Free the platform profile: stop automation and close any cached headless
	// browser still holding SingletonLock on this user-data-dir.
	if h.svc.DB != nil {
		var active int
		if err := h.svc.DB.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM apply_url_tasks WHERE user_id=? AND state='running'", userID).Scan(&active); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not check active AI Apply work"})
			return
		}
		if active > 0 {
			conflict(w, "AI Apply is running. Wait for it to finish, or cancel it before reconnecting a job-site browser.")
			return
		}
	}
	if h.svc.Bot != nil {
		h.svc.Bot.Stop(userID)
		h.invalidatePlatformBrowser(userID, req.Platform)
	}
	profileDir := browser.ProfileDir(userID, req.Platform, profilePath)
	browser.ReleaseProfileForLaunch(profileDir)

	if !req.Force {
		if id, ok := h.svc.BrowserMgr.PendingSession(userID, req.Platform); ok {
			writeJSON(w, http.StatusOK, map[string]string{
				"session_id": id,
				"message":    "Browser already open — finish signing in, then click Save session. If you closed the window, click Connect browser again to open a fresh one.",
			})
			return
		}
	}

	sess, err := h.svc.BrowserMgr.Launch(userID, req.Platform, profilePath, true, req.Force)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"session_id": sess,
		"message":    "Chrome opened — log in manually, then click Save session",
	})
}

// GET /api/auth/{platform}/browser-pending
func (h *AuthHandlers) BrowserPending(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	platform := chi.URLParam(r, "platform")
	if id, ok := h.svc.BrowserMgr.PendingSession(userID, platform); ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"pending":    true,
			"session_id": id,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pending": false})
}

// POST /api/auth/save-session
func (h *AuthHandlers) SaveSession(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	defer h.svc.lockBrowserWork(userID)()
	var req struct {
		SessionID string `json:"session_id"`
		Platform  string `json:"platform"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid JSON"})
		return
	}

	persistFailed := false
	persist := func(cookies []byte) error {
		err := h.svc.SessionStore.Save(userID, req.Platform, "manual", cookies)
		persistFailed = err != nil
		return err
	}
	var cookies []byte
	var err error
	if committer, ok := h.svc.BrowserMgr.(interface {
		CaptureCookiesWithCommit(context.Context, string, string, func([]byte) error) ([]byte, error)
	}); ok {
		cookies, err = committer.CaptureCookiesWithCommit(r.Context(), userID, req.SessionID, persist)
	} else {
		cookies, err = h.svc.BrowserMgr.CaptureCookies(r.Context(), userID, req.SessionID)
		if err == nil {
			err = persist(cookies)
		}
	}
	if persistFailed {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	if errors.Is(err, domain.ErrNotFound) {
		notFound(w, "no open browser session with id "+req.SessionID)
		return
	}
	if errors.Is(err, domain.ErrSessionOwnership) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if errors.Is(err, domain.ErrNotLoggedIn) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"message": "not logged in yet — finish signing in to " + req.Platform + " in the browser window (and complete any MFA), then click Save session again",
		})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	// Invalidate cached browsers so the next SubmitNow / bot run picks up the
	// fresh cookies rather than reusing a stale jar.
	h.invalidatePlatformBrowser(userID, req.Platform)

	cookieCount := 0
	if parsed, uerr := browser.UnmarshalCookies(cookies); uerr == nil {
		cookieCount = len(parsed)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success":       true,
		"cookies_saved": cookieCount,
	})
}

// GET /api/auth/{platform}/status
func (h *AuthHandlers) PlatformStatus(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	platform := chi.URLParam(r, "platform")

	info, err := h.svc.SessionStore.Status(userID, platform)
	if errors.Is(err, domain.ErrSessionNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{
			"platform":    platform,
			"has_session": false,
		})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"platform":     info.Platform,
		"has_session":  true,
		"login_method": info.LoginMethod,
		"created_at":   info.CreatedAt,
	})
}

// DELETE /api/auth/{platform}/session
func (h *AuthHandlers) DeleteSession(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	platform := chi.URLParam(r, "platform")

	if err := h.svc.SessionStore.Delete(userID, platform); errors.Is(err, domain.ErrSessionNotFound) {
		notFound(w, "no session found for "+platform)
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	h.invalidatePlatformBrowser(userID, platform)

	okMsg(w, "session cleared for "+platform)
}

func (h *AuthHandlers) invalidatePlatformBrowser(userID, platform string) {
	if h.svc.Bot == nil {
		return
	}
	switch platform {
	case "seek":
		h.svc.Bot.InvalidateSeekBrowser(userID)
	case "linkedin":
		h.svc.Bot.InvalidateLinkedInBrowser(userID)
	}
}
