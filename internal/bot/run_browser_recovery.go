package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/user/jobifai/internal/domain"
)

type runBrowserOwner struct {
	startedAt time.Time
	browser   **rod.Browser
	page      **rod.Page
	used      bool
	reopen    func(context.Context) (*rod.Browser, *rod.Page, error)
}

func (b *Bot) installRunBrowser(br **rod.Browser, page **rod.Page) func() {
	owner := &runBrowserOwner{browser: br, page: page, reopen: b.launchBrowser, startedAt: time.Now().UTC()}
	b.mu.Lock()
	b.runBrowser = owner
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		if b.runBrowser == owner {
			b.runBrowser = nil
		}
		b.mu.Unlock()
	}
}

func browserTransportLost(err error) bool {
	if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
		return true
	}
	for depth := 0; err != nil && depth < 12; depth, err = depth+1, errors.Unwrap(err) {
		message := strings.ToLower(err.Error())
		if strings.Contains(message, "closed network connection") || strings.Contains(message, "websocket: close") || strings.Contains(message, "broken pipe") || strings.Contains(message, "websocket: bad close code") {
			return true
		}
	}
	return false
}

func (b *Bot) currentRunBrowser(br *rod.Browser, page *rod.Page) (*rod.Browser, *rod.Page) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if owner := b.runBrowser; owner != nil {
		return *owner.browser, *owner.page
	}
	return br, page
}

// Reconnection belongs to the current run and is allowed once, only outside an
// uncertain Submit. It refreshes the owning runner as well as the current read.
func (b *Bot) recoverRunBrowser(ctx context.Context) (*rod.Browser, *rod.Page, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if b.stopped(ctx) {
		return nil, nil, context.Canceled
	}
	if err := b.checkAdaptiveSideEffect(); err != nil {
		return nil, nil, err
	}
	b.mu.Lock()
	owner := b.runBrowser
	if owner == nil || owner.used {
		b.mu.Unlock()
		return nil, nil, fmt.Errorf("run browser reconnection unavailable or exhausted")
	}
	owner.used = true
	b.mu.Unlock()
	if b.cfg.DB != nil {
		probe, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		var pending int
		err := b.cfg.DB.QueryRowContext(probe, `SELECT count(*) FROM apply_attempts WHERE user_id=? AND datetime(started_at)>=datetime(?) AND (outcome='submission_unknown' OR (stage='submit_dispatch' AND outcome='in_progress'))`, b.cfg.UserID, owner.startedAt.Format(time.RFC3339Nano)).Scan(&pending)
		cancel()
		if err != nil || pending != 0 {
			return nil, nil, fmt.Errorf("%w: browser reconnection cannot exclude Submit uncertainty", errLinkedInSubmissionUnknown)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if b.stopped(ctx) {
		return nil, nil, context.Canceled
	}
	if b.cfg.Settings.Browser.RemoteDebugPort == 0 {
		_ = (*owner.browser).Timeout(3 * time.Second).Close()
	}
	br, page, err := owner.reopen(ctx)
	if err != nil {
		return nil, nil, err
	}
	if br == nil || page == nil {
		return nil, nil, errors.New("browser reconnection returned no browser or page")
	}
	if ctx.Err() != nil || b.stopped(ctx) {
		if b.cfg.Settings.Browser.RemoteDebugPort == 0 {
			_ = br.Timeout(3 * time.Second).Close()
		}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, context.Canceled
	}
	b.mu.Lock()
	*owner.browser, *owner.page = br, page
	b.mu.Unlock()
	b.noteListingHealthy()
	b.log.Info().Msg("browser: run connection recovered before listing input")
	return br, page, nil
}

func (b *Bot) openRunJobPage(ctx context.Context, br *rod.Browser, target string) (*rod.Page, error) {
	br, _ = b.currentRunBrowser(br, nil)
	page, err := br.Context(ctx).Page(proto.TargetCreateTarget{URL: target})
	if err == nil || !browserTransportLost(err) {
		return page, err
	}
	b.mu.Lock()
	owned := b.runBrowser != nil
	b.mu.Unlock()
	if !owned {
		return nil, err
	}
	recovered, _, recoveryErr := b.recoverRunBrowser(ctx)
	if recoveryErr != nil {
		b.stopRunBrowserRecovery(recoveryErr)
		return nil, recoveryErr
	}
	page, err = recovered.Context(ctx).Page(proto.TargetCreateTarget{URL: target})
	if browserTransportLost(err) {
		b.stopRunBrowserRecovery(err)
	}
	return page, err
}

func (b *Bot) stopRunBrowserRecovery(err error) {
	reason := "browser connection recovery failed"
	if errors.Is(err, errLinkedInSubmissionUnknown) {
		reason = "browser recovery held by submission uncertainty"
	}
	b.log.Error().Err(err).Msg(reason)
	b.mu.Lock()
	b.state = domain.BotStateError
	b.automaticStopReason = reason
	b.mu.Unlock()
	b.Stop()
}
