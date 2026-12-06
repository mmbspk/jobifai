package bot

import (
	"context"
	"fmt"
	"github.com/user/jobifai/internal/domain"
)

func (b *Bot) captureTargetRole(ctx context.Context, jobID, keyword string) error {
	if b.cfg.DB == nil {
		return nil
	}
	prefs := b.cfg.Preferences
	prefs.NormalizeTargetRoles()
	id := prefs.TargetRoleForKeyword(keyword)
	if id == "" {
		return nil
	}
	for _, role := range prefs.TargetRoles {
		if role.ID == id {
			_, err := b.cfg.DB.ExecContext(ctx, `INSERT INTO application_target_roles(user_id,job_id,role_id,role_title) VALUES(?,?,?,?) ON CONFLICT(user_id,job_id) DO NOTHING`, b.cfg.UserID, jobID, id, role.Title)
			return err
		}
	}
	return nil
}

func (b *Bot) captureExplicitTargetRole(ctx context.Context, jobID string) error {
	id := domain.TargetRoleIDFromContext(ctx)
	if id == "" {
		return nil
	}
	prefs := b.cfg.Preferences
	prefs.NormalizeTargetRoles()
	for _, role := range prefs.TargetRoles {
		if role.ID == id {
			_, err := b.cfg.DB.ExecContext(ctx, `INSERT INTO application_target_roles(user_id,job_id,role_id,role_title) VALUES(?,?,?,?) ON CONFLICT(user_id,job_id) DO NOTHING`, b.cfg.UserID, jobID, id, role.Title)
			return err
		}
	}
	return fmt.Errorf("selected Target Role is no longer available; choose another role: %w", domain.ErrNotFound)
}
