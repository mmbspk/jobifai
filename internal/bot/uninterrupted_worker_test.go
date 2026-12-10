package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/jobpage"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/recovery"
)

type uninterruptedRunKey struct{}

type uninterruptedRecoveryModel struct {
	t      *testing.T
	runID  string
	marker *int
	search searchFixtureModel
	form   formStructureFixtureModel
}

func (m *uninterruptedRecoveryModel) Propose(ctx context.Context, r recovery.Request, s recovery.Snapshot) (recovery.Plan, error) {
	require.Same(m.t, m.marker, ctx.Value(uninterruptedRunKey{}))
	require.Equal(m.t, m.runID, r.Scope.RunID)
	require.True(m.t, recovery.WithBudget(ctx, 600, 800) == ctx, "stage transition retains an existing budget")
	if r.Scope.Stage == recovery.Search {
		return m.search.Propose(ctx, r, s)
	}
	require.Equal(m.t, recovery.Form, r.Scope.Stage)
	return m.form.Propose(ctx, r, s)
}
func (m *uninterruptedRecoveryModel) Verify(ctx context.Context, r recovery.Request, s recovery.Snapshot, p recovery.Plan) error {
	require.Same(m.t, m.marker, ctx.Value(uninterruptedRunKey{}))
	if r.Scope.Stage == recovery.Search {
		return m.search.Verify(ctx, r, s, p)
	}
	return m.form.Verify(ctx, r, s, p)
}

type uninterruptedJDModel struct {
	t                        *testing.T
	runID                    string
	marker                   *int
	proposals, verifications atomic.Int32
}

func (m *uninterruptedJDModel) Propose(ctx context.Context, s jobpage.Snapshot) (jobpage.Plan, error) {
	if err := recovery.ReserveRequest(ctx); err != nil {
		return jobpage.Plan{}, err
	}
	m.proposals.Add(1)
	require.Same(m.t, m.marker, ctx.Value(uninterruptedRunKey{}))
	require.Equal(m.t, m.runID, s.Target.RunID)
	require.NotEmpty(m.t, s.Candidates)
	return jobpage.Plan{Version: jobpage.SnapshotVersion, SnapshotID: s.ID, DescriptionRefs: s.Candidates}, nil
}
func (m *uninterruptedJDModel) Verify(ctx context.Context, s jobpage.Snapshot, p jobpage.Plan) (jobpage.Verification, error) {
	if err := recovery.ReserveRequest(ctx); err != nil {
		return jobpage.Verification{}, err
	}
	m.verifications.Add(1)
	v := jobpage.Verification{SnapshotID: s.ID}
	for _, ref := range p.DescriptionRefs {
		n, ok := s.Node(ref)
		require.True(m.t, ok)
		require.Contains(m.t, n.Text, "LIVE-JD-"+s.Target.JobID)
		v.Verdicts = append(v.Verdicts, jobpage.Verdict{Ref: ref, IsDescription: true, Supported: true, Complete: true})
	}
	return v, nil
}

type uninterruptedScorer struct {
	t            *testing.T
	marker       *int
	runID        string
	count        atomic.Int32
	mu           sync.Mutex
	descriptions map[string]string
}

func (s *uninterruptedScorer) EvaluateJob(ctx context.Context, p *domain.ResumeProfile, desc string) (domain.JobScore, error) {
	call := llm.CallContextFrom(ctx)
	require.Equal(s.t, s.runID, call.AutomationRunID)
	require.Same(s.t, s.marker, ctx.Value(uninterruptedRunKey{}))
	require.Contains(s.t, desc, "LIVE-JD-"+call.JobID)
	require.NotNil(s.t, p)
	s.mu.Lock()
	s.descriptions[call.JobID] = desc
	s.mu.Unlock()
	s.count.Add(1)
	return domain.JobScore{Score: 9, Reasoning: "Verified current fixture listing"}, nil
}

type uninterruptedCounters struct{ search, form, jd, answers int32 }

func uninterruptedCounts(m *uninterruptedRecoveryModel, j *uninterruptedJDModel, answers *countingServer) uninterruptedCounters {
	return uninterruptedCounters{search: m.search.proposals.Load(), form: m.form.calls.Load(), jd: j.proposals.Load(), answers: answers.requests.Load()}
}

