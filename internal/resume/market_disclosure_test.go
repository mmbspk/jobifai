package resume

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEveryMarketPreservesOriginalRecordsAndPrivateAnswers(t *testing.T) {
	files, err := filepath.Glob("../../resume_markets/market_*.yaml")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(files), 9)
	for _, file := range files {
		market, err := LoadMarket(file)
		require.NoError(t, err)
		for _, prompt := range []string{market.ResumePrompt, market.TailoredPrompt, market.CoverLetterPrompt} {
			require.Contains(t, prompt, "Exclude private application answers", file)
			require.NotContains(t, prompt, "use application defaults", file)
			require.Contains(t, prompt, "team attribution", file)
		}
		for _, prompt := range []string{market.ResumePrompt, market.TailoredPrompt} {
			require.Contains(t, prompt, "Preserve every job title", file)
			require.NotContains(t, prompt, "align the job title wording", file)
			require.NotContains(t, prompt, "year only", file)
		}
	}
}
