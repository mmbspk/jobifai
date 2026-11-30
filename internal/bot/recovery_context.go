package bot

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/jobpage"
	"github.com/user/jobifai/internal/recovery"
)

type formRecoveryContextKey struct{}
type formRecoveryContext struct {
	job   linkedInJob
	guard func(context.Context) error
}

func withFormRecovery(ctx context.Context, job linkedInJob, guard func(context.Context) error) context.Context {
	return context.WithValue(ctx, formRecoveryContextKey{}, formRecoveryContext{job: job, guard: guard})
}
func formRecoveryTarget(ctx context.Context) (linkedInJob, bool) {
	scope, ok := ctx.Value(formRecoveryContextKey{}).(formRecoveryContext)
	return scope.job, ok
}
func checkRecoveryBrowserGuard(ctx context.Context) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if scope, ok := ctx.Value(formRecoveryContextKey{}).(formRecoveryContext); ok && scope.guard != nil {
		return scope.guard(ctx)
	}
	return nil
}
func (b *Bot) formRecoveryGuard(page *rod.Page, lazy *lazyDocGen, ac *AttemptContext) func(context.Context) error {
	return func(ctx context.Context) error {
		if b.stopped(ctx) {
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return context.Canceled
		}
		if err := b.ensureAnswerFactsCurrent(lazy); err != nil {
			return err
		}
		if err := b.checkAdaptiveSideEffect(); err != nil {
			return err
		}
		if err := killSwitchCheck(b.cfg.EngineStore, ac); err != nil {
			return err
		}
		if b.cfg.Platform == domain.PlatformSeek {
			return verifyAdaptiveSeekIdentity(ctx, page, lazy, false)
		}
		if lazy == nil || page == nil {
			return recovery.Fail(recovery.InvalidScope, nil)
		}
		r, err := resolveLinkedInJob(page.Context(ctx), linkedInExpectedID(lazy.job.URL), false, lazy.job)
		if err != nil {
			return err
		}
		if !r.IdentityVerified {
			return fmt.Errorf("%w: recovery left intended listing", errLinkedInIdentity)
		}
		if lazy.job.Company != "" {
			if r.Company == "" {
				// A missing native company marker gets a new local ownership proof, not
				// an assumed name or another model's authority to act.
				target := jobpage.Target{URL: lazy.job.URL, Title: lazy.job.Title, Company: lazy.job.Company}
				if _, err := jobpage.NewBrowserPage(page, jobpage.Baseline{}).Capture(ctx, target, jobpage.DefaultLimits()); err != nil {
					return err
				}
			} else if !sameRecoveryCompany(r.Company, lazy.job.Company) {
				return fmt.Errorf("%w: recovery employer changed", errLinkedInIdentity)
			}
		}
		return nil
	}
}
func sameRecoveryCompany(a, b string) bool {
	normalize := func(s string) string {
		return strings.TrimRight(strings.ToLower(strings.Join(strings.Fields(s), " ")), ".,")
	}
	return normalize(a) == normalize(b)
}
func (b *Bot) recoverCurrentForm(ctx context.Context, page *rod.Page, known []formField) ([]formField, error) {
	if b.cfg.RecoveryModel == nil && b.cfg.RecoveryStore == nil {
		return known, nil
	}
	job, _ := formRecoveryTarget(ctx)
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return nil, err
	}
	return b.recoverFormStructure(ctx, page, known, job)
}

func (b *Bot) fillRecoveredLegacyField(ctx context.Context, page *rod.Page, lazy *lazyDocGen, field formField) (bool, error) {
	if lazy == nil {
		return false, errUnresolvedLegacyControl
	}
	resolution, ok := lazy.answerPlan[legacyFieldKey(field)]
	current, found := lazy.answerSnapshot.FieldByRef(resolution.Ref)
	if !ok || !found || resolution.Pending {
		return false, errUnresolvedLegacyControl
	}
	if resolution.Action == ActionSkip {
		// The legacy caller uses this boolean as its readiness gate. A permitted
		// optional omission is ready to advance, without claiming an accepted fill
		// or publishing answer/control evidence.
		return true, nil
	}
	if resolution.Action != ActionFill || resolution.Value == "" {
		return false, errUnresolvedLegacyControl
	}
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return false, err
	}
	result := fillAdaptiveControl(ctx, page, current, resolution.Value, b.currentProfile())
	if result.Err != nil {
		_ = invalidateRecoveredFormFields(ctx, []formField{field})
		return false, result.Err
	}
	if !result.Filled {
		return false, errUnresolvedLegacyControl
	}
	if err := b.markLegacyAnswerFilled(ctx, lazy, field, resolution.Value); err != nil {
		return true, err
	}
	return true, nil
}
func (b *Bot) recoveredAnswerFillRecorder(page *rod.Page, fields []formField, ids map[string]string) func(context.Context, SnapField, FieldResolution) error {
	record := b.answerFillRecorder(ids)
	return func(ctx context.Context, field SnapField, resolution FieldResolution) error {
		if err := record(ctx, field, resolution); err != nil {
			return err
		}
		return promoteRecoveredFormFields(ctx, page, fields)
	}
}
