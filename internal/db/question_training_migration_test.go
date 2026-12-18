package db_test

import (
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
)

func TestQuestionTrainingMigrationRollsBackWithoutChangingCatalog(t *testing.T) {
	database, err := appdb.Open(filepath.Join(t.TempDir(), "training-migration.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })

	_, err = database.Exec(`INSERT INTO question_meanings(signature,shape_json,requirement_json,options_json,state)
VALUES('legacy-signature','{"text":"notice period","kind":"text"}','{"concept":"notice"}','[]','verified')`)
	require.NoError(t, err)

	require.NoError(t, goose.DownTo(database, "migrations", 80))
	for _, table := range []string{"question_training_events", "question_training_grants"} {
		var count int
		require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&count))
		require.Zero(t, count, "rollback drops %s", table)
	}

	require.NoError(t, goose.UpTo(database, "migrations", 81))
	var shape, requirement, state string
	require.NoError(t, database.QueryRow(`SELECT shape_json,requirement_json,state FROM question_meanings WHERE signature='legacy-signature'`).Scan(&shape, &requirement, &state))
	require.Equal(t, `{"text":"notice period","kind":"text"}`, shape)
	require.Equal(t, `{"concept":"notice"}`, requirement)
	require.Equal(t, "verified", state)
	var triggerCount int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name='question_training_revoke'`).Scan(&triggerCount))
	require.Equal(t, 1, triggerCount)
}

func TestTrainingConsentRollbackPreservesExternalGrants(t *testing.T) {
	database, err := appdb.Open(filepath.Join(t.TempDir(), "consents.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	_, err = database.Exec(`INSERT INTO users(id,email,password_hash) VALUES ('candidate','candidate@fixture.test','fixture'),('reviewer','reviewer@fixture.test','fixture');
 INSERT INTO question_training_events(id,user_id,metadata) VALUES ('external','candidate','{}'),('local','candidate','{}');
 INSERT INTO question_training_consents(event_id,purpose,receipt_digest) VALUES ('local','qa_metadata_v1',lower(hex(randomblob(32))));
 INSERT INTO question_training_grants(event_id,purpose,receipt_digest,reviewer_id,expires_at)
 SELECT id,'qa_metadata_v1',coalesce(receipt_digest,lower(hex(randomblob(32)))),'reviewer',datetime('now','+1 day')
 FROM question_training_events LEFT JOIN question_training_consents ON event_id=id`)
	require.NoError(t, err)
	_, err = database.Exec("UPDATE question_training_events SET metadata='changed' WHERE id='local'")
	require.Error(t, err)
	require.NoError(t, goose.DownTo(database, "migrations", 81))
	require.NoError(t, goose.UpTo(database, "migrations", 82))
	for id, want := range map[string]bool{"local": true, "external": false} {
		var withdrawn bool
		require.NoError(t, database.QueryRow("SELECT withdrawn_at IS NOT NULL FROM question_training_grants WHERE event_id=?", id).Scan(&withdrawn))
		require.Equal(t, want, withdrawn)
	}
}
