package bot

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestSeekResumeUpload_ActivationDetectsLimitWithoutDelivery(t *testing.T) {
	page := rodTestPage(t, `<html><body><main data-testid="quick-apply-form"><div data-testid="resumeFileInput"><button id="upload">Upload</button><input id="resume" type="file" hidden></div><p data-testid="10-resume-limit-text" id="limit" hidden>Resumé limit reached</p><p id="saved">Existing résumé</p><input id="default" type="checkbox"><button>Continue</button></main><script>document.getElementById('upload').onclick=()=>document.getElementById('limit').hidden=false;</script></body></html>`)
	b := New(Config{Platform: domain.PlatformSeek})
	modern, err := b.seekActivateResumeUpload(page)
	require.True(t, modern)
	require.ErrorIs(t, err, errAdaptiveDocumentReview)
	state, err := page.Eval(`()=>[document.getElementById('resume').files.length,!!document.getElementById('saved'),document.getElementById('default').checked]`)
	require.NoError(t, err)
	require.Zero(t, state.Value.Get("0").Int())
	require.True(t, state.Value.Get("1").Bool())
	require.False(t, state.Value.Get("2").Bool())
}

func TestSeekResumeUpload_ChooserCannotRedirectToCover(t *testing.T) {
	page := rodTestPage(t, `<html><body><main data-testid="quick-apply-form"><div data-testid="resumeFileInput"><button id="upload">Upload</button><input id="resume" type="file" hidden></div><div data-testid="coverLetterFileInput"><input id="cover" type="file" hidden></div><button>Continue</button></main><script>document.getElementById('upload').onclick=()=>document.getElementById('cover').click();</script></body></html>`)
	modern, err := New(Config{Platform: domain.PlatformSeek}).seekActivateResumeUpload(page)
	require.True(t, modern)
	require.ErrorIs(t, err, errAdaptiveDocumentReview)
	state, err := page.Eval(`()=>[document.getElementById('resume').files.length,document.getElementById('cover').files.length]`)
	require.NoError(t, err)
	require.Zero(t, state.Value.Get("0").Int())
	require.Zero(t, state.Value.Get("1").Int())
}

func TestSeekCoverUpload_ModernActionRequiredBeforeDelivery(t *testing.T) {
	page := rodTestPage(t, `<html><body><header><div data-testid=coverLetterFileInput><button id=decoy-upload>Upload</button><input id=decoy type=file hidden></div></header><main data-testid=quick-apply-form><h1>Choose documents</h1><div data-testid=resumeFileInput><button id=resume-upload>Upload</button><input id=resume type=file hidden></div><section><div data-testid=coverLetterFileInput><button id=cover-upload>Upload</button><input id=cover type=file hidden><span id=cover-name></span></div><label><input id=none type=radio name=coverLetter-method-current data-testid=coverLetter-method-none checked>Don't include a cover letter</label></section><button>Continue</button></main><script>window.coverActivations=0;window.otherActivations=0;document.getElementById('cover-upload').onclick=()=>{window.coverActivations++;document.getElementById('cover').click();};for(const id of ['decoy-upload','resume-upload'])document.getElementById(id).onclick=()=>window.otherActivations++;document.getElementById('cover').onchange=e=>{if(window.coverActivations!==1)return;document.getElementById('none').checked=false;document.getElementById('cover-name').textContent=e.target.files[0].name;};</script></body></html>`)
	coverPath := filepath.Join(t.TempDir(), "job-12345678-cover-letter.pdf")
	require.NoError(t, os.WriteFile(coverPath, []byte("%PDF-1.4 approved job-specific cover"), 0o600))
	require.NoError(t, New(Config{Platform: domain.PlatformSeek}).seekUploadCoverLetter(page, coverPath))
	state, err := page.Eval(`()=>({cover:document.getElementById('cover').files[0].name,accepted:document.getElementById('cover-name').textContent,excluded:document.getElementById('none').checked,activations:window.coverActivations,otherActivations:window.otherActivations,resumeFiles:document.getElementById('resume').files.length,decoyFiles:document.getElementById('decoy').files.length})`)
	require.NoError(t, err)
	require.Equal(t, filepath.Base(coverPath), state.Value.Get("cover").String())
	require.Equal(t, filepath.Base(coverPath), state.Value.Get("accepted").String())
	require.False(t, state.Value.Get("excluded").Bool())
	require.Equal(t, 1, state.Value.Get("activations").Int())
	require.Zero(t, state.Value.Get("otherActivations").Int())
	require.Zero(t, state.Value.Get("resumeFiles").Int())
	require.Zero(t, state.Value.Get("decoyFiles").Int())
}

func TestSeekCoverUpload_ChooserCannotRedirectToResume(t *testing.T) {
	page := rodTestPage(t, `<html><body><main data-testid=quick-apply-form><div data-testid=resumeFileInput><input id=resume type=file hidden></div><div data-testid=coverLetterFileInput><button id=upload>Upload</button><input id=cover type=file hidden></div><button>Continue</button></main><script>window.activations=0;document.getElementById('upload').onclick=()=>{window.activations++;document.getElementById('resume').click();};</script></body></html>`)
	coverPath := filepath.Join(t.TempDir(), "job-12345678-cover-letter.pdf")
	require.NoError(t, os.WriteFile(coverPath, []byte("%PDF-1.4 approved cover"), 0o600))
	err := New(Config{Platform: domain.PlatformSeek}).seekUploadCoverLetter(page, coverPath)
	require.ErrorIs(t, err, errAdaptiveDocumentReview)
	require.Contains(t, err.Error(), "chooser does not belong to the current cover_letter slot")
	state, err := page.Eval(`()=>[document.getElementById('cover').files.length,document.getElementById('resume').files.length,window.activations]`)
	require.NoError(t, err)
	require.Zero(t, state.Value.Get("0").Int())
	require.Zero(t, state.Value.Get("1").Int())
	require.Equal(t, 1, state.Value.Get("2").Int())
}
