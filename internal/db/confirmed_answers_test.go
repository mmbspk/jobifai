package db_test

import (
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
)

func TestConfirmedMeaningMigrationKeepsLegacyConfirmationNarrow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meaning-upgrade.db")
	database, err := appdb.Open(path)
	require.NoError(t, err)
	require.NoError(t, goose.DownTo(database, "migrations", 65))
	_, err = database.Exec(`INSERT INTO users(id,email,password_hash) VALUES('candidate','fixture@example.test','fixture'); INSERT INTO application_answer_reviews(id,user_id,group_key,question,status,profile_revision,lifecycle,confirmed_answer) VALUES('review','candidate','group','Consent?','required','profile','resolved','Yes, I consent'); INSERT INTO application_answer_encounters(id,review_id,user_id,question,profile_revision,field_schema_json) VALUES('encounter','review','candidate','Consent?','profile','{"version":1,"type":"select","options":["Yes, I consent","No, I do not consent"]}')`)
	require.NoError(t, err)
	require.NoError(t, database.Close())
	database, err = appdb.Open(path)
	require.NoError(t, err)
	defer func() { _ = database.Close() }()
	var count int
	require.NoError(t, database.QueryRow("SELECT COUNT(*) FROM confirmed_application_answers").Scan(&count))
	require.Zero(t, count, "migration cannot broaden old consent")
	var answer, schema, revision string
	require.NoError(t, database.QueryRow("SELECT r.confirmed_answer,e.field_schema_json,e.confirmed_revision FROM application_answer_reviews r JOIN application_answer_encounters e ON e.review_id=r.id WHERE r.id='review'").Scan(&answer, &schema, &revision))
	require.Equal(t, "Yes, I consent", answer)
	require.Contains(t, schema, "select")
	require.Empty(t, revision)
	require.NoError(t, goose.DownTo(database, "migrations", 65))
	require.NoError(t, database.QueryRow("SELECT confirmed_answer FROM application_answer_reviews WHERE id='review'").Scan(&answer))
	require.Equal(t, "Yes, I consent", answer)
}
