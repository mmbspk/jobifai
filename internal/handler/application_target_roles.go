package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
)

// Reassignment is explicit and allowed only before preparation/submission work
// has been claimed. It invalidates prepared defaults but preserves user overrides.
func (h *BotHandlers) ReviewTargetRoleSet(w http.ResponseWriter, r *http.Request) {
	userID, jobID := auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "job_id")
	var req struct {
		RoleID string `json:"target_role_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]string{"message": "invalid JSON"})
		return
	}
	tx, err := h.svc.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not save Target Role"})
		return
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(r.Context(), "UPDATE settings SET value=value WHERE user_id=? AND key='work_preferences'", userID); err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not save Target Role"})
		return
	}
	var role domain.TargetRole
	if req.RoleID != "" {
		var raw string
		if err := tx.QueryRowContext(r.Context(), "SELECT value FROM settings WHERE user_id=? AND key='work_preferences'", userID).Scan(&raw); err != nil {
			notFound(w, "Target Role not found")
			return
		}
		var prefs domain.WorkPreferences
		if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
			writeJSON(w, 500, map[string]string{"message": "could not read Target Roles"})
			return
		}
		prefs.NormalizeTargetRoles()
		for _, current := range prefs.TargetRoles {
			if current.ID == req.RoleID {
				role = current
				break
			}
		}
		if role.ID == "" {
			notFound(w, "Target Role not found")
			return
		}
	}
	var refs, status string
	var queued int
	err = tx.QueryRowContext(r.Context(), `SELECT COALESCE(document_refs_json,''),COALESCE(prepare_status,''), (SELECT COUNT(*) FROM jobs_approved_queue WHERE user_id=? AND job_id=?) FROM jobs_pending_review WHERE user_id=? AND job_id=?`, userID, jobID, userID, jobID).Scan(&refs, &status, &queued)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(w, "pending application not found")
		return
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not read application"})
		return
	}
	if strings.HasPrefix(status, "running") || queued > 0 {
		conflict(w, "Target Role cannot change while application documents are being prepared or submitted")
		return
	}
	if role.ID == "" {
		_, err = tx.ExecContext(r.Context(), "DELETE FROM application_target_roles WHERE user_id=? AND job_id=?", userID, jobID)
	} else {
		_, err = tx.ExecContext(r.Context(), `INSERT INTO application_target_roles(user_id,job_id,role_id,role_title) VALUES(?,?,?,?) ON CONFLICT(user_id,job_id) DO UPDATE SET role_id=excluded.role_id,role_title=excluded.role_title`, userID, jobID, role.ID, role.Title)
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not save Target Role"})
		return
	}
	selection := documents.ParseApplicationPackJSON(refs).Selection
	pack := documents.PackAfterSelectionChange(selection)
	_, err = tx.ExecContext(r.Context(), `UPDATE jobs_pending_review SET document_refs_json=?,resume_content_version_id=?,cover_letter_content_version_id=?,resume_path='',cover_letter_path='',prepare_status='' WHERE user_id=? AND job_id=?`, documents.WriteApplicationPackJSON(pack), selection.ResumeVersionID, selection.CoverVersionID, userID, jobID)
	if err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not reset document preparation"})
		return
	}
	if err := tx.Commit(); err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not save Target Role"})
		return
	}
	okMsg(w, "Target Role saved — prepare documents again")
}

func applicationRoleLabel(db *sql.DB, userID, jobID string) (string, string) {
	var id, title string
	_ = db.QueryRow("SELECT role_id,role_title FROM application_target_roles WHERE user_id=? AND job_id=?", userID, jobID).Scan(&id, &title)
	return id, title
}
