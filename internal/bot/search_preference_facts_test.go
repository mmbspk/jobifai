package bot

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestSearchPreferenceFactsUseCurrentTargetAndKeepManualJobsIndependent(t *testing.T) {
	preferences := domain.WorkPreferences{SearchTargets: []domain.SearchTarget{{Location: "Adelaide", Onsite: true}, {Location: "Melbourne", Hybrid: true, Remote: true}}}
	preferences.Normalize()
	b := New(Config{PreferencesLoader: func() *domain.WorkPreferences { copy := preferences; return &copy }})
	target := preferences.SearchTargets[1]
	job := linkedInJob{searchTarget: &target}
	current, err := b.loadPreferencesForJob(job)
	require.NoError(t, err)
	require.True(t, current.Hybrid)
	require.True(t, current.Remote)
	require.False(t, current.Onsite)
	require.True(t, preferences.Onsite, "reading a later target must not mutate the canonical first target")
	manual, err := b.loadPreferencesForJob(linkedInJob{})
	require.NoError(t, err)
	require.True(t, manual.Onsite)
	require.False(t, manual.Hybrid)
	for _, metadata := range []struct {
		modes   []string
		allowed bool
	}{
		{[]string{"hybrid"}, true}, {[]string{"remote"}, true}, {[]string{"onsite"}, false}, {nil, true}, {[]string{"onsite", "hybrid"}, true},
	} {
		allowed, err := b.listingWorkplaceAllowed(job, metadata.modes)
		require.NoError(t, err)
		require.Equal(t, metadata.allowed, allowed)
	}
	text := listingScoringContext(job, "Current description", "Current header")
	require.Contains(t, text, "Search target: Melbourne")
	require.Contains(t, text, "hybrid+remote")
}

func TestSearchPreferenceFactsRejectRemovedChangedDuplicateOrUnavailableTarget(t *testing.T) {
	for _, change := range []string{"removed", "changed", "duplicate", "unavailable"} {
		t.Run(change, func(t *testing.T) {
			target := domain.SearchTarget{Location: "Melbourne", Hybrid: true}
			preferences := &domain.WorkPreferences{SearchTargets: []domain.SearchTarget{{Location: "Adelaide", Onsite: true}, target}}
			b := New(Config{PreferencesLoader: func() *domain.WorkPreferences { return preferences }})
			lazy := &lazyDocGen{job: linkedInJob{searchTarget: &target}}
			require.NoError(t, b.bindSearchPreferenceFacts(lazy))
			switch change {
			case "removed":
				preferences.SearchTargets = preferences.SearchTargets[:1]
			case "changed":
				preferences.SearchTargets[1].Hybrid = false
			case "duplicate":
				preferences.SearchTargets = append(preferences.SearchTargets, target)
			case "unavailable":
				preferences = nil
			}
			err := b.ensureAnswerFactsCurrent(lazy)
			require.ErrorContains(t, err, "work preferences changed")
			require.False(t, isCandidateDeferral(err))
			_, err = b.listingWorkplaceAllowed(lazy.job, nil)
			require.Error(t, err, "even absent listing metadata must not bypass current target validation")
		})
	}
}

func TestSearchPreferenceFactsPreserveProfileGuardAfterEarlyTargetBinding(t *testing.T) {
	profile := basicProfile()
	preferences := domain.WorkPreferences{SearchTargets: []domain.SearchTarget{{Location: "Melbourne", Hybrid: true}}}
	b := New(Config{Profile: profile, ProfileLoader: func() *domain.ResumeProfile { return profile }, Preferences: preferences})
	target := preferences.SearchTargets[0]
	lazy := &lazyDocGen{job: linkedInJob{searchTarget: &target}}
	require.NoError(t, b.bindSearchPreferenceFacts(lazy))
	snapshot := makeSnap(workPreferenceField())
	current, err := b.loadPreferencesForJob(lazy.job)
	require.NoError(t, err)
	interpretation, err := (&StepInterpreter{Preferences: current}).InterpretStep(t.Context(), snapshot, profile)
	require.NoError(t, err)
	require.NoError(t, b.guardWorkPreferenceResolutions(lazy, snapshot, interpretation, profile))
	require.NotEmpty(t, lazy.answerProfileDigest, "an early search-target digest cannot suppress the commute-condition guard")
	updated := *profile
	updated.ApplicationDefaults.CommuteConditions = "Local commutes only"
	profile = &updated
	require.ErrorContains(t, b.ensureAnswerFactsCurrent(lazy), "application profile changed")
}

func TestSeekWorkplaceMetadataRequiresAnExplicitLocationSuffix(t *testing.T) {
	for _, location := range []string{"Melbourne VIC (Hybrid)", "Sydney NSW (Remote)", "Adelaide SA (On-site)"} {
		require.Len(t, workplaceFromLocation(location), 1)
	}
	for _, location := range []string{"Remote River", "Hybrid Systems office", "Melbourne (Hybrid) or Remote", "Melbourne (Hybrid/Remote)", ""} {
		require.Empty(t, workplaceFromLocation(location))
	}
}

func TestLinkedInWorkplaceMetadataIsOwnedByTheVerifiedHeader(t *testing.T) {
	br := workerFixtureBrowser(t, func(string) string {
		return `<html><body><main data-job-id=82345682><h1>Engineer</h1><div class=job-details-jobs-unified-top-card__company-name>Acme Inc.</div><button>Easy Apply</button><button id=workplace>Hybrid</button><section data-job-description><button>Remote</button><p>Hybrid-IT systems in a remote environment.</p></section></main><aside data-job-id=82345683><button>On-site</button></aside></body></html>`
	})
	page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/82345682")
	job := linkedInJob{ID: "82345682", Title: "Engineer", Company: "Acme Inc."}
	resolution, err := evalLinkedInJob(page, job.ID, false, false, job)
	require.NoError(t, err)
	require.True(t, resolution.IdentityVerified)
	require.Equal(t, []string{"hybrid"}, resolution.Workplaces)
	_, err = page.Eval(`()=>document.getElementById('workplace').style.display='none'`)
	require.NoError(t, err)
	resolution, err = evalLinkedInJob(page, job.ID, false, false, job)
	require.NoError(t, err)
	require.True(t, resolution.IdentityVerified)
	require.Empty(t, resolution.Workplaces, "hidden chips, descriptions and recommendation tags cannot supply workplace evidence")
}
