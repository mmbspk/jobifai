package documents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/user/jobifai/internal/domain"
)

// ApplicationTargetRole follows persisted discovery identity; a removed role
// retains its history label and has no current role-default attachments.
func (s *Service) ApplicationTargetRole(ctx context.Context, userID, jobID string) (*domain.TargetRole, error) {
	var role domain.TargetRole
	err := s.Store.db.QueryRowContext(ctx, "SELECT role_id,role_title FROM application_target_roles WHERE user_id=? AND job_id=?", userID, jobID).Scan(&role.ID, &role.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var raw string
	err = s.Store.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE user_id=? AND key='work_preferences'", userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return &role, nil
	}
	if err != nil {
		return nil, err
	}
	var prefs domain.WorkPreferences
	if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
		return nil, err
	}
	prefs.NormalizeTargetRoles()
	for _, current := range prefs.TargetRoles {
		if current.ID == role.ID {
			return &current, nil
		}
	}
	return &role, nil
}
