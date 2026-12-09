package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func linkedInScopeFixture(t *testing.T, before, after string) (*rod.Page, linkedInJob) {
	t.Helper()
	job := linkedInJob{ID: "12345678", URL: "https://www.linkedin.com/jobs/view/12345678/", Title: "Engineer", Company: "Acme"}
	markup := `<html><body><main data-job-id="12345678"><h1>Engineer</h1><a aria-label="Company, Acme.">Acme</a><button id="native-cta" type="button">Easy Apply</button></main>` + before + `<script>window.launches=0;document.getElementById('native-cta').onclick=()=>{window.launches++;` + after + `};</script></body></html>`
	browser := workerFixtureBrowser(t, func(string) string { return markup })
	return navigateAndWait(t, browser, job.URL), job
}
func linkedInScopeDialog(id, subject, extra string) string {
	native := ""
	if subject != "" {
		native = ` data-job-id="` + subject + `"`
	}
	return `<section role="dialog" id="` + id + `"` + native + ` style="padding:20px;border:1px solid black"><h2>Apply to Acme</h2><label for="first">First name</label><input id="first" required>` + extra + `<button type="button">Continue</button></section>`
}
func linkedInScopeAppend(markup string) string {
	raw, _ := json.Marshal(markup)
	return `document.body.insertAdjacentHTML('beforeend',` + string(raw) + `);`
}
func linkedInScopePrepare(t *testing.T, page *rod.Page, job linkedInJob) (*linkedInApplyLaunchWitness, *rod.Element) {
	t.Helper()
	button, err := page.ElementByJS(rod.Eval(jsLinkedInResolve, linkedInExpectedID(job.URL), false, false, job.Title, job.Company, true))
	require.NoError(t, err)
	witness, err := beginLinkedInApplyLaunch(t.Context(), page, button, job)
	require.NoError(t, err)
	require.NotNil(t, witness)
	return witness, button
}
func linkedInScopePress(t *testing.T, page *rod.Page, button *rod.Element) {
	t.Helper()
	point, err := linkedInNativeClickPoint(t.Context(), button)
	require.NoError(t, err)
	require.NotNil(t, point)
	require.NoError(t, clickBoundedMouse(t.Context(), page, *point))
}
func linkedInScopeCurrentID(t *testing.T, page *rod.Page) string {
	t.Helper()
	raw, err := page.Eval(`()=>{` + jsLinkedInApplyScopeGetter + `const root=registeredLinkedInApplyScope();return root?root.id:'';}`)
	require.NoError(t, err)
	return raw.Value.String()
}

func linkedInReminderFixture() string {
	return `<dialog open id="reminder"><h2>Job search safety reminder</h2><p>Research the company</p><p>Before you apply, review the employer’s official website and social media accounts to make sure you feel confident about them.</p><p>Report suspicious jobs</p><p>If a job requests sensitive information like credit card numbers, bank details, or asks you to make a purchase during the application process, <a href="/help">report it</a>.</p><button type="button" aria-label="Dismiss"></button><button type="button">Review job post</button><button id="continuation" type="button">Continue applying</button><section><h2 data-testid="toasts-title">0 notifications</h2></section></dialog>`
}

