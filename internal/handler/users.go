package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/auth"
)

func e2eBootstrapAdmin(email string) bool {
	if os.Getenv("JOBIFAI_E2E") != "1" {
		return false
	}
	return strings.HasPrefix(email, "admin-") && strings.HasSuffix(email, "@e2e.test")
}

// UserHandlers groups user account and auth handlers.
type UserHandlers struct {
	svc   *Services
	users *auth.UserStore
	tm    *auth.TokenManager
	db    *sql.DB
}

func NewUserHandlers(svc *Services, users *auth.UserStore, tm *auth.TokenManager, db *sql.DB) *UserHandlers {
	return &UserHandlers{svc: svc, users: users, tm: tm, db: db}
}

// POST /auth/register
func (h *UserHandlers) Register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid JSON"})
		return
	}
	req.Email = strings.TrimSpace(strings.ToLower(req.Email))
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if req.Email == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "email and password are required"})
		return
	}
	if len(req.Password) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "password must be at least 8 characters"})
		return
	}
	if err := auth.RejectE2ERegistrationUnlessEnabled(req.Email, os.Getenv("JOBIFAI_E2E") == "1"); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"message": err.Error()})
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not hash password"})
		return
	}

	if req.DisplayName == "" {
		req.DisplayName = req.Email
	}
	user, err := h.users.Create(req.Email, hash, req.DisplayName)
	if errors.Is(err, auth.ErrEmailTaken) {
		writeJSON(w, http.StatusConflict, map[string]string{"message": "email already registered"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	if e2eBootstrapAdmin(req.Email) {
		if err := h.users.SetAdmin(user.ID, true); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not grant admin"})
			return
		}
	}

	if h.svc.Quota != nil {
		_ = h.svc.Quota.InitTrial(r.Context(), user.ID)
	}

	// Create verification token synchronously (fast DB insert), then send
	// the email in a goroutine so registration is not blocked on SMTP.
	// Snapshot the sender synchronously so the goroutine only does SMTP I/O
	// and never touches the DB after the request context is done.
	if rawToken, err := auth.CreateVerificationToken(h.db, user.ID); err != nil {
		log.Error().Err(err).Str("user_id", user.ID).Msg("register: create verification token failed")
		// Non-fatal — user can request resend later.
	} else {
		snd := snapshotEmailSender(h.svc)
		baseURL := ResolvePublicAppURL(h.svc, r)
		go h.sendVerificationEmail(user.Email, user.DisplayName, rawToken, baseURL, snd)
	}

	tokens, err := h.issueTokens(user.ID, user.Email)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not issue tokens"})
		return
	}
	writeJSON(w, http.StatusCreated, tokens)
}

// POST /auth/login
func (h *UserHandlers) Login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid JSON"})
		return
	}
	req.Email = strings.TrimSpace(strings.ToLower(req.Email))

	user, err := h.users.ByEmail(req.Email)
	if errors.Is(err, auth.ErrUserNotFound) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "invalid credentials"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	if user.PasswordHash == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "this account uses Google sign-in"})
		return
	}
	if err := auth.CheckPassword(user.PasswordHash, req.Password); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "invalid credentials"})
		return
	}

	tokens, err := h.issueTokens(user.ID, user.Email)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not issue tokens"})
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}

// POST /auth/refresh
func (h *UserHandlers) Refresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid JSON"})
		return
	}
	if req.RefreshToken == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "refresh_token is required"})
		return
	}

	userID, err := auth.ConsumeRefreshToken(h.db, req.RefreshToken)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": err.Error()})
		return
	}

	user, err := h.users.ByID(userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "user not found"})
		return
	}

	tokens, err := h.issueTokens(user.ID, user.Email)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not issue tokens"})
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}

