package recovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
)

func migratedRecoveryDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recovery.sqlite")
	database, err := appdb.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	_, err = database.Exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,?)", fixtureScope().UserID, "recovery-fixture@example.test", "fixture")
	require.NoError(t, err)
	return database, path
}
func eachStore(t *testing.T, run func(*testing.T, Store)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) { run(t, &MemoryStore{}) })
	t.Run("migrated SQLite", func(t *testing.T) { database, _ := migratedRecoveryDB(t); run(t, &DBStore{DB: database}) })
}

func TestStoreMethodsAreUserStageOriginAndLayoutScoped(t *testing.T) {
	eachStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		scope := fixtureScope()
		method := newMethod(scope, "layout-cards", json.RawMessage(`{"Method":"cards"}`))
		require.NoError(t, store.SaveVerified(ctx, method))
		for _, test := range []struct {
			name   string
			change func(*Scope)
		}{{"another user", func(s *Scope) { s.UserID = "other" }}, {"listing stage", func(s *Scope) { s.Stage = Listing }}, {"form stage", func(s *Scope) { s.Stage = Form }}, {"another origin", func(s *Scope) { s.Origin = "https://au.seek.com" }}, {"another platform", func(s *Scope) { s.Platform = "linkedin"; s.Origin = "https://www.linkedin.com" }}} {
			t.Run(test.name, func(t *testing.T) {
				other := scope
				test.change(&other)
				found, err := store.Lookup(ctx, other, "layout-cards")
				require.NoError(t, err)
				require.Empty(t, found)
			})
		}
		found, err := store.Lookup(ctx, scope, "another-layout")
		require.NoError(t, err)
		require.Empty(t, found)
		scope.RunID, scope.AttemptID = "later-run", "later-attempt"
		found, err = store.Lookup(ctx, scope, "layout-cards")
		require.NoError(t, err)
		require.Len(t, found, 1)
		require.Equal(t, method.ID, found[0].ID)
		require.NoError(t, store.Invalidate(ctx, scope, method.ID, NoProgress))
		found, err = store.Lookup(ctx, scope, "layout-cards")
		require.NoError(t, err)
		require.Empty(t, found)
	})
}

func TestStoreInvalidationCannotCrossUserOrStage(t *testing.T) {
	eachStore(t, func(t *testing.T, store Store) {
		scope := fixtureScope()
		method := newMethod(scope, "layout", json.RawMessage(`{"Method":"cards"}`))
		require.NoError(t, store.SaveVerified(t.Context(), method))
		for _, other := range []Scope{{Stage: scope.Stage, Platform: scope.Platform, Origin: scope.Origin, UserID: "another"}, {Stage: Form, Platform: scope.Platform, Origin: scope.Origin, UserID: scope.UserID}} {
			require.NoError(t, store.Invalidate(t.Context(), other, method.ID, Rejected))
			found, err := store.Lookup(t.Context(), scope, "layout")
			require.NoError(t, err)
			require.Len(t, found, 1)
		}
	})
}

func TestDBStoreAccountOwnershipAndDeletion(t *testing.T) {
	database, _ := migratedRecoveryDB(t)
	store := &DBStore{DB: database}
	scope := fixtureScope()
	require.NoError(t, store.SaveVerified(t.Context(), newMethod(scope, "layout", json.RawMessage(`{"Method":"cards"}`))))
	var owner string
	require.NoError(t, database.QueryRow("SELECT user_id FROM automation_recovery_methods WHERE user_id=?", scope.UserID).Scan(&owner))
	require.Equal(t, scope.UserID, owner)
	other := scope
	other.UserID = "not-an-account"
	require.Error(t, store.SaveVerified(t.Context(), newMethod(other, "layout", json.RawMessage(`{"Method":"cards"}`))), "a cache must not survive account deletion by creating an orphan")
	_, err := database.Exec("DELETE FROM users WHERE id=?", scope.UserID)
	require.NoError(t, err)
	var count int
	require.NoError(t, database.QueryRow("SELECT COUNT(*) FROM automation_recovery_methods").Scan(&count))
	require.Zero(t, count)
}

func TestStoreRejectsForgedOrMutatedVerifiedMethod(t *testing.T) {
	eachStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		scope := fixtureScope()
		valid := newMethod(scope, "layout-cards", json.RawMessage(`{"Method":"cards"}`))
		for _, test := range []struct {
			name   string
			mutate func(*Method)
		}{{"forged ID", func(m *Method) { m.ID = "forged" }}, {"changed scope", func(m *Method) { m.ScopeKey = "other-user" }}, {"changed layout", func(m *Method) { m.Signature = "other-layout" }}, {"changed definition", func(m *Method) { m.Definition = json.RawMessage(`{"Method":"foreign-control"}`) }}, {"changed verification time", func(m *Method) { m.VerifiedAt = m.VerifiedAt.Add(time.Second) }}, {"unknown version", func(m *Method) { m.Version = 2 }}, {"unsealed", func(m *Method) { m.seal = [32]byte{} }}} {
			t.Run(test.name, func(t *testing.T) {
				mutated := valid
				test.mutate(&mutated)
				require.Equal(t, InvalidPlan, ErrorCode(store.SaveVerified(ctx, mutated)))
				methods, err := store.Lookup(ctx, scope, "layout-cards")
				require.NoError(t, err)
				require.Empty(t, methods)
			})
		}
		// Model JSON or a plain public Method cannot manufacture its private proof.
		raw, err := json.Marshal(valid)
		require.NoError(t, err)
		var forged Method
		require.NoError(t, json.Unmarshal(raw, &forged))
		require.Equal(t, InvalidPlan, ErrorCode(store.SaveVerified(ctx, forged)))
		require.NoError(t, store.SaveVerified(ctx, valid))
		methods, err := store.Lookup(ctx, scope, "layout-cards")
		require.NoError(t, err)
		require.Len(t, methods, 1)
	})
}