func TestLinkedInReminderContinuesOnlyFreshNativeLaunch(t *testing.T) {
	for _, variant := range []string{"button", "native link", "preexisting", "programmatic launch", "wrong link job", "extra link parameter", "changed warning", "changed after hover", "authentication lost", "stopped", "exhausted actions"} {
		t.Run(variant, func(t *testing.T) {
			markup := linkedInReminderFixture()
			if variant == "native link" || variant == "wrong link job" || variant == "extra link parameter" {
				href := "https://www.linkedin.com/jobs/view/12345678/?companyName=Acme&applicantTrackingSystemName=LinkedIn"
				if variant == "wrong link job" {
					href = strings.Replace(href, "12345678", "12345679", 1)
				}
				if variant == "extra link parameter" {
					href += "&redirect=elsewhere"
				}
				markup = strings.Replace(markup, `<button id="continuation" type="button">Continue applying</button>`, `<a id="continuation" href="`+href+`">Continue applying</a>`, 1)
			}
			if variant == "changed warning" {
				markup = strings.Replace(markup, "Research the company", "This employer has been reported as fraudulent", 1)
			}
			before, after := `<header id="global-nav">Signed in</header>`, linkedInScopeAppend(markup)
			if variant == "preexisting" {
				before += markup
				after = ""
			}
			page, job := linkedInScopeFixture(t, before, after)
			_, button := linkedInScopePrepare(t, page, job)
			if variant == "programmatic launch" {
				_, err := button.Eval(`()=>this.click()`)
				require.NoError(t, err)
			} else {
				linkedInScopePress(t, page, button)
			}
			_, err := page.Eval(`()=>{const button=document.getElementById('continuation');window.continues=0;button.onclick=e=>{e.preventDefault();window.continues++;};}`)
			require.NoError(t, err)
			if variant == "changed after hover" {
				_, err = page.Eval(`()=>document.getElementById('continuation').onmouseenter=()=>document.querySelector('#reminder p').textContent='Different warning'`)
				require.NoError(t, err)
			}
			if variant == "authentication lost" {
				_, err = page.Eval(`()=>{document.getElementById('global-nav').remove();document.body.insertAdjacentHTML('beforeend','<input type="password">');}`)
				require.NoError(t, err)
			}
			b := New(Config{})
			if variant == "stopped" {
				b.Stop()
			}
			ctx := t.Context()
			if variant == "exhausted actions" {
				ctx = recovery.WithBudget(ctx, 10, 0)
			}
			continued, err := b.continueLinkedInReminder(ctx, page, job)
			if variant == "button" || variant == "native link" {
				require.NoError(t, err)
				require.True(t, continued)
			} else {
				require.False(t, continued)
			}
			counts, err := page.Eval(`()=>window.continues`)
			require.NoError(t, err)
			if variant == "button" || variant == "native link" {
				require.Equal(t, 1, counts.Value.Int())
			} else {
				require.Zero(t, counts.Value.Int())
			}
		})
	}
}
func TestLinkedInApplyScope_UnfamiliarOuterDialogRequiresNativePress(t *testing.T) {
	page, job := linkedInScopeFixture(t, "", linkedInScopeAppend(linkedInScopeDialog("application-shell", "", "")))
	witness, button := linkedInScopePrepare(t, page, job)
	ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
	require.NoError(t, err)
	assert.False(t, ready)
	assert.Empty(t, linkedInScopeCurrentID(t, page))
	linkedInScopePress(t, page, button)
	ready, err = finishLinkedInApplyLaunch(t.Context(), page, witness)
	require.NoError(t, err)
	require.True(t, ready)
	assert.Equal(t, "application-shell", linkedInScopeCurrentID(t, page))
	launches, err := page.Eval(`()=>window.launches`)
	require.NoError(t, err)
	assert.Equal(t, 1, launches.Value.Int())
}
func TestLinkedInApplyScope_ProgrammaticClickCannotGrantOwnership(t *testing.T) {
	page, job := linkedInScopeFixture(t, "", linkedInScopeAppend(linkedInScopeDialog("not-owned", "", "")))
	witness, button := linkedInScopePrepare(t, page, job)
	_, err := button.Eval(`()=>this.click()`)
	require.NoError(t, err)
	ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
	require.NoError(t, err)
	assert.False(t, ready)
	assert.Empty(t, linkedInScopeCurrentID(t, page))
}
func TestLinkedInApplyScope_PreExistingDialogIsNeverBorrowed(t *testing.T) {
	old := linkedInScopeDialog("old-unrelated", "", `<input id="outside-file" type="file" accept=".pdf">`)
	page, job := linkedInScopeFixture(t, old, "")
	witness, button := linkedInScopePrepare(t, page, job)
	linkedInScopePress(t, page, button)
	ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
	require.NoError(t, err)
	assert.False(t, ready)
	assert.Empty(t, linkedInScopeCurrentID(t, page))
}
func TestLinkedInApplyScope_NewOwnedDialogExcludesExistingUnrelatedDialog(t *testing.T) {
	old := `<section role="dialog" id="old-chat" style="padding:5px"><h2>Messages</h2><label>Private message<input id="foreign-message" value="PRIVATE MESSAGE"></label><input id="foreign-file" type="file" accept=".pdf"></section>`
	page, job := linkedInScopeFixture(t, old, linkedInScopeAppend(linkedInScopeDialog("owned-new", "", `<label>Resume<input id="owned-file" type="file" accept=".pdf"></label>`)))
	witness, button := linkedInScopePrepare(t, page, job)
	linkedInScopePress(t, page, button)
	ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
	require.NoError(t, err)
	require.True(t, ready)
	assert.Equal(t, "owned-new", linkedInScopeCurrentID(t, page))
	// Exercise the exact insertion seam before root changes its caller constant.
	script := strings.Replace(jsScanFields, "function resolveApplyContainer() {", "function resolveApplyContainer() { const testOwnedScope=registeredLinkedInApplyScope();if(testOwnedScope)return testOwnedScope;", 1)
	if !strings.Contains(script, "function registeredLinkedInApplyScope") {
		script = strings.Replace(script, "() => {", "() => {"+jsLinkedInApplyScopeGetter, 1)
	}
	raw, err := page.Eval(script, map[string]any{"includeAnsweredFields": true})
	require.NoError(t, err)
	var fields []formField
	require.NoError(t, json.Unmarshal([]byte(raw.Value.String()), &fields))
	fileIDs := []string{}
	for _, field := range fields {
		if field.Type == "file" {
			fileIDs = append(fileIDs, field.ID)
		}
		assert.NotEqual(t, "foreign-message", field.ID)
	}
	assert.Equal(t, []string{"owned-file"}, fileIDs)
}
func TestLinkedInApplyScope_RejectsConflictingAmbiguousAuthAndUnrelatedRoots(t *testing.T) {
	cases := []struct {
		name, markup string
		code         recovery.Code
	}{
		{"foreign job", linkedInScopeDialog("foreign", "99945678", ""), recovery.IdentityConflict},
		{"ambiguous dialogs", linkedInScopeDialog("one", "", "") + linkedInScopeDialog("two", "", ""), recovery.InvalidScope},
		{"password", linkedInScopeDialog("auth", "", `<input type="password" value="NEVER READ">`), recovery.AuthRequired},
		{"OTP", linkedInScopeDialog("otp", "", `<input autocomplete="one-time-code" value="NEVER READ">`), recovery.AuthRequired},
		{"CAPTCHA", linkedInScopeDialog("captcha", "", `<div id="recaptcha-widget"></div>`), recovery.AuthRequired},
		{"unrelated header search", linkedInScopeDialog("foreign-ui", "", `<header><input aria-label="Global search" type="search"></header>`), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, job := linkedInScopeFixture(t, "", linkedInScopeAppend(tc.markup))
			witness, button := linkedInScopePrepare(t, page, job)
			linkedInScopePress(t, page, button)
			ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
			assert.False(t, ready)
			if tc.code != "" {
				require.Error(t, err)
				assert.Equal(t, tc.code, recovery.ErrorCode(err))
			} else {
				require.NoError(t, err)
			}
			assert.Empty(t, linkedInScopeCurrentID(t, page))
		})
	}
}
func TestLinkedInApplyScope_RejectsJobDriftAndStaleScope(t *testing.T) {
	for _, change := range []string{`history.pushState({},'', '/jobs/view/99945678/');`, `document.querySelector('main').setAttribute('data-job-id','99945678');`, `document.getElementById('owned').remove();`} {
		t.Run(fmt.Sprintf("change %d", len(change)), func(t *testing.T) {
			page, job := linkedInScopeFixture(t, "", linkedInScopeAppend(linkedInScopeDialog("owned", "", "")))
			witness, button := linkedInScopePrepare(t, page, job)
			linkedInScopePress(t, page, button)
			ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
			require.NoError(t, err)
			require.True(t, ready)
			_, err = page.Eval(`()=>{` + change + `}`)
			require.NoError(t, err)
			assert.Empty(t, linkedInScopeCurrentID(t, page))
		})
	}
}
func TestLinkedInApplyScope_InnerReplacementKeepsOwnedRootAndOuterReplacementNeedsNativeProof(t *testing.T) {
	for _, subject := range []string{"", "12345678"} {
		t.Run("replacement subject "+subject, func(t *testing.T) {
			page, job := linkedInScopeFixture(t, "", linkedInScopeAppend(linkedInScopeDialog("owned", "", "")))
			witness, button := linkedInScopePrepare(t, page, job)
			linkedInScopePress(t, page, button)
			ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
			require.NoError(t, err)
			require.True(t, ready)
			_, err = page.Eval(`()=>{const old=document.getElementById('first');const fresh=document.createElement('input');fresh.id='first';old.replaceWith(fresh);}`)
			require.NoError(t, err)
			assert.Equal(t, "owned", linkedInScopeCurrentID(t, page))
			replacement := linkedInScopeDialog("replacement", subject, "")
			raw, _ := json.Marshal(replacement)
			_, err = page.Eval(`()=>document.getElementById('owned').outerHTML=` + string(raw))
			require.NoError(t, err)
			if subject == "" {
				assert.Empty(t, linkedInScopeCurrentID(t, page))
			} else {
				assert.Equal(t, "replacement", linkedInScopeCurrentID(t, page))
			}
		})
	}
}
func TestLinkedInApplyScope_InsufficientOptionalMetadataKeepsKnownOwnershipIndependent(t *testing.T) {
	page, job := linkedInScopeFixture(t, "", linkedInScopeAppend(linkedInScopeDialog("owned", "", "")))
	button, err := page.ElementByJS(rod.Eval(jsLinkedInResolve, linkedInExpectedID(job.URL), false, false, "", "", true))
	require.NoError(t, err)
	job.Title, job.Company = "", ""
	witness, err := beginLinkedInApplyLaunch(context.Background(), page, button, job)
	require.NoError(t, err)
	assert.Nil(t, witness)
}

