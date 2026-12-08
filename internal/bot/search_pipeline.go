package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func (b *Bot) readSearchBatch(ctx context.Context, page *rod.Page, req searchRecoveryRequest, fallbackLocation string) (result []linkedInJob, empty bool, resultErr error) {
	defer func() { b.saveSearchBoundaryFailure(ctx, page, req, resultErr) }()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	var err error
	req, err = b.restoreLinkedInSearchCriteria(ctx, page, req)
	if err != nil {
		return nil, false, err
	}
	if err = b.settleLinkedInSearchCriteriaCommit(ctx, page, req); err != nil {
		return nil, false, err
	}
	if err := searchQueryMatches(req, currentPageURL(page.Context(ctx))); err != nil {
		if dir := saveSearchScopeDiagnostic(page.Context(ctx), req); dir != "" {
			b.log.Info().Str("path", dir).Msg("search: private intent diagnostic saved")
		}
		return nil, false, err
	}
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	if err != nil {
		return nil, false, err
	}
	coverage, _, err := b.currentNativeSearchCoverage(ctx, page, req)
	if err != nil {
		if dir := saveSearchScopeDiagnostic(page.Context(ctx), req); dir != "" {
			b.log.Info().Str("path", dir).Msg("search: private ownership diagnostic saved")
		}
		return nil, false, err
	}
	var jobs []linkedInJob
	if req.Platform == "linkedin" {
		jobs = fetchLinkedInSearchJobs(page.Context(ctx), fallbackLocation)
	} else {
		cards, err := page.Context(ctx).Timeout(5 * time.Second).Elements("article[data-job-id], [data-testid='job-card']")
		if err != nil {
			return nil, false, err
		}
		for _, card := range cards {
			job := extractSeekJob(card)
			jobs = append(jobs, linkedInJob{ID: job.ID, URL: job.URL, Title: job.Title, Company: job.Company, Location: job.Location, AlreadyApplied: job.AlreadyApplied, EasyApply: job.EasyApply})
		}
	}
	recognized := len(jobs) > 0
	knownIDs := map[string]bool{}
	for _, job := range jobs {
		jobOrigin, _ := searchOrigin(req.Platform, job.URL)
		knownIDs[job.ID] = true
		if !validSearchJob(req.Platform, job) || jobOrigin != origin {
			recognized = false
			break
		}
	}
	nativeRecognized := recognized && !coverage.Truncated && !coverage.Loading && nativeSearchIDsAgree(knownIDs, coverage.IDs)
	if nativeRecognized {
		if err := searchQueryMatches(req, currentPageURL(page.Context(ctx))); err != nil {
			return nil, false, err
		}
		if b.stopped(ctx) {
			return nil, false, context.Canceled
		}
		return jobs, false, nil
	}
	scope := recovery.Scope{Stage: recovery.Search, Platform: req.Platform, Origin: origin, UserID: b.cfg.UserID, RunID: b.cfg.AutomationRunID}
	observation := &searchRecoveryAdapter{bot: b, page: page, request: req, scope: scope}
	captured, captureErr := observation.Capture(ctx, recovery.Request{Scope: scope})
	if captureErr != nil {
		return nil, false, captureErr
	}
	data, err := searchData(captured)
	if err != nil {
		return nil, false, err
	}
	if !data.Loading && searchJobIDs(data) == "" {
		for _, node := range data.Nodes {
			if node.Zero {
				return nil, true, nil
			}
		}
	}
	req.Model, req.Store = b.cfg.RecoveryModel, b.cfg.RecoveryStore
	recovered, err := b.recoverSearch(ctx, page, req)
	if err != nil {
		return nil, false, err
	}
	if recovered.NeedsRescan || recovered.Loading {
		// Loading is a bounded recovery action, not an empty-search result.
		recovered, err = b.recoverSearch(ctx, page, req)
		if err != nil {
			return nil, false, err
		}
	}
	if recovered.Empty {
		return nil, true, nil
	}
	if len(recovered.Jobs) == 0 {
		return nil, false, recovery.Fail(recovery.NoProgress, nil)
	}
	b.log.Info().Str("platform", req.Platform).Int("jobs", len(recovered.Jobs)).Int("model_requests", recovered.Metrics.Proposals+recovered.Metrics.Verifications).Int("method_hits", recovered.Metrics.MethodHits).Msg("search: recovered current results")
	return recovered.Jobs, false, nil
}
func validSearchJob(platform string, job linkedInJob) bool {
	if strings.TrimSpace(job.ID) == "" || strings.TrimSpace(job.Title) == "" || strings.TrimSpace(job.Company) == "" {
		return false
	}
	parsed, err := url.Parse(job.URL)
	if err != nil || parsed.User != nil || parsed.Scheme != "https" {
		return false
	}
	if _, err = searchOrigin(platform, job.URL); err != nil {
		return false
	}
	match := searchListingID.FindStringSubmatch(parsed.Path)
	pathMatches := platform == "linkedin" && strings.HasPrefix(parsed.Path, "/jobs/view/") || platform == "seek" && strings.HasPrefix(parsed.Path, "/job/")
	return pathMatches && len(match) == 2 && match[1] == job.ID && (platform != "linkedin" || !linkedInBadgeCompany(job.Company))
}
func (b *Bot) advanceSearchResults(ctx context.Context, page *rod.Page, req searchRecoveryRequest) (advanced bool, end bool, resultErr error) {
	defer func() { b.saveSearchBoundaryFailure(ctx, page, req, resultErr) }()
	var err error
	req, err = b.restoreLinkedInSearchCriteria(ctx, page, req)
	if err != nil {
		return false, false, err
	}
	if err = b.settleLinkedInSearchCriteriaCommit(ctx, page, req); err != nil {
		return false, false, err
	}
	req.Action = "advance"
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	if err != nil {
		return false, false, err
	}
	scope := recovery.Scope{Stage: recovery.Search, Platform: req.Platform, Origin: origin, UserID: b.cfg.UserID, RunID: b.cfg.AutomationRunID}
	// A loading rescan is distinct from a forward transition. Settle it within
	// this bounded operation before reading a fresh owned navigation control.
	var staleNative *searchRecoveryData
	for settle := 0; settle < 3; settle++ {
		adapter := &searchRecoveryAdapter{bot: b, page: page, request: req, scope: scope}
		captured, err := adapter.CaptureNativeNext(ctx, recovery.Request{Scope: scope})
		if err != nil {
			return false, false, err
		}
		data, err := searchData(captured)
		if err != nil {
			return false, false, err
		}
		if staleNative != nil && !sameLinkedInNativeNextObservation(*staleNative, data) {
			return false, false, recovery.Fail(recovery.Stale, nil)
		}
		if !data.Loading {
			var controls []searchRecoveryNode
			var ends []searchRecoveryNode
			for _, node := range data.Nodes {
				if node.CanNext && !node.Disabled {
					controls = append(controls, node)
				}
				if node.End && (!node.CanNext || node.Disabled) {
					ends = append(ends, node)
				}
			}
			if len(controls) > 1 || len(controls) > 0 && len(ends) > 0 {
				return false, false, recovery.Fail(recovery.InvalidPlan, nil)
			}
			if len(controls) == 1 {
				raw, _ := json.Marshal(searchRecoveryPlan{Mode: "next", ControlRef: controls[0].Ref})
				plan := recovery.Plan{SnapshotID: captured.ID, Data: raw}
				if err := adapter.Validate(ctx, captured, plan); err != nil {
					if settle < 2 && req.Platform == "linkedin" && recovery.ErrorCode(err) == recovery.Stale && sameLinkedInNativeNextObservation(data, data) {
						staleNative = &data
						continue
					}
					return false, false, err
				}
				if err := b.checkAdaptiveSideEffect(); err != nil {
					return false, false, err
				}
				if err := recovery.ReserveActions(ctx, 1); err != nil {
					return false, false, err
				}
				evidence, err := adapter.Execute(ctx, captured, plan)
				if err != nil {
					// Recapture only before any press. Once dispatch starts, an
					// uncertain transition cannot authorize another Next click.
					if settle < 2 && req.Platform == "linkedin" && !adapter.navigationPending && recovery.ErrorCode(err) == recovery.Stale && sameLinkedInNativeNextObservation(data, data) {
						staleNative = &data
						continue
					}
					return false, false, err
				}
				if err := adapter.Verify(ctx, captured, plan, evidence); err != nil {
					return false, false, err
				}
				var result searchRecoveryResult
				if err := json.Unmarshal(evidence.Output, &result); err != nil {
					return false, false, err
				}
				if !result.Advanced {
					return false, false, recovery.Fail(recovery.NoProgress, nil)
				}
				return true, false, nil
			}
			if len(ends) == 1 {
				raw, _ := json.Marshal(searchRecoveryPlan{Mode: "end", EndRef: ends[0].Ref})
				plan := recovery.Plan{SnapshotID: captured.ID, Data: raw}
				if err := adapter.Validate(ctx, captured, plan); err != nil {
					return false, false, err
				}
				evidence, err := adapter.Execute(ctx, captured, plan)
				if err != nil {
					return false, false, err
				}
				if err := adapter.Verify(ctx, captured, plan, evidence); err != nil {
					return false, false, err
				}
				return false, true, nil
			}
		}
		req.Model, req.Store = b.cfg.RecoveryModel, b.cfg.RecoveryStore
		result, err := b.recoverSearch(ctx, page, req)
		if err != nil {
			return false, false, err
		}
		if result.End {
			return false, true, nil
		}
		if result.Advanced {
			return true, false, nil
		}
		if result.Scrolled {
			// The current collection is ready for another read, but no new page,
			// listing IDs or search-end witness has been claimed.
			return true, false, nil
		}
		if !result.NeedsRescan {
			return false, false, recovery.Fail(recovery.NoProgress, nil)
		}
	}
	return false, false, recovery.Fail(recovery.NoProgress, nil)
}

