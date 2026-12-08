package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func legacySubmitFrameHTML(which string) string {
	return fmt.Sprintf(`<!doctype html><html><body><div class="jobs-easy-apply-modal" role="dialog" aria-label="Easy Apply"><h2>Apply to Acme Works</h2><button id="frame-submit" type="button">Submit application</button></div><script>document.getElementById('frame-submit').onclick=event=>{if(!event.isTrusted)return;parent.postMessage({fixture:'legacy-native-iframe',which:%q,trusted:event.isTrusted},'*');};</script></body></html>`, which)
}

func TestAdaptiveNativeSubmit_UnrelatedFrameCannotBorrowParentIdentity(t *testing.T) {
	const id = "82346712"
	job := linkedInJob{ID: id, URL: "https://www.linkedin.com/jobs/view/" + id, Title: "Coordinator", Company: "Acme Works"}
	database := openMappingDB(t)
	ac := newAttemptContext("frame-ownership-fixture", "linkedin", id, job.URL, job.Title, job.Company, "fixture", "frame-ownership-run")
	beginAttempt(database, ac)
	br := workerFixtureBrowser(t, func(raw string) string {
		parsed, _ := url.Parse(raw)
		if strings.HasPrefix(parsed.Path, "/fixture-review/") {
			return legacySubmitFrameHTML(strings.TrimPrefix(parsed.Path, "/fixture-review/"))
		}
		return legacySubmitFrameParentHTML(id, true)
	})
	parent := navigateAndWait(t, br, job.URL)
	_, err := parent.Eval(`()=>{const frame=document.getElementById('unrelated-apply-frame');frame.style.position='fixed';frame.style.left='20px';frame.style.top='350px';}`)
	require.NoError(t, err)
	result, err := resolveLinkedInJob(parent, id, true, job)
	require.NoError(t, err)
	require.Equal(t, "clicked", result.Action)
	owned, err := parent.Element("#owned-apply-frame")
	require.NoError(t, err)
	active, err := owned.Frame()
	require.NoError(t, err)
	require.NoError(t, active.Timeout(5*time.Second).WaitLoad())
	unrelated, err := parent.Element("#unrelated-apply-frame")
	require.NoError(t, err)
	foreign, err := unrelated.Frame()
	require.NoError(t, err)
	ready, err := foreign.Eval(jsLinkedInAdaptiveSubmit, false)
	require.NoError(t, err)
	require.True(t, ready.Value.Bool(), "unrelated frame intentionally mimics native review controls")
	b := New(Config{DB: database, UserID: ac.UserID, Platform: domain.PlatformLinkedIn, Profile: basicProfile()})
	lazy := &lazyDocGen{b: b, job: job, attemptID: ac.AttemptID, ctx: t.Context()}
	filler := linkedInRodFiller{page: foreign, identityPage: parent, bot: b, lazy: lazy, beforeClick: b.formRecoveryGuard(parent, lazy, nil)}
	calls := 0
	err = filler.ClickSubmitWithIntent(t.Context(), func() error {
		calls++
		return (&SubmitGuard{DB: database, AttemptID: ac.AttemptID, UserID: ac.UserID}).PersistIntent()
	})
	require.Error(t, err)
	require.Equal(t, recovery.InvalidScope, recovery.ErrorCode(err))
	require.Zero(t, calls, "unrelated frame is rejected before persisting intent")
	var stage string
	require.NoError(t, database.QueryRow("SELECT stage FROM apply_attempts WHERE id=?", ac.AttemptID).Scan(&stage))
	require.NotEqual(t, "submit_dispatch", stage)
	submitted, err := parent.Eval(`()=>window.ownedSubmits+window.unrelatedSubmits`)
	require.NoError(t, err)
	require.Zero(t, submitted.Value.Int())
}