func TestLinkedInApplyScope_FreshWrapperCannotBorrowRecordedDialog(t *testing.T) {
	old := `<section role="dialog" id="old-dialog"><h2>Preferences</h2><label>Preferred name<input value="PRIVATE OLD VALUE"></label><button type="button">Next</button></section>`
	after := linkedInScopeAppend(`<section role="dialog" id="new-wrapper" style="padding:20px"><h2>Apply for Engineer</h2></section>`) + `document.getElementById('new-wrapper').append(document.getElementById('old-dialog'));`
	page, job := linkedInScopeFixture(t, old, after)
	witness, button := linkedInScopePrepare(t, page, job)
	linkedInScopePress(t, page, button)
	ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
	assert.False(t, ready)
	require.Error(t, err)
	assert.Empty(t, linkedInScopeCurrentID(t, page))
}
func TestLinkedInApplyScope_CurrentRootCannotAdoptRecordedDialog(t *testing.T) {
	old := `<section role="dialog" id="old-dialog"><h2>Preferences</h2><input value="PRIVATE OLD VALUE"></section>`
	page, job := linkedInScopeFixture(t, old, linkedInScopeAppend(linkedInScopeDialog("owned", "", "")))
	witness, button := linkedInScopePrepare(t, page, job)
	linkedInScopePress(t, page, button)
	ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
	require.NoError(t, err)
	require.True(t, ready)
	_, err = page.Eval(`()=>document.getElementById('owned').append(document.getElementById('old-dialog'))`)
	require.NoError(t, err)
	assert.Empty(t, linkedInScopeCurrentID(t, page))
}
func TestLinkedInApplyScope_PressWithoutMatchingReleaseCannotArmGetter(t *testing.T) {
	for _, wrongRelease := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrong release %t", wrongRelease), func(t *testing.T) {
			page, job := linkedInScopeFixture(t, "", "")
			witness, button := linkedInScopePrepare(t, page, job)
			point, err := linkedInNativeClickPoint(t.Context(), button)
			require.NoError(t, err)
			require.NoError(t, (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMousePressed, X: point.X, Y: point.Y, Button: proto.InputMouseButtonLeft, ClickCount: 1}).Call(page))
			if wrongRelease {
				require.NoError(t, (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: point.X + 200, Y: point.Y, Button: proto.InputMouseButtonLeft, ClickCount: 1}).Call(page))
			}
			_, err = page.Eval(`()=>{` + linkedInScopeAppend(linkedInScopeDialog("not-owned", "", "")) + `}`)
			require.NoError(t, err)
			ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
			assert.False(t, ready)
			if wrongRelease {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Empty(t, linkedInScopeCurrentID(t, page))
			launches, err := page.Eval(`()=>window.launches`)
			require.NoError(t, err)
			assert.Zero(t, launches.Value.Int())
		})
	}
}
func TestLinkedInApplyScope_ProgrammaticPressAndReleaseCannotArmGetter(t *testing.T) {
	page, job := linkedInScopeFixture(t, "", "")
	witness, button := linkedInScopePrepare(t, page, job)
	_, err := button.Eval(`()=>{this.dispatchEvent(new MouseEvent('mousedown',{bubbles:true,button:0,clientX:30,clientY:30}));this.dispatchEvent(new MouseEvent('mouseup',{bubbles:true,button:0,clientX:30,clientY:30}));}`)
	require.NoError(t, err)
	_, err = page.Eval(`()=>{` + linkedInScopeAppend(linkedInScopeDialog("not-owned", "", "")) + `}`)
	require.NoError(t, err)
	ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
	require.NoError(t, err)
	assert.False(t, ready)
	assert.Empty(t, linkedInScopeCurrentID(t, page))
}

