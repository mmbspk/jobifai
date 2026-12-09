package bot

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/recovery"
)

type searchFailureMetadata struct {
	Kind              string        `json:"kind"`
	Action            string        `json:"action"`
	Code              recovery.Code `json:"code,omitempty"`
	CauseCode         recovery.Code `json:"cause_code,omitempty"`
	Captures          int           `json:"captures"`
	Proposals         int           `json:"proposals"`
	Verifications     int           `json:"verifications"`
	Actions           int           `json:"actions"`
	ProjectedNodes    int           `json:"projected_nodes"`
	TraversalNodes    int           `json:"traversal_nodes"`
	ProjectionDepth   int           `json:"projection_depth"`
	ProjectionBound   string        `json:"projection_bound,omitempty"`
	Loading           bool          `json:"loading"`
	NavigationPending bool          `json:"navigation_pending"`
}

func safeRecoveryCode(code recovery.Code) recovery.Code {
	switch code {
	case recovery.Unrecognized, recovery.InvalidScope, recovery.Stale, recovery.InvalidPlan, recovery.InvalidVerdict, recovery.Rejected, recovery.NoProgress, recovery.Unchanged, recovery.Exhausted, recovery.BudgetExceeded, recovery.AuthRequired, recovery.IdentityConflict, recovery.SubmissionUnknown, recovery.PersistenceFailed, recovery.ProviderFailed:
		return code
	}
	return ""
}

func searchRecoveryFailureMetadata(req searchRecoveryRequest, err error, metrics recovery.Metrics, data searchRecoveryData) searchFailureMetadata {
	action := "read"
	if req.Action == "advance" {
		action = "advance"
	}
	code := safeRecoveryCode(recovery.ErrorCode(err))
	var cause recovery.Code
	for inner, depth := errors.Unwrap(err), 0; inner != nil && depth < 8; inner, depth = errors.Unwrap(inner), depth+1 {
		if candidate := safeRecoveryCode(recovery.ErrorCode(inner)); candidate != "" && candidate != code {
			cause = candidate
			break
		}
	}
	bound := ""
	switch data.TruncationReason {
	case "semantic_nodes", "semantic_depth", "traversal_nodes", "native_inventory":
		bound = data.TruncationReason
	}
	clamp := func(value int) int {
		if value < 0 {
			return 0
		}
		if value > 100000 {
			return 100000
		}
		return value
	}
	return searchFailureMetadata{"native_search_failure", action, code, cause, clamp(metrics.Captures), clamp(metrics.Proposals), clamp(metrics.Verifications), clamp(metrics.Actions), len(data.Nodes), clamp(data.CaptureNodes), clamp(data.CaptureDepth), bound, data.Loading, data.NavigationPending}
}

func (b *Bot) logSearchRecoveryFailure(req searchRecoveryRequest, err error, metrics recovery.Metrics, data searchRecoveryData) {
	metadata := searchRecoveryFailureMetadata(req, err, metrics, data)
	raw, _ := json.Marshal(metadata)
	b.log.Warn().RawJSON("recovery_diagnostic", raw).Msg("search: bounded recovery failed")
}

// Artifact capture remains opt-in and on the validated native origin family.
// Raw projections/pages stay private; log metadata contains only counts/codes.
func (b *Bot) saveSearchBoundaryFailure(ctx context.Context, page *rod.Page, req searchRecoveryRequest, err error) {
	if err == nil || page == nil {
		return
	}
	if directory := saveSearchScopeDiagnostic(page.Context(context.WithoutCancel(ctx)), req); directory != "" {
		b.log.Info().Str("path", directory).Msg("search: private boundary diagnostic saved")
	}
}
