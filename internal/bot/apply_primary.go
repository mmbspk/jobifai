package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/recovery"
)

// jsFindApplyPrimary locates the LinkedIn Easy Apply CTA without clicking it.
const jsFindApplyPrimary = `() => {
` + jsLinkedInApplyContainerFn + `
	function allInDOM(root, sel) {
		const r = [];
		const walk = (node) => {
			if (!node) return;
			try {
				if (node.querySelectorAll) r.push(...node.querySelectorAll(sel));
			} catch (e) {}
			let kids = [];
			try { kids = node.querySelectorAll ? [...node.querySelectorAll('*')] : []; } catch (e) {}
			for (const el of kids) {
				if (el.shadowRoot) walk(el.shadowRoot);
				if (el.tagName === 'IFRAME' || el.tagName === 'FRAME') {
					try {
						const d = el.contentDocument;
						if (d) walk(d);
					} catch (e) {}
				}
			}
		};
		walk(root);
		return r;
	}
	function isVisible(el) {
		try {
			const rect = el.getBoundingClientRect();
			if (rect.width < 2 && rect.height < 2) return false;
			const doc = el.ownerDocument || document;
			const view = doc.defaultView || window;
			let node = el;
			while (node && node !== doc.documentElement) {
				const s = view.getComputedStyle(node);
				if (s.display === 'none' || s.visibility === 'hidden') return false;
				const parent = node.parentElement;
				if (parent) { node = parent; continue; }
				const root = node.getRootNode && node.getRootNode();
				if (root && root.host) { node = root.host; continue; }
				break;
			}
			return true;
		} catch (e) { return false; }
	}
	function isEnabled(btn) {
		if (btn.disabled) return false;
		if (btn.getAttribute('aria-disabled') === 'true') return false;
		if (btn.classList && btn.classList.contains('artdeco-button--disabled')) return false;
		return true;
	}
	function btnLabel(btn) {
		return ((btn.getAttribute('aria-label') || '') + ' ' + (btn.innerText || btn.textContent || ''))
			.trim().replace(/\s+/g, ' ');
	}
	function isMessagingChrome(el) {
		if (!el) return false;
		try {
			if (el.closest && el.closest(
				'.msg-overlay-conversation-bubble, .msg-overlay-list-bubble, .msg-form, .msg-conversations-container, .msg-overlay, [data-test-messaging]'
			)) return true;
		} catch (e) {}
		const t = btnLabel(el).toLowerCase();
		return t.includes('conversation') || t.includes('messaging');
	}
	function isExcludedRail(el) {
		try {
			return !!el.closest('aside, [class*="similar-job"], [class*="jobs-similar"], [class*="scaffold-layout__aside"], [class*="people-also-viewed"]');
		} catch (e) { return false; }
	}
	function actionKind(btn) {
		const t = btnLabel(btn).toLowerCase();
		if (btn.hasAttribute('data-live-test-easy-apply-submit-button') || btn.hasAttribute('data-easy-apply-submit-button')) return 'submit';
		if (t.includes('submit application') || t === 'submit' || t.startsWith('submit ')) return 'submit';
		if (btn.hasAttribute('data-live-test-easy-apply-review-button') || btn.hasAttribute('data-easy-apply-review-btn')) return 'review';
		if (btn.hasAttribute('data-live-test-easy-apply-next-button') || btn.hasAttribute('data-easy-apply-next-button')) return 'next';
		if (t.includes('review your application') || t === 'review' || t.startsWith('review ')) return 'review';
		if (t.includes('continue to next step') || t === 'continue' || t.startsWith('continue ')) return 'continue';
		if (t === 'next' || t.startsWith('next ') || t === 'done' || t.startsWith('done ')) return 'next';
		return '';
	}
	const container = resolveApplyContainer();
	if (!container) return { found: false, enabled: false, label: '', kind: '' };
	const priority = ['submit', 'review', 'continue', 'next'];
	const candidates = allInDOM(container, 'button, [role="button"], a[role="button"]')
		.filter(b => !isMessagingChrome(b) && !isExcludedRail(b) && actionKind(b));
	for (const kind of priority) {
		const btn = candidates.find(b => actionKind(b) === kind && isVisible(b));
		if (btn) {
			return {
				found: true,
				enabled: isEnabled(btn),
				label: btnLabel(btn),
				kind: kind,
			};
		}
	}
	return { found: false, enabled: false, label: '', kind: '' };
}`

