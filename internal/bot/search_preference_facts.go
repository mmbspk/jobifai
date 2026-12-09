package bot

import (
	"strings"

	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func workplaceFromLocation(location string) []string {
	value := strings.ToLower(strings.TrimSpace(location))
	start := strings.LastIndex(value, "(")
	if start < 0 || !strings.HasSuffix(value, ")") {
		return nil
	}
	switch strings.TrimSpace(value[start+1 : len(value)-1]) {
	case "remote":
		return []string{"remote"}
	case "hybrid":
		return []string{"hybrid"}
	case "onsite", "on-site", "on site":
		return []string{"onsite"}
	}
	return nil
}

// Legacy global flags mirror the first location. An automatic application
// rereads its declared target instead. Explicit/manual jobs retain their
// existing global-preference path and cannot borrow an automatic target.
func (b *Bot) loadPreferencesForJob(job linkedInJob) (*domain.WorkPreferences, error) {
	current := b.currentPreferences()
	if job.searchTarget == nil {
		return current, nil
	}
	if current == nil {
		return nil, recovery.Fail(recovery.PersistenceFailed, nil)
	}
	// Programmatic workers without a canonical preference loader/target list
	// use the explicit caller-supplied search target. Production always loads
	// the saved target and must reject its removal or modification below.
	if b.cfg.PreferencesLoader == nil && len(current.SearchTargets) == 0 && len(current.Locations) == 0 {
		copy := *current
		copy.Remote, copy.Hybrid, copy.Onsite = job.searchTarget.Remote, job.searchTarget.Hybrid, job.searchTarget.Onsite
		return &copy, nil
	}
	var matched *domain.SearchTarget
	for _, target := range current.EffectiveSearchTargets() {
		if strings.EqualFold(strings.TrimSpace(target.Location), strings.TrimSpace(job.searchTarget.Location)) {
			if matched != nil {
				return nil, recovery.Fail(recovery.InvalidScope, nil)
			}
			copy := target
			matched = &copy
		}
	}
	if matched == nil || matched.Remote != job.searchTarget.Remote || matched.Hybrid != job.searchTarget.Hybrid || matched.Onsite != job.searchTarget.Onsite {
		return nil, recovery.Fail(recovery.InvalidScope, nil)
	}
	copy := *current
	copy.Remote, copy.Hybrid, copy.Onsite = matched.Remote, matched.Hybrid, matched.Onsite
	return &copy, nil
}

func (b *Bot) listingWorkplaceAllowed(job linkedInJob, workplaces []string) (bool, error) {
	if job.searchTarget == nil {
		return true, nil
	}
	preferences, err := b.loadPreferencesForJob(job)
	if err != nil {
		return false, err
	}
	if len(workplaces) != 1 || !preferences.Remote && !preferences.Hybrid && !preferences.Onsite {
		return true, nil // absent/ambiguous metadata cannot invent a restriction
	}
	switch workplaces[0] {
	case "onsite":
		return preferences.Onsite, nil
	case "hybrid":
		return preferences.Hybrid, nil
	case "remote":
		return preferences.Remote, nil
	}
	return true, nil
}

func (b *Bot) bindSearchPreferenceFacts(lazy *lazyDocGen) error {
	if lazy == nil || lazy.job.searchTarget == nil {
		return nil
	}
	preferences, err := b.loadPreferencesForJob(lazy.job)
	if err != nil {
		return err
	}
	lazy.answerPreferencesDigest = workPreferenceDigest(preferences)
	return nil
}
