package bot

import (
	"errors"
	"strings"
	"sync"

	"github.com/user/jobifai/internal/domain"
)

// Both workflows use the same manager. Hold only the bookkeeping lock
// during admission, never while navigating, scoring or waiting for input.
type applicationReservations struct {
	mu     sync.Mutex
	active map[string]map[string]bool
}

func (b *Bot) reserveApplication(platform domain.Platform, raw, fallback string) (func(), error) {
	r := b.cfg.applications
	if r == nil {
		return func() {}, nil
	}
	id := seekJobIDFromURL(raw)
	if platform == domain.PlatformLinkedIn {
		id = linkedInExpectedID(raw)
		if i := strings.LastIndexByte(id, '-'); i >= 0 {
			id = id[i+1:]
		}
	}
	if id == "" {
		id = fallback
	}
	if id == "" {
		id = raw
	}
	key := string(platform) + ":" + id
	user := b.cfg.UserID
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		r.active = make(map[string]map[string]bool)
	}
	if r.active[user] == nil {
		r.active[user] = make(map[string]bool)
	}
	if r.active[user][key] {
		return nil, errors.New("This job is already being processed. Check the logs before retrying.")
	}
	limit := b.cfg.Settings.HumanBehavior.DailyApplicationLimit
	if limit == 0 {
		limit = 40
	}
	if limit > 0 && b.countAppliedToday()+len(r.active[user]) >= limit {
		return nil, errors.New("Daily limit reached or reserved by an application in progress.")
	}
	r.active[user][key] = true
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.active[user], key)
		if len(r.active[user]) == 0 {
			delete(r.active, user)
		}
	}, nil
}
