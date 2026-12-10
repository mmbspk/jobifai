package facts

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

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

func TestOwnedProjectionSearchAndPreciseDependencyInvalidation(t *testing.T) {
	s, cfg, _ := fixture(t)
	ctx := context.Background()
	p := domain.ResumeProfile{PersonalInformation: domain.PersonalInformation{Name: "Amina", Phone: "123"}, Summary: "Coordinates complex client events"}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	_, err := s.Find(ctx, "candidate", "contact.first_name")
	require.ErrorIs(t, err, ErrProjectionStale)
	first, err := s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	names, err := s.Find(ctx, "candidate", "contact.first_name")
	require.NoError(t, err)
	require.Len(t, names, 1)
	assert.Equal(t, "candidate", names[0].Owner)
	require.NoError(t, s.RecordDependencies(ctx, "candidate", "name-answer", names))
	current, err := s.DependenciesCurrent(ctx, "candidate", "name-answer")
	require.NoError(t, err)
	assert.True(t, current)
	_, err = s.Refresh(ctx, "other")
	require.NoError(t, err)
	foreign, err := s.Search(ctx, "other", "events", 20)
	require.NoError(t, err)
	assert.Empty(t, foreign)
	_, err = s.Find(ctx, "other", "contact.first_name")
	require.NoError(t, err)
	current, err = s.DependenciesCurrent(ctx, "other", "name-answer")
	require.NoError(t, err)
	assert.False(t, current)
	require.Error(t, s.RecordDependencies(ctx, "other", "name-answer", names))
	evidence, err := s.Search(ctx, "candidate", "events", 20)
	require.NoError(t, err)
	require.Len(t, evidence, 1)
	assert.Equal(t, p.Summary, evidence[0].Value.String)
	_, err = s.Search(ctx, "candidate", `\" OR user_id:other`, 20)
	require.NoError(t, err, "search text cannot inject FTS syntax")
	// A source save blocks old uses immediately, but an unrelated phone edit
	// doesn't invalidate the name answer after the deterministic refresh.
	p.PersonalInformation.Phone = "456"
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	current, err = s.DependenciesCurrent(ctx, "candidate", "name-answer")
	require.NoError(t, err)
	assert.False(t, current)
	second, err := s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	assert.NotEqual(t, first.SourceRevision, second.SourceRevision)
	current, err = s.DependenciesCurrent(ctx, "candidate", "name-answer")
	require.NoError(t, err)
	assert.True(t, current)
	_, err = s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	current, err = s.DependenciesCurrent(ctx, "candidate", "name-answer")
	require.NoError(t, err)
	assert.True(t, current, "index-only rebuilds don't pretend facts changed")
	p.PersonalInformation.Name = "Changed"
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	_, err = s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	current, err = s.DependenciesCurrent(ctx, "candidate", "name-answer")
	require.NoError(t, err)
	assert.False(t, current)
	require.ErrorIs(t, s.RecordDependencies(ctx, "candidate", "new-answer", names), ErrProjectionStale, "stale evidence cannot be recorded as current")
	p.PersonalInformation.Name = ""
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	_, err = s.Refresh(ctx, "candidate")
	require.NoError(t, err)
	names, err = s.Find(ctx, "candidate", "contact.first_name")
	require.NoError(t, err)
	assert.Empty(t, names)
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
