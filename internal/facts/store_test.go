package facts

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
)

func fixture(t *testing.T) (*Store, *config.Store, *sql.DB) {
	t.Helper()
	db, err := appdb.Open(filepath.Join(t.TempDir(), "facts.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, user := range []string{"candidate", "other"} {
		_, err = db.Exec(`INSERT INTO users(id,email,password_hash) VALUES(?,?,?)`, user, user+"@fixture.test", "fixture")
		require.NoError(t, err)
	}
	return &Store{DB: db}, config.NewStore(db), db
}

func TestOwnedProjectionIsScopedStaleAfterSavesAndRebuiltFromSources(t *testing.T) {
	s, cfg, _ := fixture(t)
	ctx := context.Background()
	p := domain.ResumeProfile{PersonalInformation: domain.PersonalInformation{Name: "Amina", Phone: "123"}}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	_, err := s.Find(ctx, "candidate", "contact.first_name")
	require.ErrorIs(t, err, ErrProjectionStale, "a saved source marks the projection stale")
	first, err := s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	names, err := s.Find(ctx, "candidate", "contact.first_name")
	require.NoError(t, err)
	require.Len(t, names, 1)
	assert.Equal(t, "candidate", names[0].Owner)
	assert.Equal(t, "Amina", names[0].Value.String)
	_, err = s.Refresh(ctx, "other")
	require.NoError(t, err)
	foreign, err := s.Find(ctx, "other", "contact.first_name")
	require.NoError(t, err)
	assert.Empty(t, foreign, "another user's facts are never returned")
	p.PersonalInformation.Name = "Changed"
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	_, err = s.Find(ctx, "candidate", "contact.first_name")
	require.ErrorIs(t, err, ErrProjectionStale)
	second, err := s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	assert.NotEqual(t, first.SourceRevision, second.SourceRevision)
	names, err = s.Find(ctx, "candidate", "contact.first_name")
	require.NoError(t, err)
	require.Len(t, names, 1)
	assert.Equal(t, "Changed", names[0].Value.String)
	p.PersonalInformation.Name = ""
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	_, err = s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	names, err = s.Find(ctx, "candidate", "contact.first_name")
	require.NoError(t, err)
	assert.Empty(t, names, "a removed fact is gone after the rebuild")
}

func TestOngoingProjectionIsStaleOnTheNextDay(t *testing.T) {
	s, cfg, _ := fixture(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return day }
	require.NoError(t, cfg.Set("candidate", "resume_profile", domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{Company: "A", EmploymentPeriod: "Jan 2021 – Present", SkillsAcquired: []string{"Payroll"}}}}))
	_, err := s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	durations, err := s.Find(ctx, "candidate", "skill.duration")
	require.NoError(t, err)
	require.Len(t, durations, 1)
	assert.Equal(t, 5.0, *durations[0].Value.Numeric)
	day = day.AddDate(0, 0, 1)
	_, err = s.Find(ctx, "candidate", "skill.duration")
	require.ErrorIs(t, err, ErrProjectionStale, "yesterday's projection is rebuilt before use")
	_, err = s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	_, err = s.Find(ctx, "candidate", "skill.duration")
	require.NoError(t, err)
}

func TestSourceSaveRollbackAndConfirmationRevocation(t *testing.T) {
	s, cfg, db := fixture(t)
	ctx := context.Background()
	p := domain.ResumeProfile{Summary: "Original"}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	_, err := s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, cfg.SetTx(ctx, tx, "candidate", "resume_profile", domain.ResumeProfile{Summary: "Uncommitted"}))
	require.NoError(t, tx.Rollback())
	_, err = s.Find(ctx, "candidate", "source.statement")
	require.NoError(t, err, "rolled-back source edits do not mark the projection dirty")
	meaning, _ := json.Marshal(domain.AnswerMeaning{Kind: "fact", Statement: "I can start in two weeks"})
	scope, _ := json.Marshal(domain.AnswerReuseScope{Level: "question"})
	original, _ := json.Marshal(domain.ConfirmedAnswerOriginal{Question: "When can you start?"})
	// Real schema stores a required review relationship. Create its owned row.
	_, err = db.Exec(`INSERT INTO application_answer_reviews(id,user_id,group_key,question,status,profile_revision) VALUES('review','candidate','group','When can you start?','required','rev')`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO confirmed_application_answers(id,user_id,review_id,revision,status,original_json,meaning_json,scope_json) VALUES('confirmation','candidate','review',1,'active',?,?,?)`, string(original), string(meaning), string(scope))
	require.NoError(t, err)
	_, err = s.Find(ctx, "candidate", "source.statement")
	require.ErrorIs(t, err, ErrProjectionStale)
	projection, err := s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	confirmation := scalar(projection, "confirmation", "/confirmed_answers/confirmation/meaning/statement")
	require.NotEmpty(t, confirmation.ID)
	_, err = db.Exec(`UPDATE confirmed_application_answers SET status='revoked',revision=2 WHERE user_id='candidate' AND id='confirmation'`)
	require.NoError(t, err)
	_, err = s.Find(ctx, "candidate", "source.statement")
	require.ErrorIs(t, err, ErrProjectionStale)
	projection, err = s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	assert.Empty(t, scalar(projection, "confirmation", "/confirmed_answers/confirmation/meaning/statement").ID)
}
