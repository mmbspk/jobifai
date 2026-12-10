package bot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/resume"
)

type textCoverRenderer struct{}

func (textCoverRenderer) RenderResume(context.Context, *domain.ResumeProfile, string, string, *resume.RenderOptions) ([]byte, error) {
	return []byte("%PDF-1.4 fixture resume"), nil
}
func (textCoverRenderer) RenderCoverLetter(context.Context, string, string, string) ([]byte, error) {
	return []byte("%PDF-1.4 fixture cover"), nil
}

type textCoverTailor struct {
	quotaFailTailor
	calls int
	body  string
}

func (t *textCoverTailor) WriteCoverLetter(context.Context, *domain.ResumeProfile, string, string) (string, error) {
	t.calls++
	return t.body, nil
}

func TestOptionalRejectedTextDoesNotDeferButRequiredAndOperationalFailuresHold(t *testing.T) {
	for _, required := range []bool{false, true} {
		field := SnapField{Ref: "f0", Type: SnapTypeTextarea, Label: "Summary", Required: required}
		model := &stubLLM{proposals: []LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: "unsupported.summary"}}}
		interpretation, err := (&StepInterpreter{LLM: model}).InterpretStep(t.Context(), makeSnap(field), basicProfile())
		require.NoError(t, err)
		require.Equal(t, required, interpretation.Paused)
		require.Equal(t, required, interpretation.Fields[0].Pending)
		require.Equal(t, ActionSkip, interpretation.Fields[0].Action)
		require.Empty(t, interpretation.Fields[0].Value)
	}
	field := SnapField{Ref: "f0", Type: SnapTypeTextarea, Label: "Summary", ValidationErr: "An answer is needed"}
	model := &stubLLM{proposals: []LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: "unsupported.summary"}}}
	result, err := (&StepInterpreter{LLM: model}).InterpretStep(t.Context(), makeSnap(field), basicProfile())
	require.NoError(t, err)
	require.True(t, result.Paused, "observed validation cannot be omitted just because the required attribute is absent")
	field.ValidationErr = ""
	failure := errors.New("provider unavailable")
	_, err = (&StepInterpreter{LLM: &stubLLM{err: failure}}).InterpretStep(t.Context(), makeSnap(field), basicProfile())
	require.NoError(t, err, "an optional-only step makes no model request, so it cannot see a provider failure")
	required := SnapField{Ref: "f1", Type: SnapTypeText, Label: "Total years in role", Required: true}
	_, err = (&StepInterpreter{LLM: &stubLLM{err: failure}}).InterpretStep(t.Context(), makeSnap(field, required), basicProfile())
	require.ErrorIs(t, err, failure, "operational failures stay operational when optional fields share the request")
}

func textCoverFixture(t *testing.T, policy domain.CoverDocumentMode) (*Bot, *lazyDocGen, *textCoverTailor) {
	t.Helper()
	database := openMappingDB(t)
	blobs, err := documents.NewLocalBlobStore(t.TempDir())
	require.NoError(t, err)
	profile := basicProfile()
	tailor := &textCoverTailor{body: "Dear Acme, I build dependable software. Kind regards, Fatima."}
	svc := &documents.Service{Store: documents.NewStore(database), Blobs: blobs, Renderer: textCoverRenderer{}, MarketDir: filepath.Join("..", "..", "resume_markets"), StylesDir: filepath.Join("..", "..", documents.StylesDirRelative), LoadProfile: func(string) (*domain.ResumeProfile, error) { return profile, nil }}
	b := New(Config{DB: database, UserID: "__default__", Platform: domain.PlatformLinkedIn, Profile: profile, Tailor: tailor, Documents: svc, ApplicationAnswers: &answerRecorderStub{}, AdaptiveMapping: &DBMappingStore{DB: database, UserID: "__default__"}})
	b.cfg.Settings.DocumentPolicies = domain.DocumentPolicies{Version: 1, ResumeMode: domain.ResumeDocumentModeSiteHosted, CoverMode: policy}
	lazy := &lazyDocGen{b: b, ctx: t.Context(), job: linkedInJob{ID: "72345678", URL: "https://www.linkedin.com/jobs/view/72345678/", Title: "Coordinator", Company: "Acme"}, jobDesc: "Build dependable software", formCaps: documents.FormDocumentCapabilities{Detected: true, SiteResumePresent: true}}
	t.Cleanup(func() {
		if lazy.cover != "" {
			_ = os.Remove(lazy.cover)
			_ = os.Remove(filepath.Dir(lazy.cover))
		}
	})
	return b, lazy, tailor
}

