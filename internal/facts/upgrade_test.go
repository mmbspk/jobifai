package facts

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
)

// TestPreEpicDatabaseUpgradesWithoutAProfileSave builds a sanitized database at
// the last migration before epic #242 (080) holding every legacy shape at once,
// then upgrades it and answers from the old data without any user action.
func TestPreEpicDatabaseUpgradesWithoutAProfileSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pre-epic.db")
	database, err := appdb.Open(path)
	require.NoError(t, err)
	require.NoError(t, goose.DownTo(database, "migrations", 80))
	for _, user := range []string{"candidate", "dirty", "empty"} {
		_, err = database.Exec(`INSERT INTO users(id,email,password_hash) VALUES(?,?,?)`, user, user+"@fixture.test", "fixture")
		require.NoError(t, err)
	}
	no, yes := false, true
	profile := domain.ResumeProfile{ApplicationDefaults: domain.ApplicationDefaults{
		RequiresSponsorship:       &no,
		FutureRequiresSponsorship: &yes,
		NoticePeriod:              "4 weeks",
		WorkRights:                []domain.ApplicationWorkRight{{Country: "Australia", Status: "Permanent resident", RequiresSponsorship: &no}, {Country: "Germany", Status: "Unknown"}},
		FormAnswers:               map[string]string{"mapping_00000000-0000-0000-0000-000000000001": "Saved answer"},
	}}
	cfg := config.NewStore(database)
	require.NoError(t, cfg.Set("candidate", "resume_profile", profile))
	require.NoError(t, cfg.Set("dirty", "resume_profile", profile))

	// A confirmed permission and a legacy literal without review-revision evidence.
	_, err = database.Exec(`INSERT INTO application_answer_reviews(id,user_id,group_key,question,status,profile_revision) VALUES('r1','candidate','g1','Do you consent to a background check?','required','rev'),('r2','candidate','g2','Notice period','required','rev')`)
	require.NoError(t, err)
	raw := func(v any) string { b, err := json.Marshal(v); require.NoError(t, err); return string(b) }
	permission := literal("Do you consent to a background check?", "Yes")
	permission.Meaning.Kind = "verification_consent"
	permission.Scope = domain.AnswerReuseScope{Level: "question", Employer: "Acme"}
	notice := literal("Notice period", "3 months")
	notice.Meaning.Statement = notice.Original.Answer
	for id, row := range map[string][3]any{"r1": {"permission", permission}, "r2": {"notice", notice}} {
		a := row[1].(domain.ConfirmedApplicationAnswer)
		_, err = database.Exec(`INSERT INTO confirmed_application_answers(id,user_id,review_id,original_json,meaning_json,scope_json) VALUES(?,?,?,?,?,?)`, row[0], "candidate", id, raw(a.Original), raw(a.Meaning), raw(a.Scope))
		require.NoError(t, err)
	}
	require.NoError(t, database.Close())

	database, err = appdb.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	var catalog int
	require.NoError(t, database.QueryRow(`SELECT (SELECT COUNT(*) FROM question_meanings)+(SELECT COUNT(*) FROM question_training_events)+(SELECT COUNT(*) FROM question_training_grants)`).Scan(&catalog))
	require.Zero(t, catalog, "upgrade starts with an empty catalog and no training data")

	s := &Store{DB: database}
	ctx := t.Context()
	_, err = s.Find(ctx, "candidate", "sponsorship.current")
	require.ErrorIs(t, err, ErrProjectionStale, "an absent projection is built on first use, not by a Profile save")
	_, err = s.Refresh(ctx, "candidate")
	require.NoError(t, err)

	current, err := s.Find(ctx, "candidate", "sponsorship.current")
	require.NoError(t, err)
	require.NotEmpty(t, current)
	for _, f := range current {
		if f.Value.Bool != nil {
			require.False(t, *f.Value.Bool, "an explicit false is preserved, not dropped or inverted")
		}
	}
	future, err := s.Find(ctx, "candidate", "sponsorship.future")
	require.NoError(t, err)
	require.NotEmpty(t, future)
	require.True(t, *future[0].Value.Bool)
	rights, err := s.Find(ctx, "candidate", "work_rights.status")
	require.NoError(t, err)
	require.Len(t, rights, 2, "country rights stay separate")

	typed, err := s.Find(ctx, "candidate", "notice")
	require.NoError(t, err)
	var fromConfirmation int
	for _, f := range typed {
		if f.SemanticKey != "" {
			fromConfirmation++
			require.Equal(t, 3., *f.Value.Numeric)
		}
	}
	require.Equal(t, 1, fromConfirmation, "the legacy literal becomes one typed notice fact")
	consent, err := s.Find(ctx, "candidate", "consent")
	require.NoError(t, err)
	require.Empty(t, consent, "a legacy permission never becomes a reusable fact")

	// A dirty projection, as left by an older deployment, rebuilds on demand.
	_, err = s.Refresh(ctx, "dirty")
	require.NoError(t, err)
	_, err = database.Exec(`UPDATE candidate_fact_projections SET dirty=1,projection_version=3 WHERE user_id='dirty'`)
	require.NoError(t, err)
	_, err = s.Find(ctx, "dirty", "sponsorship.current")
	require.ErrorIs(t, err, ErrProjectionStale)
	_, err = s.Refresh(ctx, "dirty")
	require.NoError(t, err)
	rebuilt, err := s.Find(ctx, "dirty", "sponsorship.future")
	require.NoError(t, err)
	require.NotEmpty(t, rebuilt)

	_, err = s.Refresh(ctx, "empty")
	require.NoError(t, err)
	foreign, err := s.Find(ctx, "empty", "sponsorship.current")
	require.NoError(t, err)
	require.Empty(t, foreign, "another owner never sees these facts")

	var legacy, answers string
	require.NoError(t, database.QueryRow(`SELECT value FROM settings WHERE user_id='candidate' AND key='resume_profile'`).Scan(&legacy))
	require.Contains(t, legacy, "mapping_00000000-0000-0000-0000-000000000001")
	require.NoError(t, database.QueryRow(`SELECT original_json FROM confirmed_application_answers WHERE id='notice'`).Scan(&answers))
	require.Equal(t, raw(notice.Original), answers, "upgrade leaves authoritative records untouched")

	require.NoError(t, goose.DownTo(database, "migrations", 80))
	require.NoError(t, database.QueryRow(`SELECT original_json FROM confirmed_application_answers WHERE id='notice'`).Scan(&answers))
	require.Equal(t, raw(notice.Original), answers, "rollback keeps facts and confirmations")
}