// Select one current Next/Continue/Review control. Selection is read-only;
// browser input is sent by Go only after a fresh identity and hit-test check.
const jsLinkedInNavigationControl = `(expectedKind, target) => {
` + jsLinkedInApplyContainerFn + `
	function allInDOM(root, sel) {
		const r = [];
		const walk = (node) => {
			if (!node) return;
			try {
				if (node.querySelectorAll) r.push(...node.querySelectorAll(sel));
			} catch (e) {}
			let kids = [];
			try { kids = node.querySelectorAll ? [...node.querySelectorAll('*')] : []; } catch (e) {}
			for (const el of kids) {
				if (el.shadowRoot) walk(el.shadowRoot);
			}
		};
		walk(root);
		return r;
	}
	function isVisible(el) {
		try {
			const rect = el.getBoundingClientRect();
			if (rect.width < 2 && rect.height < 2) return false;
			for (let node = el; node; node = node.parentElement || (node.getRootNode && node.getRootNode().host)) {
				const s = getComputedStyle(node);
				if (node.hidden || node.inert || node.getAttribute('aria-hidden') === 'true' || s.display === 'none' || s.visibility === 'hidden') return false;
			}
			return true;
		} catch (e) { return false; }
	}
	function isEnabled(btn) {
		if (btn.disabled) return false;
		if (btn.getAttribute('aria-disabled') === 'true') return false;
		return true;
	}
	function btnLabel(btn) {
		return ((btn.getAttribute('aria-label') || '') + ' ' + (btn.innerText || btn.textContent || ''))
			.trim().replace(/\s+/g, ' ');
	}
	function actionKind(btn) {
		const t = btnLabel(btn).toLowerCase();
		if (btn.hasAttribute('data-live-test-easy-apply-submit-button') || btn.hasAttribute('data-easy-apply-submit-button')) return 'submit';
		if (t.includes('submit application') || t === 'submit' || t.startsWith('submit ')) return 'submit';
		if (btn.hasAttribute('data-live-test-easy-apply-review-button') || btn.hasAttribute('data-easy-apply-review-btn')) return 'review';
		if (btn.hasAttribute('data-live-test-easy-apply-next-button') || btn.hasAttribute('data-easy-apply-next-button')) return 'next';
		if (t.includes('review your application') || t === 'review' || t.startsWith('review ')) return 'review';
		if (t.includes('continue to next step') || t === 'continue' || t.startsWith('continue ')) return 'continue';
		if (t === 'next' || t.startsWith('next ') || t === 'done' || t.startsWith('done ')) return 'next';
		return '';
	}
	const container = resolveApplyContainer();
	if (!container) return target ? null : { found: false, label: 'apply container not found', kind: '' };
	const navKinds = ['review', 'continue', 'next'];
	const candidates = allInDOM(container, 'button, [role="button"], a[role="button"]')
		.filter(b => navKinds.includes(actionKind(b)) && isVisible(b) && isEnabled(b));
	for (const kind of (expectedKind ? [expectedKind] : navKinds)) {
		const matching = candidates.filter(b => actionKind(b) === kind);
		if (matching.length > 1) return target ? null : { found: false, label: 'ambiguous navigation CTA', kind: '' };
		if (matching.length === 1) return target ? matching[0] : { found: true, label: btnLabel(matching[0]), kind };
	}
	return target ? null : { found: false, label: 'no navigation CTA', kind: '' };
}`