func TestLinkedInTextCoverUsesPolicyDocumentAndNeverLearnsItsBody(t *testing.T) {
	for _, mode := range []domain.CoverDocumentMode{domain.CoverDocumentModeWhenAccepted, domain.CoverDocumentModeWhenRequired, domain.CoverDocumentModeSkipOptional} {
		t.Run(string(mode), func(t *testing.T) {
			b, lazy, tailor := textCoverFixture(t, mode)
			markup := "<main data-job-id=72345678><h1>Coordinator</h1><a aria-label='Company, Acme.'>Acme</a><button>Easy Apply</button></main><section class=jobs-easy-apply-modal><h2>Apply to Acme</h2><label for=name>First name</label><input id=name required><label for=summary>Summary</label><textarea id=summary></textarea><label for=cover>Cover letter</label><textarea id=cover></textarea><button>Continue</button></section>"
			br := workerFixtureBrowser(t, func(string) string { return markup })
			page := navigateAndWait(t, br, lazy.job.URL)
			b.cfg.AdaptiveLLM = &stubLLM{proposals: []LLMFieldProposal{{Ref: "f1", Action: "fill", IntentType: FieldIntentProfile, BindingKey: "unsupported.summary"}}}
			filled, has, err := b.fillFormStepOnce(t.Context(), page, lazy)
			require.NoError(t, err)
			require.True(t, filled)
			require.True(t, has)
			state, err := page.Eval("()=>({name:document.getElementById('name').value,summary:document.getElementById('summary').value,cover:document.getElementById('cover').value})")
			require.NoError(t, err)
			require.Equal(t, "Fatima", state.Value.Get("name").String())
			require.Empty(t, state.Value.Get("summary").String())
			if mode == domain.CoverDocumentModeWhenAccepted {
				require.Equal(t, tailor.body, state.Value.Get("cover").String())
				require.Equal(t, 1, tailor.calls)
				require.NotEmpty(t, lazy.coverVersionID)
				detail, err := b.cfg.Documents.GetVersion(t.Context(), b.cfg.UserID, lazy.coverVersionID)
				require.NoError(t, err)
				require.Contains(t, detail.ContentJSON, tailor.body)
			} else {
				require.Empty(t, state.Value.Get("cover").String())
				require.Zero(t, tailor.calls)
			}
			var count int
			require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM form_field_mappings WHERE user_id=? AND resolved_value=?", b.cfg.UserID, tailor.body).Scan(&count))
			require.Zero(t, count)
		})
	}
}

func TestDocumentTextVersionChangeCannotWriteAnotherVersion(t *testing.T) {
	b, lazy, _ := textCoverFixture(t, domain.CoverDocumentModeWhenAccepted)
	field := SnapField{Ref: "f0", Type: SnapTypeTextarea, Label: "Cover letter"}
	resolution, handled, err := b.applicationDocumentTextResolver(lazy)(t.Context(), field)
	require.NoError(t, err)
	require.True(t, handled)
	require.Equal(t, SourceDocument, resolution.Source)
	require.NoError(t, lazy.ctx.Err(), "the document operation must restore its enclosing application context")
	lazy.coverVersionID = "changed-version"
	result := b.fillApplicationDocumentText(t.Context(), nil, lazy, field, resolution)
	require.Error(t, result.Err)
	require.False(t, result.Filled)
}

func TestDocumentTextCannotReadAnotherAccountCover(t *testing.T) {
	b, lazy, _ := textCoverFixture(t, domain.CoverDocumentModeWhenAccepted)
	field := SnapField{Ref: "f0", Type: SnapTypeTextarea, Label: "Cover letter"}
	resolution, handled, err := b.applicationDocumentTextResolver(lazy)(t.Context(), field)
	require.NoError(t, err)
	require.True(t, handled)
	b.cfg.UserID = "other-account"
	result := b.fillApplicationDocumentText(t.Context(), nil, lazy, field, resolution)
	require.Error(t, result.Err)
	require.False(t, result.Filled)
}

