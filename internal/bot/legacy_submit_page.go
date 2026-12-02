package bot

import (
	"context"
	"fmt"
	"net/url"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/recovery"
)

// Keep control ownership in its actual document while the listing/facts guard
// stays on the parent page. An arbitrary iframe cannot supply Submit authority.
func (b *Bot) legacyLinkedInSubmitPage(ctx context.Context, parent *rod.Page, job linkedInJob) (*rod.Page, func(context.Context) error, error) {
	var selected *rod.Page
	var selectedOwner *rod.Element
	count := 0
	inspect := func(page *rod.Page, owner *rod.Element) error {
		result, err := page.Context(ctx).Eval(jsLinkedInAdaptiveSubmit, "count", true)
		if err != nil {
			return err
		}
		n := result.Value.Int()
		if n > 1 {
			return recovery.Fail(recovery.InvalidPlan, nil)
		}
		if n == 1 {
			count++
			selected, selectedOwner = page, owner
		}
		return nil
	}
	if err := inspect(parent, nil); err != nil {
		return nil, nil, err
	}
	frames, err := parent.Context(ctx).ElementsByJS(rod.Eval(`()=>{` + jsLinkedInApplyContainerFn + `
  const scope=resolveApplyContainer();if(!scope)return [];
  return [...scope.querySelectorAll('iframe,frame')].filter(el=>el.ownerDocument===document&&el.isConnected);
 }`))
	if err != nil {
		return nil, nil, err
	}
	if len(frames) > 16 {
		return nil, nil, recovery.Fail(recovery.BudgetExceeded, nil)
	}
	for _, frame := range frames {
		if err := verifyLinkedInSubmitFrameOwner(ctx, parent, frame); err != nil {
			if recovery.ErrorCode(err) == recovery.InvalidScope {
				continue
			}
			return nil, nil, err
		}
		child, err := frame.Context(ctx).Frame()
		if err != nil {
			return nil, nil, err
		}
		if err := verifyLinkedInSubmitFrameOrigin(ctx, parent, child, linkedInExpectedID(job.URL)); err != nil {
			return nil, nil, err
		}
		if err := inspect(child, frame); err != nil {
			return nil, nil, err
		}
	}
	if count != 1 {
		return nil, nil, fmt.Errorf("native submit document is missing or ambiguous")
	}
	verify := func(clickCtx context.Context) error {
		if selectedOwner == nil {
			return nil
		}
		if err := verifyLinkedInSubmitFrameOwner(clickCtx, parent, selectedOwner); err != nil {
			return err
		}
		return verifyLinkedInSubmitFrameOrigin(clickCtx, parent, selected, linkedInExpectedID(job.URL))
	}
	return selected, verify, nil
}

func verifyLinkedInSubmitFrameOwner(ctx context.Context, parent *rod.Page, frame *rod.Element) error {
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return err
	}
	owned, err := frame.Context(ctx).Eval(`()=>{` + jsLinkedInApplyContainerFn + `
  const scope=resolveApplyContainer();if(!scope||!this.isConnected||!scope.contains(this))return false;
  for(let node=this;node;node=node.parentElement){const style=getComputedStyle(node);if(node.hidden||node.inert||node.getAttribute('aria-hidden')==='true'||style.display==='none'||style.visibility==='hidden')return false;}
  const r=this.getBoundingClientRect();return r.width>2&&r.height>2;
 }`)
	if err != nil {
		return err
	}
	if owned == nil || !owned.Value.Bool() {
		return recovery.Fail(recovery.InvalidScope, nil)
	}
	return nil
}

func verifyLinkedInSubmitFrameOrigin(ctx context.Context, parent, frame *rod.Page, expectedID string) error {
	top, err := parent.Context(ctx).Info()
	if err != nil {
		return err
	}
	child, err := frame.Context(ctx).Eval(`()=>location.href`)
	if err != nil {
		return err
	}
	childURL := child.Value.String()
	if childURL != "about:blank" && childURL != "about:srcdoc" {
		topURL, e := url.Parse(top.URL)
		if e != nil {
			return e
		}
		frameURL, e := url.Parse(childURL)
		if e != nil {
			return e
		}
		if frameURL.Scheme != topURL.Scheme || frameURL.Host != topURL.Host || frameURL.User != nil {
			return recovery.Fail(recovery.InvalidScope, nil)
		}
	}
	state, err := frame.Context(ctx).Eval(`()=>{` + jsLinkedInApplyContainerFn + `
  const scope=resolveApplyContainer();if(!scope)return {ready:false};
  const visible=el=>{const r=el.getBoundingClientRect();return r.width>2&&r.height>2&&getComputedStyle(el).display!=='none'&&getComputedStyle(el).visibility!=='hidden';};
  const auth=[...scope.querySelectorAll('input[type=password],input[autocomplete="one-time-code"],iframe[title*="captcha" i]')].some(visible);
  const ids=[...new Set([scope,...scope.querySelectorAll('[data-job-id],[data-job-detail-id]')].map(el=>el.getAttribute('data-job-id')||el.getAttribute('data-job-detail-id')||'').filter(Boolean))];
  return {ready:true,auth,ids};
 }`)
	if err != nil {
		return err
	}
	if state == nil || !state.Value.Get("ready").Bool() {
		return recovery.Fail(recovery.InvalidScope, nil)
	}
	if state.Value.Get("auth").Bool() {
		return recovery.Fail(recovery.AuthRequired, nil)
	}
	for _, id := range state.Value.Get("ids").Arr() {
		if id.Str() != expectedID {
			return recovery.Fail(recovery.IdentityConflict, errLinkedInIdentity)
		}
	}
	return nil
}
