package documents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/user/jobifai/internal/domain"
)

// DeleteDocument removes a document from the user's saved library. Immutable
// versions remain addressable for application history and frozen review packs.
// Active lists (and any limit based on them) exclude these documents immediately.
func (s *Service) DeleteDocument(ctx context.Context, userID, documentID string) error {
	return s.withWork(ctx, userID, func() error {
		return s.Store.DeleteDocument(ctx, userID, documentID)
	})
}

func (s *Store) DeleteDocument(ctx context.Context, userID, documentID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Taking the write lock first and checking the owner in this UPDATE prevents
	// cross-user deletion and makes retries safe without resetting the timestamp.
	result, err := tx.ExecContext(ctx, `UPDATE user_documents SET deleted_at = COALESCE(deleted_at, datetime('now')) WHERE id = ? AND user_id = ?`, documentID, userID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM user_document_defaults WHERE user_id = ? AND content_version_id IN
		(SELECT id FROM document_content_versions WHERE document_id = ? AND user_id = ?)`, userID, documentID, userID)
	if err != nil {
		return err
	}
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE user_id=? AND key='work_preferences'", userID).Scan(&raw); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if raw != "" {
		var prefs domain.WorkPreferences
		if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
			return err
		}
		prefs.NormalizeTargetRoles()
		rows, err := tx.QueryContext(ctx, "SELECT id FROM document_content_versions WHERE document_id=? AND user_id=?", documentID, userID)
		if err != nil {
			return err
		}
		ids := map[string]bool{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
			ids[id] = true
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
		for i := range prefs.TargetRoles {
			role := &prefs.TargetRoles[i]
			if ids[role.ResumeVersionID] {
				role.ResumeVersionID = ""
			}
			if ids[role.CoverVersionID] {
				role.CoverVersionID = ""
			}
		}
		updated, err := json.Marshal(prefs)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE settings SET value=? WHERE user_id=? AND key='work_preferences'", string(updated), userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