func TestStoreCopiesDefinitionAtSaveAndLookupBoundaries(t *testing.T) {
	eachStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		scope := fixtureScope()
		method := newMethod(scope, "layout-cards", json.RawMessage(`{"Method":"cards"}`))
		require.NoError(t, store.SaveVerified(ctx, method))
		method.Definition[0] = '['
		first, err := store.Lookup(ctx, scope, "layout-cards")
		require.NoError(t, err)
		require.Len(t, first, 1)
		require.True(t, validMethod(first[0]))
		first[0].Definition[0] = '['
		second, err := store.Lookup(ctx, scope, "layout-cards")
		require.NoError(t, err)
		require.Len(t, second, 1)
		require.True(t, validMethod(second[0]))
		require.JSONEq(t, `{"Method":"cards"}`, string(second[0].Definition))
	})
}

func TestDBStorePersistsVerifiedEngineOutcomeAcrossReopen(t *testing.T) {
	database, path := migratedRecoveryDB(t)
	scope := fixtureScope()
	store := &DBStore{DB: database}
	adapter := newFixtureAdapter()
	model := &fixtureModel{}
	cold, err := (Engine{Store: store, Model: model}).Recover(t.Context(), Request{Scope: scope}, adapter)
	require.NoError(t, err)
	require.True(t, cold.Metrics.Learned)
	var count int
	require.NoError(t, database.QueryRow("SELECT count(*) FROM automation_recovery_methods WHERE state='active' AND verification_kind='independent_structure_v1'").Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, database.Close())
	reopened, err := appdb.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	scope.RunID, scope.AttemptID = "after-restart", "new-attempt"
	warm, err := (Engine{Store: &DBStore{DB: reopened}}).Recover(t.Context(), Request{Scope: scope}, adapter)
	require.NoError(t, err)
	require.Equal(t, cold.MethodID, warm.MethodID)
	require.Equal(t, 1, warm.Metrics.MethodHits)
	require.Contains(t, string(warm.Evidence.Output), "listing-2")
	require.Zero(t, warm.Metrics.Proposals)
}

func TestDBStoreCorruptOrUnverifiedRowsCannotActivateMethod(t *testing.T) {
	for _, test := range []struct {
		name, update string
		arg          any
	}{{"definition mutation", "UPDATE automation_recovery_methods SET definition_json=?", `{"Method":"foreign-control"}`}, {"forged id", "UPDATE automation_recovery_methods SET id=?", "forged"}, {"unknown verifier", "UPDATE automation_recovery_methods SET verification_kind=?", "model_claimed_success"}, {"invalid verification time", "UPDATE automation_recovery_methods SET verified_at=?", "not-a-date"}, {"unknown version", "UPDATE automation_recovery_methods SET version=?", 2}} {
		t.Run(test.name, func(t *testing.T) {
			database, _ := migratedRecoveryDB(t)
			store := &DBStore{DB: database}
			scope := fixtureScope()
			method := newMethod(scope, "layout-cards", json.RawMessage(`{"Method":"cards"}`))
			require.NoError(t, store.SaveVerified(t.Context(), method))
			_, err := database.Exec(test.update, test.arg)
			require.NoError(t, err)
			methods, err := store.Lookup(t.Context(), scope, "layout-cards")
			require.NoError(t, err)
			require.Empty(t, methods)
		})
	}
}

type injectingStore struct {
	methods []Method
	saves   int
}

func (s *injectingStore) Lookup(context.Context, Scope, string) ([]Method, error) {
	return s.methods, nil
}
func (s *injectingStore) SaveVerified(_ context.Context, m Method) error {
	if !validMethod(m) {
		return Fail(InvalidPlan, nil)
	}
	s.saves++
	return nil
}
func (s *injectingStore) Invalidate(context.Context, Scope, string, Code) error { return nil }
func TestEngineIgnoresForgedAndMutatedMethodsBeforeBinding(t *testing.T) {
	scope := fixtureScope()
	valid := newMethod(scope, "layout-cards", json.RawMessage(`{"Method":"cards"}`))
	mutated := valid
	mutated.Definition = json.RawMessage(`{"Method":"foreign-control"}`)
	forged := valid
	forged.seal = [32]byte{}
	store := &injectingStore{methods: []Method{mutated, forged}}
	adapter := newFixtureAdapter()
	model := &fixtureModel{}
	result, err := (Engine{Store: store, Model: model}).Recover(t.Context(), Request{Scope: scope}, adapter)
	require.NoError(t, err)
	require.Zero(t, adapter.binds)
	require.Zero(t, result.Metrics.MethodHits)
	require.Equal(t, 1, model.proposals)
	require.Equal(t, 1, model.verifications)
	require.Equal(t, 1, adapter.executions)
	require.Equal(t, 1, store.saves)
}
