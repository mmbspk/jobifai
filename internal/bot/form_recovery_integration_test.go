package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func TestFormRecoveryIntegration_ConditionalReplacementContinuesSameStep(t *testing.T) {
	for _, tc := range []struct {
		name         string
		withDocument bool
		mutation     string
	}{
		{"non-document", false, ""},
		{"uploaded-document-is-not-replayed", true, ""},
		{"same-filename-file-substitution-is-held", true, `const input=document.getElementById('resume'),file=input.files[0],data=new DataTransfer();data.items.add(new File([new Uint8Array(file.size)],file.name,{type:file.type,lastModified:file.lastModified}));input.files=data.files;`},
		{"replaced-document-input-is-held", true, `const old=document.getElementById('resume'),next=old.cloneNode(true),data=new DataTransfer();data.items.add(old.files[0]);next.files=data.files;old.replaceWith(next);`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withDocument := tc.withDocument
			document := ""
			if withDocument {
				document = `<label>Resume<input id="resume" type="file" accept=".pdf"></label>`
			}
			markup := `<main data-job-id="12345678"><h1>Engineer</h1><a aria-label="Company, Acme.">Acme</a><button type="button">Easy Apply</button></main><section class="jobs-easy-apply-modal" role="dialog"><h2>Apply to Acme</h2>` + document + `<label id="first-caption">First name</label><div id="first-editor" role="textbox" contenteditable="true" aria-labelledby="first-caption" style="min-height:30px;border:1px solid black"></div><div id="second-slot"><label id="second-caption">Last name</label><div id="old-second" role="textbox" contenteditable="true" aria-labelledby="second-caption" style="min-height:30px;border:1px solid black"></div></div><button id="next" type="button">Continue</button></section><script>
    window.uploads=0;window.replacements=0;window.oldWrites=[];window.newWrites=[];window.navigationClicks=0;
    document.getElementById('resume')?.addEventListener('change',()=>window.uploads++);
    document.getElementById('next').onclick=()=>window.navigationClicks++;
    document.getElementById('old-second').addEventListener('input',e=>window.oldWrites.push(e.target.textContent));
    document.getElementById('first-editor').addEventListener('input',()=>{
     if(window.replacements)return;window.replacements++;
     document.getElementById('second-slot').innerHTML='<label id="second-caption">Email address</label><div id="fresh-second" role="textbox" contenteditable="true" aria-labelledby="second-caption" style="min-height:30px;border:1px solid black"></div>';
     document.getElementById('fresh-second').addEventListener('input',e=>window.newWrites.push(e.target.textContent));
    });
   </script>`
			if tc.mutation != "" {
				markup = strings.Replace(markup, "if(window.replacements)return;window.replacements++;", "if(window.replacements)return;window.replacements++;"+tc.mutation, 1)
			}
			browser := workerFixtureBrowser(t, func(string) string { return markup })
			job := linkedInJob{ID: "12345678", URL: "https://www.linkedin.com/jobs/view/12345678/", Title: "Engineer", Company: "Acme"}
			page := navigateAndWait(t, browser, job.URL)
			model := &formStructureFixtureModel{}
			profile := basicProfile()
			recorder := &answerRecorderStub{}
			b := New(Config{UserID: "conditional-fixture", AutomationRunID: "same-run", Platform: domain.PlatformLinkedIn, Profile: profile, ApplicationAnswers: recorder, RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
			lazy := &lazyDocGen{b: b, job: job, frozen: true, packRestored: true}
			if withDocument {
				lazy.resume = filepath.Join(t.TempDir(), "approved-resume.pdf")
				require.NoError(t, os.WriteFile(lazy.resume, []byte("%PDF-1.4 local fixture"), 0600))
			}
			ctx := withFormRecovery(context.Background(), job, b.formRecoveryGuard(page, lazy, nil))
			lazy.ctx = ctx
			ready, has, fillErr := b.fillFormStep(ctx, page, lazy)
			state, err := page.Eval(`()=>({first:document.getElementById('first-editor').textContent,email:document.getElementById('fresh-second')?.textContent,uploads:window.uploads,replacements:window.replacements,oldWrites:window.oldWrites,newWrites:window.newWrites,navigation:window.navigationClicks})`)
			require.NoError(t, err)
			var observed struct {
				First, Email                      string
				Uploads, Replacements, Navigation int
				OldWrites, NewWrites              []string
			}
			require.NoError(t, state.Value.Unmarshal(&observed))
			assert.Empty(t, observed.OldWrites, "a removed previous question must never receive its old answer")
			assert.Zero(t, observed.Navigation)
			assert.Equal(t, 1, observed.Replacements)
			if withDocument {
				assert.Equal(t, 1, observed.Uploads, "the scoped document upload must not replay")
			} else {
				assert.Zero(t, observed.Uploads)
			}
			if tc.mutation != "" {
				require.Error(t, fillErr, "changed document evidence cannot authorize continuation or another upload")
				require.Equal(t, recovery.Stale, recovery.ErrorCode(fillErr))
				require.Empty(t, observed.Email)
				return
			}
			require.NoError(t, fillErr, "conditional non-document repair should finish this same step")
			require.True(t, ready)
			require.True(t, has)
			assert.Equal(t, profile.PersonalInformation.Name, observed.First)
			assert.Equal(t, profile.PersonalInformation.Email, observed.Email)
			assert.Equal(t, 0, lazy.answerStepIndex)
			assert.GreaterOrEqual(t, model.calls.Load(), int32(2))
		})
	}
}