func legacySubmitFrameParentHTML(id string, unrelated bool) string {
	outside := ""
	if unrelated {
		outside = `<aside><iframe id="unrelated-apply-frame" sandbox="allow-scripts" src="https://www.linkedin.com/fixture-review/unrelated" style="width:640px;height:160px"></iframe></aside>`
	}
	return fmt.Sprintf(`<!doctype html><html><body><header id="global-nav">Signed in</header><main data-job-id="%s"><h1>Coordinator</h1><div class="job-details-jobs-unified-top-card__company-name"><a href="https://www.linkedin.com/company/acme-works">Acme Works</a></div><button id="cta">Easy Apply</button></main>%s<script>
 window.ownedSubmits=0;window.unrelatedSubmits=0;window.ownedOpaque=false;window.trustedSubmit=false;
 document.getElementById('cta').onclick=()=>{
  if(document.getElementById('owned-dialog'))return;
  const modal=document.createElement('div');modal.id='owned-dialog';modal.className='jobs-easy-apply-modal';modal.setAttribute('role','dialog');modal.setAttribute('aria-label','Easy Apply');modal.style.cssText='position:fixed;left:20px;top:30px;width:680px;height:260px;background:white;z-index:5;border:1px solid';
  modal.innerHTML='<h2>Apply to Acme Works</h2><iframe id="owned-apply-frame" sandbox="allow-scripts" src="https://www.linkedin.com/fixture-review/owned" style="width:640px;height:160px"></iframe>';
  modal.querySelector('iframe').onload=()=>{window.ownedOpaque=modal.querySelector('iframe').contentDocument===null;};document.body.appendChild(modal);
 };
 window.addEventListener('message',event=>{
  if(event.data?.fixture!=='legacy-native-iframe')return;
  if(event.source===document.getElementById('unrelated-apply-frame')?.contentWindow){window.unrelatedSubmits++;return;}
  if(event.source!==document.getElementById('owned-apply-frame')?.contentWindow)return;
  window.ownedSubmits++;window.trustedSubmit=event.data.trusted===true;
  setTimeout(()=>{const modal=document.getElementById('owned-dialog');if(modal)modal.innerHTML='<p>Your application was sent to Acme Works</p>';},100);
 });
 </script></body></html>`, id, outside)
}

// The normal native submit guard calls Err again after intent persistence.
// Mutate the actual frame/control at that boundary without granting a second
// dispatch or replacing the parent listing's independent identity evidence.
type legacyFrameMutationMeter struct {
	*mockExhaustedMeter
	db           *sql.DB
	attemptID    string
	page         *rod.Page
	replaceFrame bool
	changed      atomic.Bool
}

func (m *legacyFrameMutationMeter) Err() error {
	var stage string
	if err := m.db.QueryRow("SELECT stage FROM apply_attempts WHERE id=?", m.attemptID).Scan(&stage); err != nil {
		return err
	}
	if stage != "submit_dispatch" || !m.changed.CompareAndSwap(false, true) {
		return nil
	}
	if m.replaceFrame {
		_, err := m.page.Eval(`()=>{const old=document.getElementById('owned-apply-frame'),next=old.cloneNode(true);old.replaceWith(next);}`)
		return err
	}
	frame, err := m.page.Element("#owned-apply-frame")
	if err != nil {
		return err
	}
	active, err := frame.Frame()
	if err != nil {
		return err
	}
	_, err = active.Eval(`()=>document.getElementById('frame-submit').textContent='Continue'`)
	return err
}

