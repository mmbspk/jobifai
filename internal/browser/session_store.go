package browser

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
)

// SessionStore persists and retrieves encrypted platform cookies and SPA storage
// from the platform_sessions SQLite table, scoped per user.
type SessionStore struct {
	db      *sql.DB
	secrets interface {
		Set(userID, key, value string) error
		Get(userID, key string) (string, error)
		Delete(userID, key string) error
	}
}

func NewSessionStore(db *sql.DB, secrets interface {
	Set(userID, key, value string) error
	Get(userID, key string) (string, error)
	Delete(userID, key string) error
}) *SessionStore {
	return &SessionStore{db: db, secrets: secrets}
}

// ErrSessionNotFound is returned when no session exists for a platform.
var ErrSessionNotFound = fmt.Errorf("session: not found: %w", domain.ErrSessionNotFound)

const sessionKeyPrefix = "session:"

// Save encrypts serialized session bytes and upserts the session row for the user.
func (s *SessionStore) Save(userID, platform, loginMethod string, cookies []byte) error {
	// Cookie refreshes must not discard a previously captured SPA session.
	if platform == "seek" && loginMethod == "session" && strings.HasPrefix(strings.TrimSpace(string(cookies)), "[") {
		state, err := UnmarshalSession(cookies)
		if err != nil {
			return err
		}
		previous, err := s.LoadState(userID, platform)
		if err != nil && !errors.Is(err, ErrSessionNotFound) {
			return err
		}
		state.LocalStorage = previous.LocalStorage
		cookies, err = json.Marshal(state)
		if err != nil {
			return err
		}
	}
	if err := s.secrets.Set(userID, sessionKeyPrefix+platform, string(cookies)); err != nil {
		return fmt.Errorf("session save: encrypt: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := db.ExecWithRetry(s.db,
		`INSERT INTO platform_sessions(user_id, platform, cookies_json, login_method, created_at, updated_at)
		 VALUES(?,?,?,?,?,?)
		 ON CONFLICT(user_id, platform) DO UPDATE SET
		   cookies_json=excluded.cookies_json,
		   login_method=excluded.login_method,
		   updated_at=excluded.updated_at`,
		userID, platform, "encrypted", loginMethod, now, now,
	)
	return err
}

// parseTimestamp parses a stored timestamp string, accepting RFC3339Nano for
// new rows and RFC3339 for existing rows written before the precision upgrade.
func parseTimestamp(s string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// Status returns metadata for the platform session, or ErrSessionNotFound.
func (s *SessionStore) Status(userID, platform string) (*domain.PlatformSession, error) {
	var p domain.PlatformSession
	var loginMethod, createdStr, updatedStr string
	err := s.db.QueryRow(
		`SELECT platform, login_method, created_at, updated_at FROM platform_sessions
		 WHERE user_id = ? AND platform = ?`,
		userID, platform,
	).Scan(&p.Platform, &loginMethod, &createdStr, &updatedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	p.LoginMethod = domain.LoginMethod(loginMethod)
	p.CreatedAt = parseTimestamp(createdStr)
	p.UpdatedAt = parseTimestamp(updatedStr)
	p.HasSession = true
	return &p, nil
}

// Load decrypts and returns cookies for a user+platform pair.
func (s *SessionStore) Load(userID, platform string) ([]Cookie, error) {
	state, err := s.LoadState(userID, platform)
	return state.Cookies, err
}

func (s *SessionStore) LoadState(userID, platform string) (SessionState, error) {
	if _, err := s.Status(userID, platform); err != nil {
		return SessionState{}, err
	}
	raw, err := s.secrets.Get(userID, sessionKeyPrefix+platform)
	if err != nil {
		return SessionState{}, fmt.Errorf("session load: decrypt: %w", err)
	}
	return UnmarshalSession([]byte(raw))
}

// Delete removes the session and its encrypted cookies for the user+platform.
func (s *SessionStore) Delete(userID, platform string) error {
	res, err := db.ExecWithRetry(s.db,
		"DELETE FROM platform_sessions WHERE user_id = ? AND platform = ?", userID, platform,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrSessionNotFound
	}
	_ = s.secrets.Delete(userID, sessionKeyPrefix+platform)
	return nil
}