// jsLinkedInAtFinalReviewFunction is shared by prepare completion, jsScanFields, and the visible-input probe.
// Relies on resolveApplyContainer() from jsLinkedInApplyContainerFn being in scope (injected by init()).
const jsLinkedInAtFinalReviewFunction = `function linkedInAtFinalReviewPage() {
	function isVisible(el) {
		try {
			const rect = el.getBoundingClientRect();
			if (rect.width < 2 && rect.height < 2) return false;
			let node = el;
			while (node && node !== document.documentElement) {
				const s = window.getComputedStyle(node);
				if (s.display === 'none' || s.visibility === 'hidden') return false;
				node = node.parentElement;
			}
			return true;
		} catch (e) { return false; }
	}
	function isSubmitBtn(btn) {
		const t = ((btn.getAttribute('aria-label') || '') + ' ' + (btn.textContent || '')).toLowerCase();
		if (btn.hasAttribute('data-live-test-easy-apply-submit-button') || btn.hasAttribute('data-easy-apply-submit-button')) return true;
		return t.includes('submit application') || t === 'submit' || t.startsWith('submit ');
	}
	const container = resolveApplyContainer();
	if (!container) return false;
	const shells = [container];
	for (const shell of shells) {
		if (!isVisible(shell)) continue;
		const headings = [...shell.querySelectorAll('h1,h2,h3,h4,legend,[role="heading"]')].filter(isVisible);
		const hasReviewHeading = headings.some(h => {
			const t = (h.textContent || '').toLowerCase().replace(/\s+/g, ' ').trim();
			return t.includes('review') && t.includes('application');
		});
		const submitBtn = [...shell.querySelectorAll('button,[role="button"]')].find(b => isVisible(b) && isSubmitBtn(b));
		if (hasReviewHeading && submitBtn) return true;
	}
	return false;
}`

const jsLinkedInAtFinalReview = `() => {
` + jsLinkedInApplyContainerFn + `
` + jsLinkedInAtFinalReviewFunction + `
	return linkedInAtFinalReviewPage();
}`

func linkedInPrepareScanComplete(primaryKind string, atFinalReview bool) bool {
	if applyPrimaryIsSubmit(primaryKind) {
		return true
	}
	return atFinalReview
}

func (b *Bot) linkedInPrepareAtFinalReview(page *rod.Page) bool {
	tryEval := func(p *rod.Page) (bool, error) {
		res, evalErr := p.Timeout(5 * time.Second).Eval(jsLinkedInAtFinalReview)
		if evalErr != nil {
			return false, evalErr
		}
		return res.Value.Bool(), nil
	}
	ok, err := tryEval(page)
	if err == nil && ok {
		return true
	}
	frames, _ := page.Elements("iframe, frame")
	for _, fr := range frames {
		fp, ferr := fr.Frame()
		if ferr != nil || fp == nil {
			continue
		}
		if fok, ferr := tryEval(fp); ferr == nil && fok {
			return true
		}
	}
	return false
}

func (b *Bot) peekEasyApplyPrimary(page *rod.Page) (label, kind string, found, enabled bool, err error) {
	tryEval := func(p *rod.Page) (string, string, bool, bool, error) {
		res, evalErr := p.Timeout(10 * time.Second).Eval(jsFindApplyPrimary)
		if evalErr != nil {
			return "", "", false, false, evalErr
		}
		v := res.Value
		return v.Get("label").String(), v.Get("kind").String(), v.Get("found").Bool(), v.Get("enabled").Bool(), nil
	}
	label, kind, found, enabled, err = tryEval(page)
	if err != nil || found {
		return label, kind, found, enabled, err
	}
	frames, frameErr := page.Elements("iframe, frame")
	if frameErr != nil {
		return label, kind, false, false, nil
	}
	for _, fr := range frames {
		fp, ferr := fr.Frame()
		if ferr != nil || fp == nil {
			continue
		}
		fl, fk, ff, fe, ferr := tryEval(fp)
		if ferr != nil {
			continue
		}
		if ff {
			return fl, fk, ff, fe, nil
		}
	}
	return label, kind, false, false, nil
}

