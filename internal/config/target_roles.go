package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/user/jobifai/internal/domain"
)

var ErrTargetRoleConflict = errors.New("target roles changed — reload before saving")
var ErrTargetRoleLimit = errors.New("target role limit reached for your membership")
var ErrTargetRoleInvalid = errors.New("invalid target role")

func roleMembership(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, userID string) (string, int, bool, error) {
	plan, status := domain.QuotaPlanTrial, ""
	expired, unlimited := false, false
	err := q.QueryRowContext(ctx, `SELECT COALESCE(q.plan, 'trial'), COALESCE(q.stripe_subscription_status, ''),
  COALESCE(q.plan = 'trial' AND datetime(q.trial_ends_at) <= datetime('now'), 0),
  (u.is_admin = 1 OR u.is_tester = 1)
  FROM users u LEFT JOIN user_quota q ON q.user_id = u.id WHERE u.id = ?`, userID).Scan(&plan, &status, &expired, &unlimited)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.QuotaPlanTrial, 2, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	if unlimited {
		return plan, 0, true, nil
	}
	limit := domain.TargetRoleLimit(plan)
	if expired || ((plan == domain.QuotaPlanStarter || plan == domain.QuotaPlanPro) && status != "" && status != "active" && status != "trialing" && status != "past_due") {
		limit = 0
	}
	return plan, limit, false, nil
}

func (s *Store) decoratePreferences(ctx context.Context, userID string, p *domain.WorkPreferences) error {
	p.NormalizeTargetRoles()
	p.TargetRolesRevision = domain.TargetRolesRevision(p.TargetRoles)
	plan, limit, unlimited, err := roleMembership(ctx, s.db, userID)
	p.TargetRolePlan, p.TargetRoleLimit = plan, limit
	p.TargetRoleUnlimited = unlimited
	return err
}

// Take the write lock before reading so concurrent preference saves, uploads,
// imports and document deletion cannot lose each other's changes.
func (s *Store) lockPreferences(ctx context.Context, tx *sql.Tx, userID string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO settings(user_id,key,value) VALUES(?,'work_preferences','{}')
 ON CONFLICT(user_id,key) DO UPDATE SET value=settings.value`, userID)
	return err
}
func (s *Store) savePreferencesTx(ctx context.Context, tx *sql.Tx, userID string, p domain.WorkPreferences) error {
	if err := s.lockPreferences(ctx, tx, userID); err != nil {
		return err
	}
	var current domain.WorkPreferences
	if err := s.GetTx(ctx, tx, userID, "work_preferences", &current); err != nil {
		return err
	}
	current.NormalizeTargetRoles()
	if p.TargetRoles == nil {
		// Legacy callers edit positions. Preserve document choices for unchanged titles.
		p.NormalizeTargetRoles()
		for i := range p.TargetRoles {
			for _, old := range current.TargetRoles {
				if domain.RoleTitleKey(old.Title) == domain.RoleTitleKey(p.TargetRoles[i].Title) {
					p.TargetRoles[i] = old
					break
				}
			}
		}
	} else if len(current.TargetRoles) > 0 && p.TargetRolesRevision != domain.TargetRolesRevision(current.TargetRoles) {
		return ErrTargetRoleConflict
	}
	ids, titles := map[string]bool{}, map[string]bool{}
	previous := map[string]domain.TargetRole{}
	for _, role := range current.TargetRoles {
		previous[role.ID] = role
	}
	newRoles := 0
	for i := range p.TargetRoles {
		role := &p.TargetRoles[i]
		role.Title = strings.Join(strings.Fields(role.Title), " ")
		key := domain.RoleTitleKey(role.Title)
		if role.ID == "" || len(role.ID) > 100 || key == "" || len([]rune(role.Title)) > 120 || ids[role.ID] || titles[key] {
			return ErrTargetRoleInvalid
		}
		ids[role.ID], titles[key] = true, true
		if old, ok := previous[role.ID]; ok {
			// Attachments have their own atomic endpoint; stale generic saves never replace them.
			role.ResumeVersionID, role.CoverVersionID = old.ResumeVersionID, old.CoverVersionID
		} else {
			newRoles++
			if role.ResumeVersionID != "" || role.CoverVersionID != "" {
				return ErrTargetRoleInvalid
			}
		}
	}
	_, limit, unlimited, err := roleMembership(ctx, tx, userID)
	if err != nil {
		return err
	}
	if !unlimited && newRoles > 0 && len(p.TargetRoles) > limit {
		return ErrTargetRoleLimit
	}
	p.NormalizeTargetRoles()
	p.Normalize()
	p.TargetRoleLimit, p.TargetRolePlan, p.TargetRolesRevision = 0, "", ""
	p.TargetRoleUnlimited = false
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE settings SET value=? WHERE user_id=? AND key='work_preferences'`, string(raw), userID)
	return err
}

func (s *Store) savePreferences(userID string, p domain.WorkPreferences) error {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.savePreferencesTx(context.Background(), tx, userID, p); err != nil {
		return err
	}
	return tx.Commit()
}

// SetRoleAttachment validates the active document and updates only one slot.
// expected protects against a generation completion or upload racing a newer choice.
func (s *Store) SetRoleAttachment(ctx context.Context, userID, roleID, kind, versionID string, expected *string) error {
	if kind != "resume" && kind != "cover_letter" {
		return ErrTargetRoleInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.lockPreferences(ctx, tx, userID); err != nil {
		return err
	}
	var p domain.WorkPreferences
	if err := s.GetTx(ctx, tx, userID, "work_preferences", &p); err != nil {
		return err
	}
	p.NormalizeTargetRoles()
	index := -1
	for i, role := range p.TargetRoles {
		if role.ID == roleID {
			index = i
			break
		}
	}
	if index < 0 {
		return domain.ErrNotFound
	}
	slot := &p.TargetRoles[index].ResumeVersionID
	if kind == "cover_letter" {
		slot = &p.TargetRoles[index].CoverVersionID
	}
	if expected != nil && *slot != *expected && *slot != versionID {
		return ErrTargetRoleConflict
	}
	if versionID != "" {
		var docKind, contentKind, content, source string
		err := tx.QueryRowContext(ctx, `SELECT d.kind,v.content_kind,v.content_json,v.source FROM document_content_versions v
   JOIN user_documents d ON d.id=v.document_id AND d.user_id=v.user_id
   WHERE v.id=? AND v.user_id=? AND d.deleted_at IS NULL`, versionID, userID).Scan(&docKind, &contentKind, &content, &source)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return err
		}
		if docKind != kind && (kind != "resume" || docKind != "original_upload") {
			return ErrTargetRoleInvalid
		}
		if kind == "cover_letter" && source == "job_cover" {
			return fmt.Errorf("%w: save a reusable general cover letter before attaching it to a role", ErrTargetRoleInvalid)
		}
		if kind == "cover_letter" && contentKind == "cover_text" {
			var c struct {
				Body string `json:"body"`
			}
			if err := json.Unmarshal([]byte(content), &c); err != nil {
				return err
			}
			if err := domain.ValidateReusableCover(c.Body); err != nil {
				return fmt.Errorf("%w: %s", ErrTargetRoleInvalid, err)
			}
		}
	}
	*slot = versionID
	p.TargetRoleLimit, p.TargetRolePlan, p.TargetRolesRevision = 0, "", ""
	p.TargetRoleUnlimited = false
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE settings SET value=? WHERE user_id=? AND key='work_preferences'`, string(raw), userID); err != nil {
		return err
	}
	return tx.Commit()
}