// LinkedIn replaces its icon-only pagination control when it enters view. A
// fresh observation can bind that replacement only within the identical query
// and complete owned inventory. Changed meaning, competing controls, loading
// and an already dispatched navigation never use this path.
func sameLinkedInNativeNextObservation(before, after searchRecoveryData) bool {
	control := func(data searchRecoveryData) (searchRecoveryNode, bool) {
		if !data.NativeNavigation || data.Loading || data.Truncated || data.NavigationPending || searchJobIDs(data) == "" {
			return searchRecoveryNode{}, false
		}
		var found []searchRecoveryNode
		for _, node := range data.Nodes {
			if node.End || node.Zero {
				return searchRecoveryNode{}, false
			}
			if node.CanNext {
				found = append(found, node)
			}
		}
		if len(found) != 1 || found[0].Disabled || found[0].Tag != "button" || found[0].Attributes["data-testid"] != "pagination-controls-next-button-visible" {
			return searchRecoveryNode{}, false
		}
		node := found[0]
		parent, ok := searchNode(data, node.ParentRef)
		if !ok || parent.Tag != "main" && parent.Role != "main" {
			return searchRecoveryNode{}, false
		}
		node.Ref, node.ParentRef = "", recovery.Signature(searchSelector(data, node))
		node.ScrollTop, node.ScrollHeight, node.ClientHeight = 0, 0, 0
		return node, true
	}
	a, okA := control(before)
	b, okB := control(after)
	return okA && okB && before.URL == after.URL && searchJobIDs(before) == searchJobIDs(after) && recovery.Signature(a) == recovery.Signature(b)
}
func (b *Bot) collectSearchResults(ctx context.Context, page *rod.Page, req searchRecoveryRequest, cap int, fallbackLocation string) ([]linkedInJob, error) {
	var err error
	req, err = b.restoreLinkedInSearchCriteria(ctx, page, req)
	if err != nil {
		return nil, err
	}
	if err = b.settleLinkedInSearchCriteriaCommit(ctx, page, req); err != nil {
		return nil, err
	}
	var jobs []linkedInJob
	seen := map[string]bool{}
	for round := 0; round < 10 && len(jobs) < cap; round++ {
		batch, empty, err := b.readSearchBatch(ctx, page, req, fallbackLocation)
		if err != nil {
			return jobs, err
		}
		if empty {
			return jobs, nil
		}
		for _, job := range batch {
			// SEEK has no experience-level search parameter. Preserve its local
			// preference filter before counting toward the keyword result cap.
			if req.Platform == "seek" && !b.cfg.Preferences.ExperienceLevel.MatchesExperienceTitle(job.Title) {
				continue
			}
			if !seen[job.ID] {
				seen[job.ID] = true
				jobs = append(jobs, job)
				if len(jobs) >= cap {
					return jobs, nil
				}
			}
		}
		advanced, end, err := b.advanceSearchResults(ctx, page, req)
		if err != nil {
			return jobs, err
		}
		if end {
			return jobs, nil
		}
		if !advanced {
			return jobs, recovery.Fail(recovery.NoProgress, nil)
		}
	}
	return jobs, recovery.Fail(recovery.NoProgress, nil)
}
func (b *Bot) logSearchBoundary(ctx context.Context, platform string, jobs int, err error) error {
	if err == nil {
		return nil
	}
	var failure *recovery.Error
	if errors.As(err, &failure) && failure.Code == recovery.InvalidScope && len(failure.Diagnostic) <= 4096 && json.Valid(failure.Diagnostic) {
		b.log.Warn().Str("platform", platform).RawJSON("scope_diagnostic", failure.Diagnostic).Msg("search: current intent could not be verified")
	}
	if lenSafe := jobs; lenSafe > 0 && !searchGlobalHold(ctx, err) {
		b.log.Warn().Str("platform", platform).Int("verified_jobs", jobs).Err(err).Msg("search: recovery exhausted; processing verified results from this query")
		return nil
	}
	return fmt.Errorf("search could not verify current results: %w", err)
}
func searchGlobalHold(ctx context.Context, err error) bool {
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return true
	}
	if recovery.ErrorCode(err) == recovery.InvalidScope {
		var failure *recovery.Error
		var diagnostic struct {
			Reason string `json:"reason"`
		}
		if errors.As(err, &failure) && len(failure.Diagnostic) <= 4096 && json.Unmarshal(failure.Diagnostic, &diagnostic) == nil {
			switch diagnostic.Reason {
			case "native_criteria_not_observed", "native_criteria_opener_missing", "native_location_initial_opener_missing", "native_filter_option_missing":
				return false // authenticated but unsupported captions/layout: skip this query
			}
		}
	}
	switch recovery.ErrorCode(err) {
	case recovery.InvalidScope, recovery.AuthRequired, recovery.ProviderFailed, recovery.PersistenceFailed, recovery.BudgetExceeded, recovery.IdentityConflict, recovery.SubmissionUnknown:
		return true
	}
	return false
}

func (b *Bot) stopForRecovery(err error) {
	code := string(recovery.ErrorCode(err))
	if code == "" {
		code = "automation_canceled"
		if errors.Is(err, errDocumentWorkGuard) {
			code = errDocumentWorkGuard.Error()
		}
	}
	b.log.Error().Str("failure_code", code).Msg("automation: recovery hold stopped the run")
	b.mu.Lock()
	b.state = domain.BotStateError
	b.automaticStopReason = "automation recovery hold: " + code
	b.mu.Unlock()
	b.Stop()
}

func nativeSearchIDsAgree(known map[string]bool, observed []string) bool {
	actual := map[string]bool{}
	for _, id := range observed {
		if id != "" {
			actual[id] = true
		}
	}
	if len(actual) != len(known) {
		return false
	}
	for id := range actual {
		if !known[id] {
			return false
		}
	}
	return true
}