func TestLinkedInApplyScope_OwnMarkerCannotOverrideChangedNativeSource(t *testing.T) {
	page, job := linkedInScopeFixture(t, "", linkedInScopeAppend(linkedInScopeDialog("owned", "12345678", "")))
	witness, button := linkedInScopePrepare(t, page, job)
	linkedInScopePress(t, page, button)
	ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
	require.NoError(t, err)
	require.True(t, ready)
	_, err = page.Eval(`()=>document.querySelector('main').setAttribute('data-job-id','99945678')`)
	require.NoError(t, err)
	assert.Empty(t, linkedInScopeCurrentID(t, page))
}

func TestLinkedInApplyScope_CompleteReleaseSurvivesNativeCTARemoval(t *testing.T) {
	page, job := linkedInScopeFixture(t, "", "")
	witness, button := linkedInScopePrepare(t, page, job)
	panel, _ := json.Marshal(linkedInScopeDialog("owned-after-press", "", ""))
	_, err := button.Eval(`()=>{this.addEventListener('mousedown',()=>{this.remove();document.body.insertAdjacentHTML('beforeend',` + string(panel) + `);},{once:true});}`)
	require.NoError(t, err)
	linkedInScopePress(t, page, button)
	ready, err := finishLinkedInApplyLaunch(t.Context(), page, witness)
	require.NoError(t, err)
	require.True(t, ready)
	assert.Equal(t, "owned-after-press", linkedInScopeCurrentID(t, page))
	launches, err := page.Eval(`()=>window.launches`)
	require.NoError(t, err)
	assert.Zero(t, launches.Value.Int(), "the complete trusted press/release witnesses the launch when SPA removal prevents click delivery")
}