func TestDocumentTextWorkerSubmitsOptionalNarrativeStepInBothEngines(t *testing.T) {
	for _, mode := range []domain.ApplyEngineMode{domain.ApplyEngineLegacy, domain.ApplyEngineAdaptive} {
		t.Run(string(mode), func(t *testing.T) {
			b, lazy, tailor := textCoverFixture(t, domain.CoverDocumentModeWhenAccepted)
			store := config.NewStore(b.cfg.DB)
			require.NoError(t, store.Set(domain.SystemUserID, keyApplyEngineConfig, domain.ApplyEngineConfig{Mode: mode}))
			b.cfg.EngineStore, b.cfg.EngineMode = store, mode
			b.cfg.AdaptiveLLM = &stubLLM{proposals: []LLMFieldProposal{{Ref: "f1", Action: "fill", IntentType: FieldIntentProfile, BindingKey: "unsupported.summary"}}}
			markup := fixtureHTML(t, "document-text-application.html")
			br := workerFixtureBrowser(t, func(string) string { return markup })
			require.True(t, b.submitEasyApply(t.Context(), br, lazy.job, lazy, 8, "fixture", nil, llm.UsageSnapshot{}))
			require.Equal(t, 1, tailor.calls)
			var outcome, engine, coverVersion string
			require.NoError(t, b.cfg.DB.QueryRow("SELECT outcome,engine FROM apply_attempts WHERE user_id=? AND job_id=?", b.cfg.UserID, lazy.job.ID).Scan(&outcome, &engine))
			require.Equal(t, string(OutcomeSubmittedConfirmed), outcome)
			require.Equal(t, string(mode), engine)
			require.NoError(t, b.cfg.DB.QueryRow("SELECT cover_letter_content_version_id FROM jobs_applied WHERE user_id=? AND id=?", b.cfg.UserID, lazy.job.ID).Scan(&coverVersion))
			require.Equal(t, lazy.coverVersionID, coverVersion)
			require.NotEmpty(t, coverVersion)
		})
	}
}

func TestRequiredCoverTextUsesWhenRequiredPolicy(t *testing.T) {
	b, lazy, tailor := textCoverFixture(t, domain.CoverDocumentModeWhenRequired)
	field := SnapField{Ref: "f0", Type: SnapTypeTextarea, Label: "Cover letter", Required: true}
	resolution, handled, err := b.applicationDocumentTextResolver(lazy)(t.Context(), field)
	require.NoError(t, err)
	require.True(t, handled)
	require.Equal(t, ActionFill, resolution.Action)
	require.Equal(t, tailor.body, resolution.Value)
	require.Equal(t, 1, tailor.calls)
}

func TestDocumentTextPreSubmitRejectsChangedApprovedVersion(t *testing.T) {
	b, lazy, _ := textCoverFixture(t, domain.CoverDocumentModeWhenAccepted)
	markup := "<main data-job-id=72345678><h1>Coordinator</h1><a aria-label='Company, Acme.'>Acme</a><button>Easy Apply</button></main><section class=jobs-easy-apply-modal><h2>Apply to Acme</h2><label for=cover>Cover letter</label><textarea id=cover></textarea><button data-live-test-easy-apply-submit-button onclick='window.submits++'>Submit application</button></section><script>window.submits=0;</script>"
	br := workerFixtureBrowser(t, func(string) string { return markup })
	page := navigateAndWait(t, br, lazy.job.URL)
	fields := evalScanFields(t, page)
	require.Len(t, fields, 1)
	field := captureStepSnapshot(fields, nil, "linkedin", 0, "fixture").Fields[0]
	resolution, handled, err := b.applicationDocumentTextResolver(lazy)(t.Context(), field)
	require.NoError(t, err)
	require.True(t, handled)
	result := b.fillApplicationDocumentText(t.Context(), page, lazy, field, resolution)
	require.NoError(t, result.Err)
	require.True(t, result.Filled)
	filler := &linkedInRodFiller{bot: b, lazy: lazy, page: page}
	ready, err := filler.IsSubmitReady(t.Context())
	require.NoError(t, err)
	require.True(t, ready)
	lazy.coverVersionID = "another-version"
	ready, err = filler.IsSubmitReady(t.Context())
	require.Error(t, err)
	require.False(t, ready)
	submits, err := page.Eval("()=>window.submits")
	require.NoError(t, err)
	require.Zero(t, submits.Value.Int())
}
