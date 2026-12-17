package bot

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestParallelApplicationReservations(t *testing.T) {
	var reservations applicationReservations
	cfg := Config{UserID: "candidate", applications: &reservations}
	cfg.Settings.HumanBehavior.DailyApplicationLimit = 2
	search, apply := New(cfg), New(cfg)
	releaseSearch, err := search.reserveApplication(domain.PlatformLinkedIn, "https://www.linkedin.com/jobs/view/12345678/", "")
	require.NoError(t, err)
	_, err = apply.reserveApplication(domain.PlatformLinkedIn, "https://au.linkedin.com/jobs/view/engineer-at-co-12345678?trk=x", "")
	require.ErrorContains(t, err, "already being processed")
	releaseApply, err := apply.reserveApplication(domain.PlatformSeek, "https://www.seek.com.au/job/12345678", "")
	require.NoError(t, err)
	_, err = search.reserveApplication(domain.PlatformSeek, "https://au.seek.com/job/12345678?ref=search", "")
	require.ErrorContains(t, err, "already being processed")
	_, err = search.reserveApplication(domain.PlatformSeek, "https://au.seek.com/job/87654321", "")
	require.ErrorContains(t, err, "Daily limit")
	releaseSearch()
	releaseApply()
	require.Empty(t, reservations.active)
}

func TestApplicationProfilesSeparateFromAutomation(t *testing.T) {
	for _, base := range []string{"", "/tmp/configured-profile/"} {
		require.NotEqual(t, applicationProfile("u", "linkedin", base), applicationProfile("u", "seek", base))
		require.NotEqual(t, applicationProfile("u", "seek", base), applicationProfile("v", "seek", base))
	}
}