func uninterruptedAnswerProposal(t *testing.T, body []byte) string {
	var envelope struct {
		Messages []struct{ Content json.RawMessage }
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Errorf("invalid fixture envelope: %v", err)
		return "[]"
	}
	prompt := ""
	for _, message := range envelope.Messages {
		var part string
		if json.Unmarshal(message.Content, &part) == nil {
			prompt += part
			continue
		}
		var parts []struct{ Text string }
		_ = json.Unmarshal(message.Content, &parts)
		for _, part := range parts {
			prompt += part.Text
		}
	}
	marker := "Fields to interpret:\n"
	offset := strings.Index(prompt, marker)
	if offset < 0 {
		t.Error("fixture proposal lacks current fields")
		return "[]"
	}
	var data struct{ Fields []struct{ Ref, Label string } }
	if err := json.NewDecoder(strings.NewReader(prompt[offset+len(marker):])).Decode(&data); err != nil {
		t.Errorf("invalid fixture fields: %v", err)
		return "[]"
	}
	var proposals []LLMFieldProposal
	for _, field := range data.Fields {
		if !strings.Contains(strings.ToLower(field.Label), "how soon can you leave") {
			t.Errorf("unexpected unresolved field in fixture: %s", field.Label)
			proposals = append(proposals, LLMFieldProposal{Ref: field.Ref, Action: "skip", IntentType: FieldIntentLLM})
			continue
		}
		proposals = append(proposals, LLMFieldProposal{Ref: field.Ref, Action: "fill", IntentType: FieldIntentProfile, BindingKey: "application_defaults.notice_period"})
	}
	raw, _ := json.Marshal(proposals)
	return string(raw)
}

func uninterruptedJobID(index int) string { return fmt.Sprintf("823459%02d", index) }
func uninterruptedSearchHTML(platform domain.Platform) string {
	var cards strings.Builder
	for i := 1; i <= 5; i++ {
		id := uninterruptedJobID(i)
		link := "https://www.linkedin.com/jobs/view/" + id + "/"
		if platform == domain.PlatformSeek {
			link = "https://au.seek.com/job/" + id
		}
		fmt.Fprintf(&cards, `<article role="article"><h2><a data-part="title" href="%s">Worker Engineer %d</a></h2><p data-part="employer">Acme Works</p><span data-part="location">Adelaide</span><span>Easy Apply Quick Apply</span></article>`, link, i)
	}
	header := `<header id="global-nav">Signed in</header>`
	if platform == domain.PlatformSeek {
		header = `<header data-automation="signed-in-nav">Signed in</header>`
	}
	return `<!doctype html><html><body>` + header + `<main><h1>Current search results</h1><section role="list" data-component="vacancy-list">` + cards.String() + `</section></main></body></html>`
}

