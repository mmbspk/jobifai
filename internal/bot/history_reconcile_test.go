package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/go-rod/rod"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

const historyForm = `<html><body><dialog open><div data-sdui-screen="EasyApply"><fieldset>
<legend>Work experience</legend>
<label for="org">Employer</label><input id="org" value="Clinic">
<label for="role">Job title</label><input id="role" value="Nurse">
<label for="loc">Location</label><input required id="loc">
</fieldset></div></dialog></body></html>`

func TestHistoryReconciliationBrowser(t *testing.T) {
	t.Setenv("JOBIFAI_HISTORY_RECONCILIATION", "enabled")
	for _, platform := range domain.SupportedPlatforms {
		t.Run(string(platform), func(t *testing.T) {
			var page *rod.Page
			if platform == domain.PlatformSeek {
				br := workerFixtureBrowser(t, func(string) string {
					html := strings.Replace(historyForm, `<dialog open><div data-sdui-screen="EasyApply">`, `<main><h1>Employment</h1>`, 1)
					return strings.Replace(html, "</div></dialog>", `<button data-testid="continue-button">Continue</button></main>`, 1)
				})
				page = navigateAndWait(t, br, "https://au.seek.com/job/12345678/apply")
			} else {
				page = adaptiveControlTestPage(t, historyForm)
			}
			b := newTestBot(t)
			b.cfg.Platform = platform
			b.cfg.UserID = "owner"
			p := &domain.ResumeProfile{PersonalInformation: domain.PersonalInformation{City: "Residence"}, ExperienceDetails: []domain.ExperienceDetail{{Company: "Clinic", Position: "Manager", Location: "Perth"}, {Company: "Clinic", Position: "Nurse", Location: "Sydney"}}}
			b.cfg.Profile = p
			ctx := context.Background()
			scan := func() (SnapField, FieldResolution) {
				fields, _, err := b.scanAdaptiveStep(ctx, page)
				require.NoError(t, err)
				snap := captureStepSnapshot(fields, nil, string(platform), 0, "Work experience")
				for _, f := range snap.Fields {
					if f.ControlID != "loc" {
						continue
					}
					require.NotNil(t, f.BrowserField.history)
					model := &stubLLM{}
					result, err := (&StepInterpreter{LLM: model, KnowledgeUser: "owner"}).InterpretStep(ctx, snap, p)
					require.NoError(t, err)
					require.Zero(t, model.calls)
					var choice FieldResolution
					for _, resolution := range result.Fields {
						if resolution.Ref == f.Ref {
							choice = resolution
						} else {
							require.Equal(t, ActionSkip, resolution.Action)
						}
					}
					require.NotEmpty(t, choice.Ref)
					return f, choice
				}
				t.Fatal("location was not scanned")
				return SnapField{}, FieldResolution{}
			}
			f, r := scan()
			require.Equal(t, "Sydney", r.Value)
			require.Equal(t, ActionFill, r.Action)
			page.MustEval(`() => {
				const group=document.getElementById('loc').closest('fieldset');
				const copy=group.cloneNode(true);
				copy.id='late-row';
				for(const node of copy.querySelectorAll('[id]'))node.id+='-copy';
				for(const label of copy.querySelectorAll('label'))label.htmlFor+='-copy';
				group.after(copy);
			}`)
			require.ErrorIs(t, fillAdaptiveControl(ctx, page, f, r.Value, p).Err, errAdaptiveQuestionReview)
			require.Empty(t, page.MustEval(`()=>document.getElementById('loc').value`).String())
			require.Empty(t, page.MustEval(`()=>document.getElementById('loc-copy').value`).String())
			page.MustEval(`()=>document.getElementById('late-row').remove()`)
			foreign := StepInterpreter{KnowledgeUser: "other"}
			require.True(t, foreign.historyResolution(ctx, StepSnapshot{Platform: string(platform)}, f, p).Pending)
			rejected := f
			rejected.ValidationErr = "Employer rejected this value"
			owner := StepInterpreter{KnowledgeUser: "owner"}
			require.True(t, owner.historyResolution(ctx, StepSnapshot{Platform: string(platform)}, rejected, p).Pending)
			t.Setenv("JOBIFAI_HISTORY_RECONCILIATION", "off")
			require.Error(t, fillAdaptiveControl(ctx, page, f, r.Value, p).Err)
			t.Setenv("JOBIFAI_HISTORY_RECONCILIATION", "enabled")
			page.MustEval(`()=>document.getElementById('loc').value='User edit'`)
			require.Error(t, fillAdaptiveControl(ctx, page, f, r.Value, p).Err)
			require.Equal(t, "User edit", page.MustEval(`()=>document.getElementById('loc').value`).String())
			_, conflict := scan()
			require.True(t, conflict.Pending)
			page.MustEval(`()=>{document.getElementById('loc').value='';document.getElementById('role').value='Manager'}`)
			require.Error(t, fillAdaptiveControl(ctx, page, f, r.Value, p).Err)
			f, r = scan()
			require.Equal(t, "Perth", r.Value)
			result := fillAdaptiveControl(ctx, page, f, r.Value, p)
			require.NoError(t, result.Err)
			require.True(t, result.Filled)
			require.Equal(t, "Perth", page.MustEval(`()=>document.getElementById('loc').value`).String())
			// Recreate the interpreter and bot against the surviving form.
			b = newTestBot(t)
			b.cfg.Platform, b.cfg.UserID, b.cfg.Profile = platform, "owner", p
			_, accepted := scan()
			require.False(t, accepted.Pending)
			require.Equal(t, ActionSkip, accepted.Action)
			page.MustEval(`()=>document.getElementById('loc').setCustomValidity('Location not accepted')`)
			_, invalid := scan()
			require.True(t, invalid.Pending)
			require.Equal(t, ActionSkip, invalid.Action)
			page.MustEval(`()=>{document.getElementById('loc').value=''}`)
			require.ErrorIs(t, fillAdaptiveControl(ctx, page, f, r.Value, p).Err, errAdaptiveQuestionReview)
			require.Empty(t, page.MustEval(`()=>document.getElementById('loc').value`).String())
			page.MustEval(`()=>document.getElementById('loc').setCustomValidity('')`)
			_, retry := scan()
			require.Equal(t, ActionFill, retry.Action)
			require.Equal(t, "Perth", retry.Value)
			for _, attr := range []string{"aria-busy", "inert"} {
				page.MustEval(`(attr)=>document.getElementById('loc').closest('fieldset').setAttribute(attr,'true')`, attr)
				require.ErrorIs(t, fillAdaptiveControl(ctx, page, f, r.Value, p).Err, errAdaptiveQuestionReview)
				require.Empty(t, page.MustEval(`()=>document.getElementById('loc').value`).String())
				page.MustEval(`(attr)=>document.getElementById('loc').closest('fieldset').removeAttribute(attr)`, attr)
				_, ready := scan()
				require.Equal(t, ActionFill, ready.Action)
				require.Equal(t, "Perth", ready.Value)
			}
		})
	}
}

