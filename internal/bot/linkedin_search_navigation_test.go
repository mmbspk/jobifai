package bot

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func TestLinkedInWorkplaceNavigationRetryRequiresOriginalNativeScope(t *testing.T) {
	req := linkedInCriteriaRequest()
	req.ExpectedURL += "&f_WT=2%2C3"
	current := linkedInDroppedCriteriaURL + "&f_SAL=f_SA_id_225001:272001"
	retry := linkedInNativeWorkplaceNavigationURL(req, current)
	require.NotEmpty(t, retry)
	u, err := url.Parse(retry)
	require.NoError(t, err)
	require.False(t, u.Query().Has("f_WT"))
	wanted, err := url.Parse(req.ExpectedURL)
	require.NoError(t, err)
	q := wanted.Query()
	q.Del("f_WT")
	require.Equal(t, q, u.Query(), "only the legacy workplace navigation parameter changes; the original request remains authoritative")
	for _, bad := range []string{
		strings.Replace(current, "www.linkedin.com", "outside.example", 1),
		strings.Replace(current, "keywords=Engineer", "keywords=Another", 1),
		strings.Replace(current, "r604800", "r86400", 1),
		strings.Replace(current, "search-results/", "view/123/", 1),
		current + "&unexpected=1",
		current + "&f_WT=1",
		current + "&f_SAL=f_SA_id_224001:1",
		current + "$f_SA_id_224001:1",
		strings.Replace(current, "f_SA_id_225001:272001", "unsupported-facet", 1),
	} {
		require.Empty(t, linkedInNativeWorkplaceNavigationURL(req, bad), bad)
	}
}

func TestLinkedInWorkplaceNavigationRetriesOnceThenVerifiesFullDeclaredSelections(t *testing.T) {
	for _, mode := range []string{"repaired", "facet persists", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			b, target := linkedInReceiptBot()
			target.Location = "Melbourne, Victoria, Australia"
			target.Onsite = false
			b.cfg.Settings.HumanBehavior.InteractionPauseMin = 0.001
			b.cfg.Settings.HumanBehavior.InteractionPauseMax = 0.003
			var navigations atomic.Int32
			br := workerFixtureBrowser(t, func(raw string) string {
				u, err := url.Parse(raw)
				require.NoError(t, err)
				if !strings.HasPrefix(u.Path, "/jobs/search") {
					return ""
				}
				navigations.Add(1)
				html := linkedInNativeCriteriaFixture("success")
				if mode == "legacy" {
					return html
				}
				q := url.Values{"keywords": {"Engineer"}, "f_TPR": {"r604800"}}
				if u.Query().Has("f_WT") || mode == "facet persists" {
					q.Set("f_SAL", "f_SA_id_225001:272001")
				}
				redirect := "https://www.linkedin.com/jobs/search-results/?" + q.Encode()
				return strings.Replace(html, "</body>", `<script>history.replaceState({},'',`+strconv.Quote(redirect)+`)</script></body>`, 1)
			})
			page := br.MustPage("")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			page = page.Context(ctx)
			require.NoError(t, b.navigateLinkedInSearch(page, "Engineer", target))
			req := b.linkedInSearchRequest(page, "Engineer", target)
			resolved, err := b.restoreLinkedInSearchCriteria(ctx, page, req)
			if mode == "facet persists" {
				require.Error(t, err)
				require.EqualValues(t, 2, navigations.Load(), "an unresolved facet cannot cause an unbounded navigation loop")
				return
			}
			require.NoError(t, err)
			require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
			if mode == "legacy" {
				require.EqualValues(t, 1, navigations.Load())
			} else {
				require.EqualValues(t, 2, navigations.Load())
				u, err := url.Parse(resolved.ExpectedURL)
				require.NoError(t, err)
				require.Equal(t, "2,3", u.Query().Get("f_WT"))
				require.Equal(t, "4", u.Query().Get("f_E"))
				require.Equal(t, "F,C", u.Query().Get("f_JT"))
			}
		})
	}
}

func TestRunRecoveryActionAllowanceIsFixedFromBoundedDeclaredSearchPlan(t *testing.T) {
	b, _ := linkedInReceiptBot()
	b.cfg.Platform = domain.PlatformLinkedIn
	b.cfg.Preferences.Positions = make([]string, 7)
	b.cfg.Preferences.SearchTargets = make([]domain.SearchTarget, 4)
	for i := range b.cfg.Preferences.SearchTargets {
		b.cfg.Preferences.SearchTargets[i].Location = "Target"
	}
	require.Equal(t, 752, b.runRecoveryActionAllowance())
	b.cfg.Platform = domain.PlatformSeek
	require.Equal(t, 80, b.runRecoveryActionAllowance())
	b.cfg.Platform = domain.PlatformLinkedIn
	b.cfg.Preferences.Positions = make([]string, 100)
	require.Equal(t, 1616, b.runRecoveryActionAllowance(), "oversized plans cannot make the inherited allowance unbounded")
	ctx := recovery.WithBudget(t.Context(), 0, 0)
	ctx = recovery.WithBudget(ctx, 60, b.runRecoveryActionAllowance())
	require.Equal(t, recovery.BudgetExceeded, recovery.ErrorCode(recovery.ReserveActions(ctx, 1)), "an existing stricter caller allowance is never replenished")
}
