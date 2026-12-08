// Package config provides a simple SQLite-backed key/value store for
// persisting application settings as JSON blobs, scoped per user.
package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
)

// Store is a SQLite-backed key/value store. Values are JSON-encoded.
// All operations are scoped to a user_id.
type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// GetTx reads a setting using the transaction that will update it. This keeps
// profile answers and their reviewed form bindings consistent on partial failure.
func (s *Store) GetTx(ctx context.Context, tx *sql.Tx, userID, key string, dst any) error {
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE user_id = ? AND key = ?", userID, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("config get %q: %w", key, err)
	}
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		return err
	}
	if p, ok := dst.(*domain.WorkPreferences); ok {
		p.NormalizeTargetRoles()
		p.TargetRolesRevision = domain.TargetRolesRevision(p.TargetRoles)
		plan, limit, unlimited, err := roleMembership(ctx, tx, userID)
		p.TargetRolePlan, p.TargetRoleLimit = plan, limit
		p.TargetRoleUnlimited = unlimited
		return err
	}
	return nil
}

var ErrNotFound = fmt.Errorf("config: key not found: %w", domain.ErrNotFound)

// Get decodes the value stored at (userID, key) into dst (must be a pointer).
func (s *Store) Get(userID, key string, dst any) error {
	return s.GetContext(context.Background(), userID, key, dst)
}

// GetContext preserves request cancellation for both the setting and its
// membership metadata. Get remains available for existing background callers.
func (s *Store) GetContext(ctx context.Context, userID, key string, dst any) error {
	var raw string
	err := s.db.QueryRowContext(ctx,
		"SELECT value FROM settings WHERE user_id = ? AND key = ?", userID, key,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		if p, ok := dst.(*domain.WorkPreferences); ok {
			if err := s.decoratePreferences(ctx, userID, p); err != nil {
				return err
			}
		}
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("config get %q: %w", key, err)
	}
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		return fmt.Errorf("config unmarshal %q: %w", key, err)
	}
	if p, ok := dst.(*domain.WorkPreferences); ok {
		return s.decoratePreferences(ctx, userID, p)
	}
	return nil
}

// SetTx upserts a setting within an existing transaction.
func (s *Store) SetTx(ctx context.Context, tx *sql.Tx, userID, key string, src any) error {
	if key == "work_preferences" {
		if p, ok := src.(domain.WorkPreferences); ok {
			return s.savePreferencesTx(ctx, tx, userID, p)
		}
		if p, ok := src.(*domain.WorkPreferences); ok {
			return s.savePreferencesTx(ctx, tx, userID, *p)
		}
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return fmt.Errorf("config marshal %q: %w", key, err)
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO settings(user_id, key, value) VALUES(?,?,?)
		 ON CONFLICT(user_id, key) DO UPDATE SET value=excluded.value`,
		userID, key, string(raw),
	)
	if err != nil {
		return fmt.Errorf("config set %q: %w", key, err)
	}
	return nil
}

// Set JSON-encodes src and upserts it at (userID, key).
func (s *Store) Set(userID, key string, src any) error {
	if key == "work_preferences" {
		if p, ok := src.(domain.WorkPreferences); ok {
			return s.savePreferences(userID, p)
		}
		if p, ok := src.(*domain.WorkPreferences); ok {
			return s.savePreferences(userID, *p)
		}
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return fmt.Errorf("config marshal %q: %w", key, err)
	}
	_, err = db.ExecWithRetry(s.db,
		`INSERT INTO settings(user_id, key, value) VALUES(?,?,?)
		 ON CONFLICT(user_id, key) DO UPDATE SET value=excluded.value`,
		userID, key, string(raw),
	)
	if err != nil {
		return fmt.Errorf("config set %q: %w", key, err)
	}
	return nil
}

// GetContext uses a context-aware reader when available without requiring old
// ConfigStore implementations and test stubs to change their interface.
func GetContext(ctx context.Context, store interface {
	Get(string, string, any) error
}, userID, key string, dst any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if reader, ok := store.(interface {
		GetContext(context.Context, string, string, any) error
	}); ok {
		return reader.GetContext(ctx, userID, key, dst)
	}
	return store.Get(userID, key, dst)
}