// POST /auth/logout
func (h *UserHandlers) Logout(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	// Best-effort decode, even if the body is missing we still return 200.
	_ = json.NewDecoder(r.Body).Decode(&req)
	userID := auth.UserIDFromCtx(r.Context())
	if userID != "" {
		_ = auth.RevokeAllRefreshTokens(h.db, userID)
		if h.svc != nil && h.svc.ApplicationInput != nil {
			h.svc.ApplicationInput.ReleaseUser(userID)
		}
	} else if req.RefreshToken != "" {
		if uid, err := auth.ConsumeRefreshToken(h.db, req.RefreshToken); err == nil {
			_ = auth.RevokeAllRefreshTokens(h.db, uid)
			if h.svc != nil && h.svc.ApplicationInput != nil {
				h.svc.ApplicationInput.ReleaseUser(uid)
			}
		}
	}
	okMsg(w, "logged out")
}

// GET /api/me
func (h *UserHandlers) Me(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	user, err := h.users.ByID(userID)
	if errors.Is(err, auth.ErrUserNotFound) {
		notFound(w, "user not found")
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":             user.ID,
		"email":          user.Email,
		"display_name":   user.DisplayName,
		"avatar_url":     user.AvatarURL,
		"has_password":   user.PasswordHash != "",
		"has_google":     user.GoogleID != "",
		"is_admin":       user.IsAdmin,
		"is_tester":      user.IsTester,
		"email_verified": user.EmailVerified,
		"pending_email":  nullableString(user.PendingEmail),
	})
}

// PUT /api/me
func (h *UserHandlers) UpdateMe(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var req struct {
		DisplayName string `json:"display_name"`
		AvatarURL   string `json:"avatar_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid JSON"})
		return
	}
	if err := h.users.Update(userID, strings.TrimSpace(req.DisplayName), strings.TrimSpace(req.AvatarURL)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	okMsg(w, "profile updated")
}

// PUT /api/me/password — authenticated password change.
func (h *UserHandlers) ChangePassword(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var req struct {
		Current      string `json:"current_password"`
		NewPassword  string `json:"new_password"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid JSON"})
		return
	}
	if req.NewPassword == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "new_password is required"})
		return
	}
	if len(req.NewPassword) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "password must be at least 8 characters"})
		return
	}

	user, err := h.users.ByID(userID)
	if errors.Is(err, auth.ErrUserNotFound) {
		notFound(w, "user not found")
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	if user.PasswordHash == "" {
		unprocessable(w, "this account uses Google sign-in and does not currently have a password")
		return
	}

	if err := auth.CheckPassword(user.PasswordHash, req.Current); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "current password is incorrect"})
		return
	}

	newHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not hash password"})
		return
	}

	if err := auth.UpdatePasswordAndRevokeOtherSessions(h.db, userID, newHash, req.RefreshToken); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	okMsg(w, "password updated")
}

// issueTokens creates a new access + refresh token pair for the user.
func (h *UserHandlers) issueTokens(userID, email string) (*auth.Tokens, error) {
	accessToken, err := h.tm.IssueAccess(userID, email)
	if err != nil {
		return nil, err
	}
	rawRefresh, err := auth.GenerateRefreshToken()
	if err != nil {
		return nil, err
	}
	if err := auth.SaveRefreshToken(h.db, userID, rawRefresh); err != nil {
		return nil, err
	}
	return &auth.Tokens{
		AccessToken:  accessToken,
		RefreshToken: rawRefresh,
		ExpiresIn:    int(auth.AccessTokenTTL().Seconds()),
	}, nil
}

// sendVerificationEmail sends the confirmation email. Runs in a goroutine;
// errors are logged but not fatal — the account was already created.
// snd must be pre-resolved (no DB access on Send) so this goroutine is safe
// to run after test cleanup has closed the DB.
func (h *UserHandlers) sendVerificationEmail(toEmail, displayName, rawToken, baseURL string, snd EmailSender) {
	verifyURL := buildVerifyURL(baseURL, rawToken)
	if err := snd.SendVerification(context.Background(), toEmail, displayName, verifyURL); err != nil {
		log.Error().Err(err).Msg("register: send verification email failed")
		return
	}
	log.Info().Msg("verification email sent")
}
