package bot

import (
	"context"
	"net/url"
	"time"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

// Execution-only receipt for this bot and browser target. It is not a learned
// method: opaque facet values never enter persistent structural learning.
type linkedInSearchCriteriaReceipt struct {
	requestedScope string
	resolvedURL    string
	targetID       string
	bindings       map[string]linkedInNativeFilterBinding
}

type linkedInSearchCriteriaReuse struct {
	receipt  *linkedInSearchCriteriaReceipt
	verified bool
	document *rod.Element
}

func linkedInSearchScope(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	q := u.Query()
	q.Del("keywords")
	u.RawQuery = q.Encode()
	return u.String()
}

func (b *Bot) linkedInSearchRequest(page *rod.Page, keyword string, target domain.SearchTarget) searchRecoveryRequest {
	req := searchRecoveryRequest{Platform: "linkedin", ExpectedURL: b.buildLinkedInSearchURL(keyword, target), Keyword: keyword, Location: domain.FormatSearchLocation(target.Location, domain.PlatformLinkedIn)}
	receipt := b.linkedInSearchReceipt
	if receipt == nil || page == nil || receipt.targetID != string(page.TargetID) || receipt.requestedScope != linkedInSearchScope(req.ExpectedURL) {
		return req
	}
	u, err := url.Parse(receipt.resolvedURL)
	if err != nil {
		return req
	}
	q := u.Query()
	q.Set("keywords", keyword)
	u.RawQuery = q.Encode()
	req.ExpectedURL = u.String()
	req.criteriaReuse = &linkedInSearchCriteriaReuse{receipt: receipt}
	return req
}

func (b *Bot) rememberLinkedInSearchReceipt(page *rod.Page, original, resolved searchRecoveryRequest, bindings map[string]linkedInNativeFilterBinding) {
	// Only verified native encoding changes need this receipt. Ordinary URL
	// criteria keep their established deterministic navigation path.
	if page == nil || original.criteriaReuse != nil || len(bindings) == 0 {
		return
	}
	copy := make(map[string]linkedInNativeFilterBinding, len(bindings))
	for key, value := range bindings {
		copy[key] = value
	}
	b.linkedInSearchReceipt = &linkedInSearchCriteriaReceipt{
		requestedScope: linkedInSearchScope(original.ExpectedURL),
		resolvedURL:    resolved.ExpectedURL,
		targetID:       string(page.TargetID),
		bindings:       copy,
	}
}

func (b *Bot) verifyLinkedInSearchReceipt(ctx context.Context, page *rod.Page, req searchRecoveryRequest) error {
	receipt := req.criteriaReuse.receipt
	if receipt == nil || receipt != b.linkedInSearchReceipt || receipt.targetID != string(page.TargetID) || linkedInSearchScope(req.ExpectedURL) != linkedInSearchScope(receipt.resolvedURL) {
		return searchScopeMismatch("native_criteria_receipt_changed", "", nil)
	}
	if err := searchQueryMatches(req, currentPageURL(page.Context(ctx))); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	u, err := url.Parse(receipt.requestedScope)
	if err != nil {
		return err
	}
	wanted := u.Query()
	resolved, err := url.Parse(req.ExpectedURL)
	if err != nil {
		return err
	}
	r := linkedInCriteriaRecovery{b: b, page: page, request: req, nativeBindings: receipt.bindings, locationGeoID: resolved.Query().Get("geoId")}
	if location := wanted.Get("location"); location != "" {
		if err := r.open(ctx, "Location"); err != nil {
			return err
		}
		if err := r.waitLocationValue(ctx, location, req.ExpectedURL); err != nil {
			return err
		}
		if err := r.close(ctx, "Location"); err != nil {
			return err
		}
		if err := r.waitClosed(ctx); err != nil {
			return err
		}
	}
	for _, group := range linkedInCriteriaGroups {
		if !wanted.Has(group.Key) {
			continue
		}
		labels, err := linkedInRequestedLabels(group, wanted.Get(group.Key))
		if err != nil {
			return err
		}
		r.activeGroup = &group
		if err := r.open(ctx, group.Name); err != nil {
			return err
		}
		if err := r.verifyNativeGroupSelection(ctx, group, labels); err != nil {
			return err
		}
		r.activeGroup = nil
	}
	if err := searchQueryMatches(req, currentPageURL(page.Context(ctx))); err != nil {
		return err
	}
	b.log.Info().Int("actions", r.actions).Msg("linkedin: reused and reverified native search criteria")
	return nil
}

func (b *Bot) checkLinkedInSearchReceiptDocument(ctx context.Context, page *rod.Page, req searchRecoveryRequest) error {
	reuse := req.criteriaReuse
	if reuse.receipt == nil || reuse.receipt != b.linkedInSearchReceipt || reuse.receipt.targetID != string(page.TargetID) || reuse.document == nil {
		return recovery.Fail(recovery.Stale, nil)
	}
	current, err := reuse.document.Context(ctx).Eval("()=>this.isConnected&&this===document.documentElement")
	if err != nil || current == nil || !current.Value.Bool() {
		return recovery.Fail(recovery.Stale, err)
	}
	return nil
}
