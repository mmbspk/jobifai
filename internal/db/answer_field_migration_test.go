package db_test

import (
	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
	"path/filepath"
	"testing"
)

func TestOriginalAnswerFieldMigrationPreservesExistingRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	database, err := appdb.Open(path)
	require.NoError(t, err)
	// Simulate an existing version-64 install, including an older question.
	_, err = database.Exec(`ALTER TABLE application_answer_encounters DROP COLUMN field_schema_json; DELETE FROM goose_db_version WHERE version_id=65; INSERT INTO users(id,email,password_hash) VALUES('legacy','legacy@fixture.test','fixture'); INSERT INTO settings(user_id,key,value) VALUES('legacy','resume_profile','{"summary":"Preserve me"}'); INSERT INTO application_answer_reviews(id,user_id,group_key,question,status,profile_revision) VALUES('legacy-review','legacy','legacy','Existing question','required','revision'); INSERT INTO application_answer_encounters(id,review_id,user_id,question,profile_revision) VALUES('legacy-encounter','legacy-review','legacy','Existing question','revision');`)
	require.NoError(t, err)
	require.NoError(t, database.Close())
	database, err = appdb.Open(path)
	require.NoError(t, err)
	defer func() { _ = database.Close() }()
	var question, schema, profile string
	require.NoError(t, database.QueryRow(`SELECT question,field_schema_json FROM application_answer_encounters WHERE id='legacy-encounter'`).Scan(&question, &schema))
	require.Equal(t, "Existing question", question)
	require.Empty(t, schema)
	require.NoError(t, database.QueryRow(`SELECT value FROM settings WHERE user_id='legacy' AND key='resume_profile'`).Scan(&profile))
	require.Equal(t, `{"summary":"Preserve me"}`, profile)
}
