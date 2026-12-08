package bot

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
)

type refusingWorkGuard struct{ err error }

func (g refusingWorkGuard) BeginWork(context.Context, string) error { return g.err }
func (g refusingWorkGuard) EndWork(string)                          {}
func TestManager_PrepareAndApplyAcquireRetentionGuardBeforeWork(t *testing.T) {
	blocked := errors.New("retention guard canceled")
	m := &Manager{submitWorkGuard: refusingWorkGuard{blocked}}
	require.ErrorIs(t, m.PrepareReviewDocuments(context.Background(), "u", "j", "prep1"), blocked)
	_, err := m.ApplyFromURL(context.Background(), "u", "https://www.linkedin.com/jobs/view/123456789", "", false)
	require.ErrorIs(t, err, blocked)
	require.ErrorIs(t, m.runSubmit(context.Background(), "u", SubmitRequest{}), blocked)
}

func TestAutomaticApply_AcquiresGuardBeforeOpeningPlatform(t *testing.T) {
	for _, guardErr := range []error{context.Canceled, context.DeadlineExceeded, errors.New("retention unavailable")} {
		for _, platform := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
			t.Run(string(platform)+"/"+guardErr.Error(), func(t *testing.T) {
				database := openMappingDB(t)
				b := New(Config{DB: database, UserID: "__default__", Platform: platform, Documents: &documents.Service{WorkGuard: refusingWorkGuard{guardErr}}})
				if platform == domain.PlatformLinkedIn {
					require.False(t, b.submitEasyApply(t.Context(), nil, linkedInJob{}, nil, 0, "", nil, llm.UsageSnapshot{}))
				} else {
					require.Equal(t, seekSubmitHeld, b.submitSeekApplication(t.Context(), nil, seekJob{}, nil, 0, "", nil, llm.UsageSnapshot{}))
				}
				require.NoError(t, t.Context().Err(), "a denied work guard is distinct from a locally expired browser wait")
				require.True(t, b.stopped(t.Context()), "no application may proceed without protected document references")
				require.Equal(t, "automation recovery hold: document_work_guard_denied", b.automaticStopReason)
				var outcome, stage string
				require.NoError(t, database.QueryRow("SELECT outcome,stage FROM apply_attempts WHERE user_id=?", b.cfg.UserID).Scan(&outcome, &stage))
				expectedOutcome := classifyApplyOutcome(guardErr)
				if !errors.Is(guardErr, context.Canceled) && !errors.Is(guardErr, context.DeadlineExceeded) {
					expectedOutcome = OutcomeBlocked
				}
				require.Equal(t, string(expectedOutcome), outcome)
				require.Equal(t, "recovery_hold", stage)
				var skipped, applied int
				require.NoError(t, database.QueryRow("SELECT count(*) FROM jobs_skipped WHERE user_id=?", b.cfg.UserID).Scan(&skipped))
				require.NoError(t, database.QueryRow("SELECT count(*) FROM jobs_applied WHERE user_id=?", b.cfg.UserID).Scan(&applied))
				// Denied work retains the job without inventing a submit or blacklisting it.
				require.Zero(t, skipped)
				require.Zero(t, applied)
			})
		}
	}
}

func TestAutomaticApply_PublishesReferencesBeforeRetention(t *testing.T) {
	db, err := appdb.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	calls := 0
	b := &Bot{cfg: Config{DB: db, UserID: "u", OnApplied: func() {
		calls++
		var count int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM jobs_applied WHERE user_id='u' AND resume_content_version_id='version' AND document_refs_json='pack'`).Scan(&count))
		require.Equal(t, calls, count)
	}}}
	b.recordApplied(linkedInJob{ID: "linkedin", URL: "https://example.com/1"}, "resume.pdf", "", "version", "", "pack", 0, nil)
	b.recordSeekApplied(seekJob{ID: "seek", URL: "https://example.com/2"}, "resume.pdf", "", "version", "", "pack", 0, nil)
	require.Equal(t, 2, calls)
}
