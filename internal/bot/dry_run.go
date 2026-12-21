package bot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/domain"
)

// EnableDryRun is a startup-only, one-way switch. Never infer it from a
// review preference, a score override or an individual client request.
func (m *Manager) EnableDryRun() { m.dryRun = true }
func (m *Manager) DryRun() bool  { return m.dryRun }

var errDryRun = errors.New("submission disabled in dry-run mode")

// Scan only native forms. Never dispatch a submit-capable engine or follow
// external handoffs. Callers must finish the attempt without counting a job.
func (b *Bot) scanDryRun(ctx context.Context, page *rod.Page, lazy *lazyDocGen) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if lazy == nil || page == nil || lazy.job.ID == "" {
		return fmt.Errorf("%w: missing job or page", errDryRun)
	}
	lazy.reviewPrepareOnly = true
	lazy.dryRunScan = true
	lazy.prepareScanComplete = false
	switch b.cfg.Platform {
	case domain.PlatformLinkedIn:
		return b.easyApply(ctx, page, lazy)
	case domain.PlatformSeek:
		if err := unresolvedSubmission(b.cfg.DB, b.cfg.UserID, lazy.job.ID, lazy.job.URL, lazy.attemptID); err != nil {
			return err
		}
		if err := page.Context(ctx).Timeout(30 * time.Second).WaitLoad(); err != nil {
			return err
		}
		if err := verifyAdaptiveSeekIdentity(ctx, page, lazy, true); err != nil {
			return err
		}
		return b.scanSeekReview(ctx, page.Context(ctx), lazy, lazy.job.URL)
	default:
		return fmt.Errorf("%w: unsupported platform", errDryRun)
	}
}

func (b *Bot) finishDryRun(ctx context.Context, ac *AttemptContext, lazy *lazyDocGen, err error) error {
	if err == nil {
		err = ctx.Err()
	}
	if b.holdBeforeApplication(ctx, ac, err) {
		return err
	}
	if err == nil && (lazy == nil || !lazy.prepareScanComplete || lazy.policyBlocked() || lazy.holdStage != "") {
		err = fmt.Errorf("%w: final review not verified", errDryRun)
	}
	if err != nil {
		finishAttempt(b.cfg.DB, ac, classifyApplyOutcome(err), "dry_run", "dry_run_incomplete", err.Error())
		b.log.Warn().Err(err).Msg("Dry run stopped before submission")
		return err
	}
	finishAttempt(b.cfg.DB, ac, OutcomeBlocked, "dry_run", "dry_run_complete", "")
	b.log.Info().Msg("Dry run reached final review. No application submitted.")
	return nil
}

// Recheck the exact node in the same JS turn as the click. A changed label,
// native submit control or ambiguous action is never navigation in a dry run.
func drySeekAdvance(button *rod.Element) error {
	result, err := button.Eval(`function(){
 if (!this.isConnected || this.disabled || this.type!=="button" ||
 this.dataset.testid!=="continue-button" || this.hasAttribute("formaction") ||
 this.getAttribute("aria-disabled")==="true") return false;
 const labels=[this.innerText,this.getAttribute("aria-label"),this.title].filter(Boolean);
 if (!labels.length || !labels.every(t=>/^(continue|next|review|review application)$/i.test(t.trim())))return false;
 this.click();return true
 }`)
	if err != nil {
		return err
	}
	if !result.Value.Bool() {
		return fmt.Errorf("%w: unverified SEEK navigation", errDryRun)
	}
	return nil
}
