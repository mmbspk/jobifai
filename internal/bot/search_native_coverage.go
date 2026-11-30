package bot

import (
	"context"
	"encoding/json"
	"time"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/browser"
	"github.com/user/jobifai/internal/recovery"
)

type nativeSearchCoverage struct {
	IDs       []string `json:"ids"`
	Conflict  bool     `json:"identity_conflict"`
	Loading   bool     `json:"loading"`
	Truncated bool     `json:"truncated"`
	Auth      bool     `json:"authenticated"`
}

const jsNativeSearchCoverage = `platform=>{` + jsSearchRecoveryHelpers + `
 const frame=captureNativeSearch('native-coverage',platform),ids=new Set();
 for(const node of frame.data.nodes)if(node.job_id)ids.add(node.job_id);
 return JSON.stringify({ids:[...ids].sort(),identity_conflict:frame.identityConflict,loading:frame.data.loading,truncated:frame.data.truncated,authenticated:frame.authenticated&&!frame.application});
}`

func (b *Bot) currentNativeSearchCoverage(ctx context.Context, page *rod.Page, req searchRecoveryRequest) (nativeSearchCoverage, browser.LoginState, error) {
	var coverage nativeSearchCoverage
	if b.stopped(ctx) {
		if cause := context.Cause(ctx); cause != nil {
			return coverage, "", cause
		}
		return coverage, "", context.Canceled
	}
	if err := searchQueryMatches(req, currentPageURL(page.Context(ctx))); err != nil {
		return coverage, "", err
	}
	state, err := browser.PageLoginState(page.Context(ctx), req.Platform)
	if err != nil {
		return coverage, state, err
	}
	if state == browser.LoginStateNo {
		return coverage, state, recovery.Fail(recovery.AuthRequired, nil)
	}
	raw, err := page.Context(ctx).Timeout(5*time.Second).Eval(jsNativeSearchCoverage, req.Platform)
	if err != nil {
		return coverage, state, err
	}
	if err = json.Unmarshal([]byte(raw.Value.String()), &coverage); err != nil {
		return coverage, state, err
	}
	if err := searchQueryMatches(req, currentPageURL(page.Context(ctx))); err != nil {
		return coverage, state, err
	}
	if !coverage.Auth {
		return coverage, state, recovery.Fail(recovery.AuthRequired, nil)
	}
	if coverage.Conflict {
		return coverage, state, recovery.Fail(recovery.IdentityConflict, nil)
	}
	return coverage, state, nil
}
