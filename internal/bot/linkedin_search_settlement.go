package bot

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/recovery"
)

// Execution-only proof of a successfully dispatched native filter commit.
// The bare destination may load before the fully verified facets reappear.
// It permits waiting, never extraction, input, or a new search scope.
type linkedInSearchCriteriaCommit struct {
	targetID, expectedURL, destination string
	deadline                           time.Time
	settled                            bool
}

func (b *Bot) settleLinkedInSearchCriteriaCommit(ctx context.Context, page *rod.Page, req searchRecoveryRequest) error {
	commit := req.criteriaCommit
	if commit == nil || commit.settled {
		return nil
	}
	if page == nil || req.Platform != "linkedin" || commit.targetID != string(page.TargetID) || commit.expectedURL != req.ExpectedURL {
		return recovery.Fail(recovery.Stale, nil)
	}
	wanted, err := url.Parse(req.ExpectedURL)
	if err != nil {
		return err
	}
	pending, err := url.Parse(commit.destination)
	if err != nil || wanted.Query().Get("geoId") == "" || pending.Query().Get("geoId") != wanted.Query().Get("geoId") || pending.Query().Get("keywords") != wanted.Query().Get("keywords") {
		return searchScopeMismatch("native_commit_destination_changed", "", err)
	}
	pendingRequest := searchRecoveryRequest{Platform: "linkedin", ExpectedURL: commit.destination, Keyword: req.Keyword}
	ctx, cancel := context.WithDeadline(ctx, commit.deadline)
	defer cancel()
	lastInventory, stable := "", 0
	reserved := false
	for {
		if b.stopped(ctx) {
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return context.Canceled
		}
		if err := b.checkAdaptiveSideEffect(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		value, err := page.Context(ctx).Eval(jsNativeSearchCoverage, "linkedin", true)
		if err != nil {
			return err
		}
		var coverage nativeSearchCoverage
		if err := json.Unmarshal([]byte(value.Value.String()), &coverage); err != nil {
			return err
		}
		exact := searchQueryMatches(req, coverage.URL) == nil
		if !exact && searchQueryMatches(pendingRequest, coverage.URL) != nil {
			return searchScopeMismatch("native_commit_scope_changed", "", nil)
		}
		if !coverage.Auth {
			return recovery.Fail(recovery.AuthRequired, nil)
		}
		if coverage.Conflict {
			return recovery.Fail(recovery.IdentityConflict, nil)
		}
		inventory := strings.Join(coverage.IDs, ",")
		if exact && !coverage.Loading && !coverage.Truncated && (inventory != "" || coverage.Empty) {
			if inventory == lastInventory {
				stable++
			} else {
				stable = 1
			}
			lastInventory = inventory
			if stable >= 2 && searchQueryMatches(req, currentPageURL(page.Context(ctx))) == nil {
				commit.settled = true
				return nil
			}
		} else {
			stable, lastInventory = 0, ""
		}
		if !reserved {
			if err := recovery.ReserveActions(ctx, 1); err != nil {
				return err
			}
			reserved = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}