func uninterruptedFormControls(id string, index int) string {
	controls := `<label for="name-` + id + `">First name</label><input id="name-` + id + `" required><label id="notice-label-` + id + `">How soon can you leave?</label><div role="textbox" contenteditable="true" aria-required="true" aria-labelledby="notice-label-` + id + `" id="notice-` + id + `" style="width:300px;min-height:32px;border:1px solid"></div>`
	if index >= 4 {
		controls += `<label id="full-label-` + id + `">Full name</label><div role="textbox" contenteditable="true" aria-required="true" aria-labelledby="full-label-` + id + `" id="full-` + id + `" style="width:300px;min-height:32px;border:1px solid"></div>`
	}
	if index == 4 {
		controls += `<fieldset><legend>Do you require sponsorship?</legend><label><input type="radio" name="sponsorship" value="yes" required>Yes</label><label><input type="radio" name="sponsorship" value="no" required>No</label></fieldset>`
	}
	return controls
}
func uninterruptedWireForm(id string, index int, linkedIn bool) string {
	fullMarkup := `<label id="full-label-` + id + `">Full name</label><div role="textbox" contenteditable="true" aria-required="true" aria-labelledby="full-label-` + id + `" id="full-` + id + `" style="width:300px;min-height:32px;border:1px solid"></div>`
	conditional := ""
	if index == 3 {
		encoded, _ := json.Marshal(fullMarkup)
		conditional = `document.getElementById('notice-` + id + `').addEventListener('input',()=>{if(!document.getElementById('full-` + id + `')&&document.getElementById('notice-` + id + `').textContent.trim())document.getElementById('controls').insertAdjacentHTML('beforeend',` + string(encoded) + `);});`
	}
	submit := `localStorage.setItem('submits-` + id + `',String(Number(localStorage.getItem('submits-` + id + `')||0)+1));localStorage.setItem('applied-` + id + `','true');`
	if linkedIn {
		submit += `scope.textContent='Your application was sent to Acme Works';`
	} else {
		submit += `history.pushState(null,'','/job/` + id + `/apply/success');scope.outerHTML='<main><h1 id="applicationSent">Application sent</h1><span>Your application has been sent to Acme Works</span></main>';`
	}
	nextMarker := `next.setAttribute('data-testid','review-submit-application');`
	if linkedIn {
		nextMarker = `next.removeAttribute('data-live-test-easy-apply-next-button');next.setAttribute('data-live-test-easy-apply-submit-button','');`
	}
	return conditional + `const next=document.getElementById('next');next.onclick=()=>{const values={name:document.getElementById('name-` + id + `').value,notice:document.getElementById('notice-` + id + `').textContent,full:document.getElementById('full-` + id + `')?.textContent||''};localStorage.setItem('values-` + id + `',JSON.stringify(values));document.getElementById('controls').innerHTML='';scope.querySelector('progress').value=2;` + nextMarker + `next.textContent='Submit application';next.onclick=event=>{if(!event.isTrusted)return;` + submit + `};};`
}
func uninterruptedListingHTML(platform domain.Platform, id string, index int, apply bool) string {
	if apply {
		controls := uninterruptedFormControls(id, index)
		return `<!doctype html><html><body><header data-automation="signed-in-nav">Signed in</header><form data-testid="quick-apply-form"><h1>Your details</h1><progress value="1" max="2"></progress><div id="controls">` + controls + `</div><button id="next" type="button" data-testid="continue-button">Continue</button></form><script>const scope=document.querySelector('form');` + uninterruptedWireForm(id, index, false) + `</script></body></html>`
	}
	tag := "div"
	if index >= 3 {
		tag = "article"
	}
	description := strings.Repeat("LIVE-JD-"+id+" Build and operate the current employer's reliable engineering services. ", 6)
	company := `<div class="job-details-jobs-unified-top-card__company-name"><a aria-label="Company, Acme Works" href="https://www.linkedin.com/company/acme-works">Acme Works</a></div>`
	cta := `<button id="cta">Easy Apply</button>`
	wire := ""
	if platform == domain.PlatformSeek {
		company = `<a data-automation="job-detail-company-name" href="https://au.seek.com/companies/acme-works">Acme Works</a>`
		cta = `<a data-automation="job-detail-apply" id="cta" href="/job/` + id + `/apply">Quick Apply</a>`
		wire = `if(localStorage.getItem('applied-` + id + `'))document.getElementById('cta').textContent='Applied';`
	} else {
		modal := `<h2>Apply to Acme Works</h2><progress value="1" max="2"></progress><div id="controls">` + uninterruptedFormControls(id, index) + `</div><button id="next" type="button" data-live-test-easy-apply-next-button>Next</button>`
		encoded, _ := json.Marshal(modal)
		wire = `document.getElementById('cta').onclick=()=>{const scope=document.createElement('div');scope.className='jobs-easy-apply-modal';scope.setAttribute('role','dialog');scope.setAttribute('aria-label','Easy Apply');scope.innerHTML=` + string(encoded) + `;document.body.appendChild(scope);` + uninterruptedWireForm(id, index, true) + `};`
	}
	return fmt.Sprintf(`<!doctype html><html><body><header id="global-nav" data-automation="signed-in-nav">Signed in</header><main data-job-id="%s"><h1>Worker Engineer %d</h1>%s%s<%s data-layout="unfamiliar-copy"><h2>Responsibilities</h2><p>%s</p></%s></main><script>%s</script></body></html>`, id, index, company, cta, tag, description, tag, wire)
}