func TestHistoryLateChangeHolds(t *testing.T) {
	t.Setenv("JOBIFAI_HISTORY_RECONCILIATION", "enabled")
	page := adaptiveControlTestPage(t, historyForm)
	b := newTestBot(t)
	b.cfg.Platform = domain.PlatformLinkedIn
	b.cfg.Profile = &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{Company: "Clinic", Position: "Nurse", Location: "Sydney"}}}
	ctx := context.Background()
	fields, _, err := b.scanAdaptiveStep(ctx, page)
	require.NoError(t, err)
	snap := captureStepSnapshot(fields, nil, "linkedin", 0, "Work")
	page.MustEval(`()=>document.getElementById('loc').addEventListener('change',event=>setTimeout(()=>event.target.value='',60))`)
	for _, f := range snap.Fields {
		if f.ControlID != "loc" {
			continue
		}
		require.Error(t, fillAdaptiveControl(ctx, page, f, "Sydney", b.cfg.Profile).Err)
		return
	}
	t.Fatal("missing role location")
}

func TestHistoryDegreeDropdown(t *testing.T) {
	t.Setenv("JOBIFAI_HISTORY_RECONCILIATION", "enabled")
	page := adaptiveControlTestPage(t, `<html><body><dialog open><div data-sdui-screen="EasyApply"><fieldset>
<label for="school">Institution</label><input id="school" value="North">
<label for="degree">Degree</label><input id="degree" value="MSc">
<label for="loc">Institution location</label><select required id="loc"><option value="">Select</option><option value="1">Sydney</option><option value="2">Perth</option></select>
</fieldset></div></dialog></body></html>`)
	b := newTestBot(t)
	b.cfg.Platform = domain.PlatformLinkedIn
	b.cfg.UserID = "owner"
	b.cfg.Profile = &domain.ResumeProfile{EducationDetails: []domain.EducationDetail{{Institution: "North", EducationLevel: "BSc", Location: "Perth"}, {Institution: "North", EducationLevel: "MSc", Location: "Sydney"}}}
	fields, _, err := b.scanAdaptiveStep(context.Background(), page)
	require.NoError(t, err)
	snap := captureStepSnapshot(fields, nil, "linkedin", 0, "Education")
	for _, f := range snap.Fields {
		if f.ControlID != "loc" {
			continue
		}
		result := fillAdaptiveControl(context.Background(), page, f, "Sydney", b.cfg.Profile)
		require.NoError(t, result.Err)
		require.True(t, result.Filled)
		require.Equal(t, "1", page.MustEval(`()=>document.getElementById('loc').value`).String())
		return
	}
	t.Fatal("missing institution location")
}