func (b *Bot) clickEasyApplyNavigation(ctx context.Context, page *rod.Page, verify func(context.Context) error) (label string, ok bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pages := []*rod.Page{page.Context(ctx)}
	if frames, err := page.Elements("iframe, frame"); err == nil {
		for _, frame := range frames {
			if fp, err := frame.Frame(); err == nil && fp != nil {
				pages = append(pages, fp.Context(ctx))
			}
		}
	}
	var expectedKind, expectedLabel string
	for _, p := range pages {
		for refresh := 0; refresh < 3; refresh++ {
			read, err := p.Eval(jsLinkedInNavigationControl, "", false)
			if err != nil {
				return "", false, err
			}
			if read != nil && read.Value.Get("label").String() == "ambiguous navigation CTA" {
				return "", false, recovery.Fail(recovery.Stale, fmt.Errorf("multiple current navigation controls have the same action"))
			}
			if read == nil || !read.Value.Get("found").Bool() {
				if expectedKind != "" {
					return expectedLabel, false, recovery.Fail(recovery.Stale, fmt.Errorf("navigation control disappeared before click"))
				}
				break
			}
			label, kind := read.Value.Get("label").String(), read.Value.Get("kind").String()
			if expectedKind == "" {
				expectedKind, expectedLabel = kind, label
			} else if kind != expectedKind || label != expectedLabel {
				return expectedLabel, false, recovery.Fail(recovery.Stale, fmt.Errorf("navigation action changed before click"))
			}
			button, err := p.ElementByJS(rod.Eval(jsLinkedInNavigationControl, kind, true))
			if err != nil {
				return label, false, err
			}
			if _, err := button.Eval(`()=>this.scrollIntoView({block:'center',behavior:'instant'})`); err != nil {
				return label, false, err
			}
			if b.cfg.DryRun {
				if verify != nil {
					if err := verify(ctx); err != nil {
						return label, false, err
					}
				}
				// A native pointer click can hit a replacement Submit button. Revalidate
				// and activate only the same, explicit navigation node in one JS turn.
				ok, err := button.Eval(`(kind,label)=>{
 if(!this.isConnected||this.tagName!=="BUTTON"||this.form&&this.type!=="button"||this.hasAttribute("formaction")||
 this!==(`+jsLinkedInNavigationControl+`)(kind,true))return false;
 const names=[this.innerText,this.getAttribute('aria-label'),this.title].filter(Boolean);
 if(!names.length||!names.every(t=>/^(next|continue|continue to next step|review|review (your )?application)$/i.test(t.trim())))return false;
 this.click();return true
 }`, kind, label)
				if err != nil {
					return label, false, err
				}
				if !ok.Value.Bool() {
					return label, false, errDryRun
				}
				return label, true, nil
			}
			point, err := linkedInNativeClickPoint(ctx, button)
			if p.IsIframe() {
				point, err = button.Context(ctx).Interactable()
			}
			if err != nil {
				return label, false, err
			}
			if err := moveBoundedMouse(ctx, p, *point); err != nil {
				return label, false, err
			}
			if verify != nil {
				if err := verify(ctx); err != nil {
					return label, false, err
				}
			}
			fresh, err := button.Eval(`(kind,label)=>this===(`+jsLinkedInNavigationControl+`)(kind,true)&&((this.getAttribute('aria-label')||'')+' '+(this.innerText||this.textContent||'')).trim().replace(/\s+/g,' ')===label`, kind, label)
			if err != nil {
				return label, false, err
			}
			if fresh == nil || !fresh.Value.Bool() {
				continue
			}
			if !p.IsIframe() {
				if _, err := linkedInNativeClickPoint(ctx, button); err != nil {
					return label, false, err
				}
			}
			if verify != nil {
				if err := verify(ctx); err != nil {
					return label, false, err
				}
			}
			fresh, err = button.Eval(`(kind,label)=>this===(`+jsLinkedInNavigationControl+`)(kind,true)&&((this.getAttribute('aria-label')||'')+' '+(this.innerText||this.textContent||'')).trim().replace(/\s+/g,' ')===label`, kind, label)
			if err != nil {
				return label, false, err
			}
			if fresh == nil || !fresh.Value.Bool() {
				continue
			}
			if !p.IsIframe() {
				point, err = probeLinkedInNativeClickPoint(ctx, button)
			} else {
				point, err = button.Context(ctx).Interactable()
			}
			if err != nil {
				return label, false, err
			}
			if err := clickBoundedMouse(ctx, p, *point); err != nil {
				return label, false, err
			}
			return label, true, nil
		}
	}
	return "no navigation CTA", false, recovery.Fail(recovery.Stale, fmt.Errorf("navigation control is missing, ambiguous or changed before click"))
}

func applyPrimaryIsSubmit(kind string) bool {
	return strings.EqualFold(kind, "submit")
}

func applyPrimaryAllowsPrepareNav(kind string) bool {
	switch strings.ToLower(kind) {
	case "review", "continue", "next":
		return true
	default:
		return false
	}
}