func TestUninterruptedWorker_SearchListingApplicationRecovery(t *testing.T) {
	for _, mode := range []domain.ApplyEngineMode{domain.ApplyEngineLegacy, domain.ApplyEngineAdaptive} {
		for _, platform := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
			t.Run(string(mode)+"/"+string(platform), func(t *testing.T) {
				// Each engine/board pair owns its database, user and browser.
				t.Parallel()
				database := openMappingDB(t)
				settings := config.NewStore(database)
				user := "uninterrupted-" + string(mode) + "-" + string(platform)
				runID := "one-run-" + string(mode) + "-" + string(platform)
				_, err := database.Exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,?)", user, user+"@fixture.test", "fixture")
				require.NoError(t, err)
				if mode == domain.ApplyEngineAdaptive {
					require.NoError(t, settings.Set(domain.SystemUserID, keyApplyEngineConfig, domain.ApplyEngineConfig{Mode: mode}))
				} else {
					require.Equal(t, domain.ApplyEngineLegacy, loadEngineConfig(settings).Mode, "unconfigured Auto Bot selects the production default")
				}
				profiles := make([]*domain.ResumeProfile, 5)
				for i := range profiles {
					profiles[i] = basicProfile()
					profiles[i].PersonalInformation.Name = fmt.Sprintf("Candidate%d", i+1)
					profiles[i].ApplicationDefaults.NoticePeriod = fmt.Sprintf("%d weeks", i+2)
					profiles[i].ApplicationDefaults.RequiresSponsorship = nil
					profiles[i].ApplicationDefaults.FormAnswers = map[string]string{}
				}
				require.NoError(t, settings.Set(user, "resume_profile", profiles[0]))
				var current atomic.Int32
				marker := new(int)
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
				defer cancel()
				ctx = recovery.WithBudget(context.WithValue(ctx, uninterruptedRunKey{}, marker), 60, 80)
				model := &uninterruptedRecoveryModel{t: t, runID: runID, marker: marker}
				jd := &uninterruptedJDModel{t: t, runID: runID, marker: marker}
				scorer := &uninterruptedScorer{t: t, runID: runID, marker: marker, descriptions: map[string]string{}}
				answerServer := newGroundedCountingServer(t, func(body []byte) string { return uninterruptedAnswerProposal(t, body) })
				pageStore := jobpage.NewSQLStore(database)
				pageReader := jobpage.NewReader(pageStore, func(context.Context) (jobpage.Config, error) {
					return jobpage.Config{Recovery: jobpage.ModeOn, Reuse: jobpage.ModeOn, Limits: jobpage.DefaultLimits()}, nil
				}, func(context.Context, jobpage.Limits) (jobpage.Model, error) { return jd, nil })
				var completedMu sync.Mutex
				completed := map[int]uninterruptedCounters{}
				b := New(Config{DB: database, UserID: user, AutomationRunID: runID, Platform: platform, EngineStore: settings, EngineMode: mode, Profile: profiles[0], ProfileLoader: func() *domain.ResumeProfile { return profiles[int(current.Load())] }, Scorer: scorer, RecoveryStore: &recovery.DBStore{DB: database}, RecoveryModel: model, AdaptiveMapping: &DBMappingStore{DB: database, UserID: user}, AdaptiveLLM: NewLLMFormInterpreter(answerServer.newClient(t)), ApplicationAnswers: applicationanswers.NewService(database, settings), JobPageReader: pageReader, JobPageStore: pageStore, OnApplied: func() {
					completedMu.Lock()
					completed[int(current.Load())+1] = uninterruptedCounts(model, jd, answerServer)
					completedMu.Unlock()
				}})
				b.cfg.Settings.MaxJobsPerKeyword = 5
				b.cfg.Settings.HumanBehavior = domain.HumanBehaviorConfig{PauseBetweenJobsMin: 1, PauseBetweenJobsMax: 2, InteractionPauseMin: 0.01, InteractionPauseMax: 0.02}
				var dispatchMu sync.Mutex
				profileErrors := []error{}
				br := workerFixtureBrowser(t, func(raw string) string {
					parsed, _ := url.Parse(raw)
					if strings.Contains(parsed.Path, "/jobs/search") || platform == domain.PlatformSeek && strings.HasPrefix(parsed.Path, "/jobs") {
						return uninterruptedSearchHTML(platform)
					}
					id := seekJobIDFromURL(raw)
					if platform == domain.PlatformLinkedIn {
						id = linkedInExpectedID(raw)
					}
					index := 0
					for i := 1; i <= 5; i++ {
						if id == uninterruptedJobID(i) {
							index = i
							break
						}
					}
					if index == 0 {
						return "<html><body>Unsupported fixture route</body></html>"
					}
					current.Store(int32(index - 1))
					if err := settings.Set(user, "resume_profile", profiles[index-1]); err != nil {
						dispatchMu.Lock()
						profileErrors = append(profileErrors, err)
						dispatchMu.Unlock()
					}
					return uninterruptedListingHTML(platform, id, index, strings.Contains(parsed.Path, "/apply"))
				})
				page, err := br.Page(proto.TargetCreateTarget{URL: "about:blank"})
				require.NoError(t, err)
				defer func() { _ = page.Close() }()
				target := domain.SearchTarget{Location: "Adelaide"}
				var applied int
				if platform == domain.PlatformLinkedIn {
					applied = b.processKeyword(ctx, br, page, "Engineer", 5, target)
				} else {
					applied = b.processSeekKeyword(ctx, br, page, "Engineer", 5, "Adelaide", target)
				}
				require.NoError(t, ctx.Err())
				require.Equal(t, 4, applied, "missing required facts defer only job four; the fifth eligible job still submits")
				require.False(t, b.IsPaused())
				require.NotEqual(t, domain.BotStateError, b.State())
				dispatchMu.Lock()
				require.Empty(t, profileErrors)
				dispatchMu.Unlock()
				require.Equal(t, int32(5), scorer.count.Load())
				require.Equal(t, 5, b.cfg.Settings.MaxJobsPerKeyword)
				require.True(t, recovery.WithBudget(ctx, 600, 800) == ctx, "the original run budget cannot be replaced")
				completedMu.Lock()
				require.Len(t, completed, 4)
				cold, warm, changed, last := completed[1], completed[2], completed[3], completed[5]
				completedMu.Unlock()
				require.Greater(t, cold.search, int32(0))
				require.Greater(t, cold.form, int32(0))
				require.Greater(t, cold.jd, int32(0))
				require.Greater(t, cold.answers, int32(0))
				require.Equal(t, cold, warm, "the next job reuses learned methods and resolves current facts without another model request")
				require.Greater(t, changed.form, warm.form, "the conditional custom field repairs in the same application")
				require.Greater(t, changed.jd, warm.jd, "changed JD structure repairs in the same run")
				require.Equal(t, changed.jd, last.jd, "the final job reuses the current JD method")
				var confirmed, attempts int
				require.NoError(t, database.QueryRow("SELECT count(*) FROM jobs_applied WHERE user_id=?", user).Scan(&confirmed))
				require.Equal(t, 4, confirmed)
				require.NoError(t, database.QueryRow("SELECT count(*) FROM apply_attempts WHERE user_id=? AND outcome='submitted_confirmed' AND engine=?", user, string(mode)).Scan(&attempts))
				require.Equal(t, 4, attempts)
				var allAttempts int
				require.NoError(t, database.QueryRow("SELECT count(*) FROM apply_attempts WHERE user_id=?", user).Scan(&allAttempts))
				require.Equal(t, 5, allAttempts, "conditional recovery retains one original attempt per job")
				var probeURL string
				require.NoError(t, database.QueryRow("SELECT url FROM apply_attempts WHERE user_id=? AND job_id=? AND outcome='submitted_confirmed'", user, uninterruptedJobID(5)).Scan(&probeURL))
				probe := navigateAndWait(t, br, probeURL)
				value, err := probe.Eval(`()=>Array.from({length:5},(_,i)=>{const id='8234590'+(i+1);return {id,submits:Number(localStorage.getItem('submits-'+id)||0),values:JSON.parse(localStorage.getItem('values-'+id)||'null')};})`)
				require.NoError(t, err)
				var observed []struct {
					ID      string                               `json:"id"`
					Submits int                                  `json:"submits"`
					Values  *struct{ Name, Notice, Full string } `json:"values"`
				}
				require.NoError(t, value.Value.Unmarshal(&observed))
				require.Len(t, observed, 5)
				for i, row := range observed {
					if i == 3 {
						require.Zero(t, row.Submits)
						require.Nil(t, row.Values)
						continue
					}
					require.Equal(t, 1, row.Submits, "each job dispatches Submit exactly once")
					require.NotNil(t, row.Values)
					require.Equal(t, profiles[i].PersonalInformation.Name, row.Values.Name)
					require.Equal(t, profiles[i].ApplicationDefaults.NoticePeriod, row.Values.Notice)
					if i >= 2 {
						require.Equal(t, profiles[i].PersonalInformation.Name+" "+profiles[i].PersonalInformation.Surname, row.Values.Full)
					}
				}
				var missing int
				require.NoError(t, database.QueryRow("SELECT count(*) FROM application_answer_reviews WHERE user_id=? AND status='required'", user).Scan(&missing))
				require.Greater(t, missing, 0)
				var proposedMissing, usedMissing string
				require.NoError(t, database.QueryRow("SELECT proposed_answer,answer_used FROM application_answer_encounters WHERE user_id=? AND job_id=? AND question LIKE '%sponsorship%' ORDER BY seq DESC LIMIT 1", user, uninterruptedJobID(4)).Scan(&proposedMissing, &usedMissing))
				require.Empty(t, proposedMissing, "required sponsorship cannot be invented")
				require.Empty(t, usedMissing, "the missing answer cannot be reported as used")
				t.Logf("uninterrupted run=%s engine=%s platform=%s applied=%d cold=%+v warm=%+v changed=%+v last=%+v", runID, mode, platform, applied, cold, warm, changed, last)
			})
		}
	}
}
