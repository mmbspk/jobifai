package knowledge_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/knowledge"
)

func TestSampleRateIsReadFromTheStoreAndBounded(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	store := config.NewStore(conn)

	assert.Equal(t, knowledge.DefaultSampleRate, knowledge.LoadSampleRate(nil), "no store gives the default")
	assert.Equal(t, knowledge.DefaultSampleRate, knowledge.LoadSampleRate(store), "no setting gives the default")

	for _, rate := range []float64{0, 0.2, domain.MaxQuestionSampleRate} {
		require.NoError(t, store.Set(domain.SystemUserID, knowledge.SettingsKey, domain.QuestionMeaningSettings{SampleRate: rate}))
		assert.Equal(t, rate, knowledge.LoadSampleRate(store))
	}
	for _, rate := range []float64{-0.1, 0.51, 1} {
		require.NoError(t, store.Set(domain.SystemUserID, knowledge.SettingsKey, domain.QuestionMeaningSettings{SampleRate: rate}))
		assert.Equal(t, knowledge.DefaultSampleRate, knowledge.LoadSampleRate(store), "an out-of-range value is never used")
	}
	require.NoError(t, store.Set("someone", knowledge.SettingsKey, domain.QuestionMeaningSettings{SampleRate: 0.3}))
	assert.Equal(t, knowledge.DefaultSampleRate, knowledge.LoadSampleRate(store), "only the deployment-wide setting counts")
}
