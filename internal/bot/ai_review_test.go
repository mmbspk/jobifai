package bot

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestAIApplyReviewIsScopedAndPreservesPreparedPack(t *testing.T) {
	db, _, _, _ := knowledgeFixture(t)
	m := Manager{db: db}
	for _, platform := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
		job := linkedInJob{ID: string(platform), Title: "Engineer", Company: "Example", URL: "https://example.org/" + string(platform)}
		hold := func(user string) error { return m.holdAIApply(t.Context(), user, platform, job, 8, "match", nil) }
		require.NoError(t, hold("first"))
		_, err := db.Exec("UPDATE jobs_pending_review SET document_refs_json='prepared' WHERE job_id=?", job.ID)
		require.NoError(t, err)
		require.NoError(t, hold("first"))
		require.Error(t, hold("second"))
		var pack string
		require.NoError(t, db.QueryRow("SELECT document_refs_json FROM jobs_pending_review WHERE job_id=? AND user_id='first'", job.ID).Scan(&pack))
		require.Equal(t, "prepared", pack)
	}
}
