package browser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// ErrSeekBrowserUnsupported must not be treated as a successful empty search
// or an authentication failure that can be fixed by repeatedly signing in.
var ErrSeekBrowserUnsupported = errors.New("SEEK's browser compatibility page could not be cleared. Open the SEEK session browser and use Continue and remind me later, or update Chrome/Chromium, then reconnect the session")

func isSeekBrowserUpgrade(pageURL string) bool {
	u, err := url.Parse(pageURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return seekHost(host) && strings.TrimRight(u.Path, "/") == "/browser-upgrade"
}

// CheckSeekBrowser rejects SEEK's explicit unsupported-browser redirect.
func CheckSeekBrowser(page *rod.Page) error {
	info, err := page.Timeout(5 * time.Second).Info()
	if err != nil {
		return err
	}
	if isSeekBrowserUpgrade(info.URL) {
		return ErrSeekBrowserUnsupported
	}
	return nil
}

// RecoverSeekBrowserUpgrade uses SEEK's own compatibility acknowledgement.
// It preserves the real installed browser identity and returns to the caller's
// intended URL once. A remaining upgrade page must never reach job evaluation.
func RecoverSeekBrowserUpgrade(page *rod.Page, intendedURL string) error {
	if err := CheckSeekBrowser(page); !errors.Is(err, ErrSeekBrowserUnsupported) {
		return err
	}
	target, err := url.Parse(intendedURL)
	if err != nil || seekIssuer(target) == "" {
		return fmt.Errorf("%w: intended SEEK page is invalid", ErrSeekBrowserUnsupported)
	}
	info, err := page.Info()
	if err != nil {
		return err
	}
	notice, err := url.Parse(info.URL)
	if err != nil {
		return err
	}
	if seekIssuer(notice) != seekIssuer(target) {
		return fmt.Errorf("%w: compatibility notice belongs to another SEEK issuer", ErrSeekBrowserUnsupported)
	}
	if next := notice.Query().Get("continue"); next != "" {
		nextURL, parseErr := url.Parse(next)
		if parseErr != nil {
			return ErrSeekBrowserUnsupported
		}
		nextURL = notice.ResolveReference(nextURL)
		if seekIssuer(nextURL) != seekIssuer(target) {
			return fmt.Errorf("%w: compatibility notice points outside the intended SEEK site", ErrSeekBrowserUnsupported)
		}
		if strings.HasPrefix(target.Path, "/job/") && strings.TrimRight(nextURL.Path, "/") != strings.TrimRight(target.Path, "/") {
			return fmt.Errorf("%w: compatibility notice points to another listing", ErrSeekBrowserUnsupported)
		}
	}
	ctx, cancel := context.WithTimeout(page.GetContext(), 12*time.Second)
	defer cancel()
	page = page.Context(ctx)
	epoch := fmt.Sprintf("seek-compatibility-%d", time.Now().UnixNano())
	button, err := page.ElementByJS(rod.Eval(`(epoch) => {`+seekCompatibilityControls+`
		const buttons = continueControls();
		if (buttons.length !== 1) return null;
		globalThis.__jobifaiSeekCompatibility = {epoch, element: buttons[0], url: location.href, acknowledgement: acknowledgementCookie()};
		return buttons[0];
	}`, epoch))
	if err != nil {
		return fmt.Errorf("%w: SEEK's continue option is unavailable", ErrSeekBrowserUnsupported)
	}
	if err := validateSeekContinueLink(button, notice, target); err != nil {
		return err
	}
	if err := button.ScrollIntoView(); err != nil {
		return fmt.Errorf("%w: SEEK's continue option could not be brought into view", ErrSeekBrowserUnsupported)
	}
	point, err := button.Interactable()
	if err != nil {
		return fmt.Errorf("%w: SEEK's continue option is not interactable", ErrSeekBrowserUnsupported)
	}
	if err := page.Mouse.MoveTo(*point); err != nil {
		return err
	}
	current, err := page.Eval(`(epoch,x,y) => {`+seekCompatibilityControls+`
		const frame = globalThis.__jobifaiSeekCompatibility, buttons = continueControls();
		if (!frame || frame.epoch !== epoch || frame.url !== location.href || buttons.length !== 1 || buttons[0] !== frame.element) return false;
		const hit = document.elementFromPoint(x,y);
		return !!hit && (hit === frame.element || frame.element.contains(hit));
	}`, epoch, point.X, point.Y)
	if err != nil || current == nil || !current.Value.Bool() {
		return fmt.Errorf("%w: SEEK's continue option changed before acknowledgement", ErrSeekBrowserUnsupported)
	}
	if err := validateSeekContinueLink(button, notice, target); err != nil {
		return err
	}
	if err := page.Mouse.Click(proto.InputMouseButtonLeft, 1); err != nil {
		return fmt.Errorf("%w: could not acknowledge SEEK's compatibility notice", ErrSeekBrowserUnsupported)
	}
	// A load wait can return immediately for the already-loaded notice. Observe
	// the acknowledgement/departure first so a delayed native cookie write is
	// not interrupted by restoring the declared destination.
	if err := waitSeekCompatibilityAcknowledgement(page, epoch, target); err != nil {
		return err
	}
	// The notice may send users to the home page if its continue query is absent.
	// Always restore the declared destination, never scrape that fallback page.
	afterAcknowledgement, err := page.Info()
	if err != nil {
		return err
	}
	if afterAcknowledgement.URL != intendedURL {
		if err := page.Navigate(intendedURL); err != nil {
			return err
		}
	}
	_ = page.WaitLoad()
	_ = page.WaitStable(500 * time.Millisecond)
	if err := CheckSeekBrowser(page); err != nil {
		return err
	}
	currentInfo, err := page.Info()
	if err != nil {
		return err
	}
	currentURL, err := url.Parse(currentInfo.URL)
	if err != nil || seekIssuer(currentURL) != seekIssuer(target) || seekListingConflict(target, currentURL) {
		return fmt.Errorf("%w: restored page does not match the intended SEEK site", ErrSeekBrowserUnsupported)
	}
	return nil
}

const seekCompatibilityControls = `
 const visible = el => {
  if (!el || !el.isConnected) return false;
  const rect = el.getBoundingClientRect();
  if (rect.width <= 0 || rect.height <= 0) return false;
  for (let node = el; node; node = node.parentElement || (node.getRootNode && node.getRootNode().host)) {
   const style = getComputedStyle(node);
   if (node.hidden || node.getAttribute('aria-hidden') === 'true' || style.display === 'none' || style.visibility === 'hidden' || style.visibility === 'collapse' || Number(style.opacity) === 0) return false;
  }
  return true;
 };
 const continueControls = () => [...document.querySelectorAll('button,[role="button"],a[href]')].filter(el =>
  visible(el) && !el.disabled && el.getAttribute('aria-disabled') !== 'true' &&
  /^Continue and remind me later$/i.test((el.getAttribute('aria-label') || el.innerText || el.textContent || '').replace(/\s+/g,' ').trim()));
 const acknowledgementCookie = () => (document.cookie.split(';').map(value => value.trim()).find(value => value.startsWith('UpdateBrowserMessage=')) || '');
`

func validateSeekContinueLink(button *rod.Element, notice, target *url.URL) error {
	tag, err := button.Property("tagName")
	if err != nil {
		return err
	}
	if !strings.EqualFold(tag.String(), "a") {
		return nil
	}
	href, err := button.Attribute("href")
	if err != nil || href == nil {
		return fmt.Errorf("%w: SEEK's continue link is unavailable", ErrSeekBrowserUnsupported)
	}
	next, err := url.Parse(*href)
	if err != nil {
		return ErrSeekBrowserUnsupported
	}
	next = notice.ResolveReference(next)
	if seekIssuer(next) != seekIssuer(target) || seekListingConflict(target, next) {
		return fmt.Errorf("%w: SEEK's continue link points outside the intended page", ErrSeekBrowserUnsupported)
	}
	return nil
}

func seekListingConflict(target, current *url.URL) bool {
	return strings.HasPrefix(target.Path, "/job/") && strings.HasPrefix(current.Path, "/job/") && strings.TrimRight(target.Path, "/") != strings.TrimRight(current.Path, "/")
}

func waitSeekCompatibilityAcknowledgement(page *rod.Page, epoch string, target *url.URL) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := page.GetContext().Err(); err != nil {
			return fmt.Errorf("%w: acknowledgement was not confirmed: %w", ErrSeekBrowserUnsupported, err)
		}
		info, err := page.Info()
		if err == nil {
			current, parseErr := url.Parse(info.URL)
			if parseErr != nil || seekIssuer(current) != seekIssuer(target) || seekListingConflict(target, current) {
				return fmt.Errorf("%w: acknowledgement left the intended SEEK site", ErrSeekBrowserUnsupported)
			}
			state, stateErr := page.Eval(`(epoch) => {`+seekCompatibilityControls+`
			 const frame = globalThis.__jobifaiSeekCompatibility;
			 const changed = !!frame && frame.epoch === epoch && acknowledgementCookie() !== '' && acknowledgementCookie() !== frame.acknowledgement;
			 return {changed, visible: continueControls().length > 0};
			}`, epoch)
			if stateErr == nil && state != nil && (state.Value.Get("changed").Bool() || !isSeekBrowserUpgrade(info.URL) && !state.Value.Get("visible").Bool()) {
				_ = page.WaitLoad()
				_ = page.WaitStable(200 * time.Millisecond)
				return nil
			}
		}
		select {
		case <-page.GetContext().Done():
		case <-ticker.C:
		}
	}
}

func seekHost(host string) bool {
	host = strings.ToLower(host)
	return host == "seek.com" || strings.HasSuffix(host, ".seek.com") || host == "seek.com.au" || strings.HasSuffix(host, ".seek.com.au") || host == "seek.co.nz" || strings.HasSuffix(host, ".seek.co.nz")
}

// Canonical and regional host aliases may identify the same SEEK issuer.
// Preserve strict TLS/origin boundaries and do not merge AU with NZ.
func seekIssuer(u *url.URL) string {
	if u == nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") || !seekHost(u.Hostname()) {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "seek.com", "www.seek.com", "au.seek.com", "seek.com.au", "www.seek.com.au":
		return "seek-au"
	case "nz.seek.com", "seek.co.nz", "www.seek.co.nz":
		return "seek-nz"
	default:
		return host
	}
}
