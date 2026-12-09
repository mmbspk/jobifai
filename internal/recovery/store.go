package recovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

type DBStore struct{ DB *sql.DB }

func (s *DBStore) Lookup(ctx context.Context, scope Scope, signature string) ([]Method, error) {
	if s == nil || s.DB == nil {
		return nil, nil
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT id,user_id,scope_key,layout_signature,version,definition_json,verified_at FROM automation_recovery_methods WHERE user_id=? AND scope_key=? AND layout_signature=? AND state='active' AND verification_kind='independent_structure_v1' ORDER BY verified_at DESC", scope.UserID, scope.Key(), signature)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Method
	for rows.Next() {
		var m Method
		var raw, at string
		if err = rows.Scan(&m.ID, &m.UserID, &m.ScopeKey, &m.Signature, &m.Version, &raw, &at); err != nil {
			return nil, err
		}
		m.Definition = json.RawMessage(raw)
		m.VerifiedAt, err = time.Parse(time.RFC3339Nano, at)
		if err != nil || m.Version != 1 || !json.Valid(m.Definition) || len(m.Definition) > 32768 {
			continue
		}
		expected := newMethod(scope, signature, m.Definition)
		if m.ID != expected.ID || m.UserID != scope.UserID {
			continue
		}
		m.seal = methodSeal(m)
		if validMethod(m) {
			out = append(out, m)
		}
	}
	return out, rows.Err()
}
func (s *DBStore) SaveVerified(ctx context.Context, m Method) error {
	if !validMethod(m) || m.UserID == "" {
		return Fail(InvalidPlan, nil)
	}
	if s == nil || s.DB == nil {
		return fmt.Errorf("recovery method database unavailable")
	}
	result, err := s.DB.ExecContext(ctx, "INSERT INTO automation_recovery_methods(id,user_id,scope_key,layout_signature,version,definition_json,verification_kind,verified_at,state) VALUES(?,?,?,?,?,?,'independent_structure_v1',?,'active') ON CONFLICT(id) DO UPDATE SET state='active',failure_code='',verified_at=excluded.verified_at,updated_at=CURRENT_TIMESTAMP WHERE automation_recovery_methods.user_id=excluded.user_id", m.ID, m.UserID, m.ScopeKey, m.Signature, m.Version, string(m.Definition), m.VerifiedAt.Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err == nil && rows == 0 {
		return fmt.Errorf("recovery method ownership conflict")
	}
	return err
}
func (s *DBStore) Invalidate(ctx context.Context, scope Scope, id string, code Code) error {
	if s == nil || s.DB == nil {
		return fmt.Errorf("recovery method database unavailable")
	}
	_, err := s.DB.ExecContext(ctx, "UPDATE automation_recovery_methods SET state='invalidated',failure_code=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND user_id=? AND scope_key=?", string(code), id, scope.UserID, scope.Key())
	return err
}

type MemoryStore struct {
	mu      sync.Mutex
	methods map[string]Method
}

func (s *MemoryStore) Lookup(ctx context.Context, scope Scope, signature string) ([]Method, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Method
	for _, m := range s.methods {
		if m.UserID == scope.UserID && m.ScopeKey == scope.Key() && m.Signature == signature {
			m.Definition = append(json.RawMessage(nil), m.Definition...)
			out = append(out, m)
		}
	}
	return out, nil
}
func (s *MemoryStore) SaveVerified(ctx context.Context, m Method) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validMethod(m) {
		return Fail(InvalidPlan, nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.methods == nil {
		s.methods = map[string]Method{}
	}
	m.Definition = append(json.RawMessage(nil), m.Definition...)
	s.methods[m.ID] = m
	return nil
}
func (s *MemoryStore) Invalidate(ctx context.Context, scope Scope, id string, _ Code) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.methods[id]; ok && m.UserID == scope.UserID && m.ScopeKey == scope.Key() {
		delete(s.methods, id)
	}
	return nil
}