func TestLegacySubmitFrame_ActualDefaultLegacyUsesOwnedTrustedFrame(t *testing.T) {
	for _, mode := range []string{"owned frame", "unrelated preexisting frame", "post-intent control drift", "post-intent frame drift"} {
		t.Run(mode, func(t *testing.T) {
			const id = "82346711"
			database := openMappingDB(t)
			settings := config.NewStore(database)
			require.Equal(t, domain.ApplyEngineLegacy, loadEngineConfig(settings).Mode, "fixture exercises the unconfigured production default")
			job := linkedInJob{ID: id, URL: "https://www.linkedin.com/jobs/view/" + id, Title: "Coordinator", Company: "Acme Works"}
			ac := newAttemptContext("legacy-frame-fixture", "linkedin", id, job.URL, job.Title, job.Company, "fixture", "legacy-frame-run")
			ac.Engine = pinnedEngine(settings, ac.UserID, domain.PlatformLinkedIn)
			require.Equal(t, domain.ApplyEngineLegacy, ac.Engine)
			beginAttempt(database, ac)
			parentHTML := legacySubmitFrameParentHTML(id, mode == "unrelated preexisting frame")
			br := workerFixtureBrowser(t, func(raw string) string {
				parsed, _ := url.Parse(raw)
				if strings.HasPrefix(parsed.Path, "/fixture-review/") {
					return legacySubmitFrameHTML(strings.TrimPrefix(parsed.Path, "/fixture-review/"))
				}
				return parentHTML
			})
			page := navigateAndWait(t, br, job.URL)
			if mode == "unrelated preexisting frame" {
				opaque, err := page.Eval(`()=>document.getElementById('unrelated-apply-frame').contentDocument===null`)
				require.NoError(t, err)
				require.True(t, opaque.Value.Bool(), "iframe must be opaque to parent-page DOM lookup")
			}
			b := New(Config{DB: database, UserID: ac.UserID, Platform: domain.PlatformLinkedIn, EngineStore: settings, Profile: basicProfile()})
			b.cfg.Settings.HumanBehavior = domain.HumanBehaviorConfig{PauseBetweenJobsMin: 1, PauseBetweenJobsMax: 2, InteractionPauseMin: 0.01, InteractionPauseMax: 0.02}
			lazy := &lazyDocGen{b: b, ctx: t.Context(), job: job, attemptID: ac.AttemptID}
			var mutation *legacyFrameMutationMeter
			if strings.HasPrefix(mode, "post-intent") {
				mutation = &legacyFrameMutationMeter{mockExhaustedMeter: &mockExhaustedMeter{}, db: database, attemptID: ac.AttemptID, page: page, replaceFrame: mode == "post-intent frame drift"}
				b.cfg.BrowserMeter = mutation
			}
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			err := b.applyAttempt(ctx, page, lazy, ac)
			if mutation != nil {
				require.ErrorIs(t, err, errLinkedInSubmissionUnknown)
				require.True(t, mutation.changed.Load(), "the failure must occur after intent persistence")
			} else {
				require.NoError(t, err)
			}
			counts, readErr := page.Eval(`()=>JSON.stringify({owned:window.ownedSubmits,unrelated:window.unrelatedSubmits,trusted:window.trustedSubmit,opaque:window.ownedOpaque})`)
			require.NoError(t, readErr)
			// Eval returns a serialized object; decode through the normal remote value.
			var observed struct {
				Owned, Unrelated int
				Trusted, Opaque  bool
			}
			require.NoError(t, json.Unmarshal([]byte(counts.Value.String()), &observed))
			require.Zero(t, observed.Unrelated)
			if mutation != nil {
				require.Zero(t, observed.Owned, "post-intent frame/control drift dispatches no Submit")
			} else {
				require.Equal(t, 1, observed.Owned)
				require.True(t, observed.Trusted)
				require.True(t, observed.Opaque)
			}
			var stage string
			require.NoError(t, database.QueryRow("SELECT stage FROM apply_attempts WHERE id=?", ac.AttemptID).Scan(&stage))
			require.Equal(t, "submit_dispatch", stage)
			require.ErrorIs(t, (&SubmitGuard{DB: database, AttemptID: ac.AttemptID, UserID: ac.UserID}).PersistIntent(), ErrNoActiveAttempt, "intent survives confirmation or uncertainty and blocks duplicate dispatch")
		})
	}
}
