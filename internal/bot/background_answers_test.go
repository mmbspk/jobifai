package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/pricing"
	"github.com/user/jobifai/internal/questions"
	"github.com/user/jobifai/internal/usage"
)

func TestBackgroundAnsweringReleasesAnswerableGapsOnceAndRespectsTheDailyCap(t *testing.T) {
	db := openMappingDB(t)
	_, err := db.Exec(`INSERT INTO users(id,email,password_hash) VALUES('candidate','candidate@fixture.test','fixture')`)
	require.NoError(t, err)
	cfg := config.NewStore(db)
	svc := applicationanswers.NewService(db, cfg)
	ctx := context.Background()
	profile := noticeProfile("2 weeks")
	require.NoError(t, cfg.Set("candidate", "resume_profile", profile))

	record := func(id, question, fieldType string, options []string) string {
		e := domain.ApplicationAnswerEncounter{ID: id, FieldSignature: "sig-" + id, Question: question, Status: "required", Platform: "linkedin", ProfileRevision: applicationanswers.ProfileRevision(&profile), Reason: domain.ApplicationAnswerMissingFactReason, Source: "review", Field: &domain.ApplicationAnswerField{Version: 1, Type: fieldType, Options: options, Required: true}}
		reviewID, err := svc.RecordEncounter(ctx, "candidate", e)
		require.NoError(t, err)
		return reviewID
	}
	answerable := record("notice", "How many weeks must you work out before leaving your current role?", "text", nil)
	missing := record("forklift", "How many years have you operated a forklift?", "text", nil)
	declaration := record("declare", "I certify that the information provided is true and complete", "checkbox", []string{"I agree"})

	server := newCountingServer(t, func(body []byte) string {
		if strings.Contains(string(body), "VERIFY_GROUNDED_FORM_ANSWERS_V1") {
			return fixtureGroundedVerdicts(body, true)
		}
		notice := refBefore(body, "work out before leaving")
		var proposals []LLMFieldProposal
		for _, ref := range extractRefsFromPromptBody(body) {
			if ref == notice {
				proposals = append(proposals, LLMFieldProposal{Ref: ref, Action: "fill", IntentType: FieldIntentLLM, Value: "2 weeks", Evidence: []ProfileEvidence{{Path: "/application_defaults/notice_period", Quote: "2 weeks"}}})
				continue
			}
			proposals = append(proposals, LLMFieldProposal{Ref: ref, Action: "skip"})
		}
		raw, _ := json.Marshal(proposals)
		return string(raw)
	})
	m := &Manager{db: db, applicationAnswers: svc}
	billed := server.newClient(t).WithUserID("candidate").WithBilling(llm.BillingHooks{Ledger: &usage.Ledger{DB: db, Catalog: pricing.DefaultCatalog()}})
	si := &StepInterpreter{LLM: NewLLMFormInterpreter(billed), Knowledge: newAnswerKnowledge(&facts.Store{DB: db}, &questions.Store{DB: db}), KnowledgeUser: "candidate", AnswerOptional: true}
	bgCtx := llm.WithTask(ctx, domain.TaskBackgroundAnswer)

	res, err := m.runBackgroundBatches(bgCtx, "candidate", svc, si, &profile)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Checked, "the declaration is never sent to the model")
	assert.Equal(t, 1, res.Answerable)
	assert.Equal(t, 1, res.Released)
	assert.Equal(t, int32(2), server.requests.Load(), "one proposal and one verification for the whole batch")
	for id, lifecycle := range map[string]string{answerable: "outdated", missing: "active", declaration: "active"} {
		detail, err := svc.GetReview(ctx, "candidate", id)
		require.NoError(t, err)
		assert.Equal(t, lifecycle, detail.Lifecycle, id)
	}
	var checks int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM background_answer_checks WHERE user_id='candidate'`).Scan(&checks))
	assert.Equal(t, 3, checks)
	var tasks []string
	rows, err := db.Query(`SELECT task FROM llm_usage_events WHERE user_id='candidate'`)
	require.NoError(t, err)
	for rows.Next() {
		var task string
		require.NoError(t, rows.Scan(&task))
		tasks = append(tasks, task)
	}
	require.NoError(t, rows.Close())
	assert.Equal(t, []string{domain.TaskBackgroundAnswer, domain.TaskBackgroundAnswer}, tasks, "real background calls are billed under the task the daily cap counts")

	res, err = m.runBackgroundBatches(bgCtx, "candidate", svc, si, &profile)
	require.NoError(t, err)
	assert.Zero(t, res.Checked)
	assert.Equal(t, int32(2), server.requests.Load(), "unchanged gaps cost nothing on the next run")

	profile.Summary = "Changed summary"
	require.NoError(t, cfg.Set("candidate", "resume_profile", profile))
	_, err = db.Exec(`INSERT INTO llm_usage_events(id,user_id,task,provider,requested_model,actual_model,credits_burned) VALUES('spent','candidate',?,'claude','m','m',?)`, domain.TaskBackgroundAnswer, BackgroundDailyCredits)
	require.NoError(t, err)
	res, err = m.runBackgroundBatches(bgCtx, "candidate", svc, si, &profile)
	require.NoError(t, err)
	assert.Equal(t, "daily limit reached", res.Skipped)
	assert.Equal(t, int32(2), server.requests.Load(), "nothing is spent past the daily cap")
}

type lowBalanceQuota struct{ remaining int64 }

func (lowBalanceQuota) BeforeLLM(context.Context, string, string, int, int) error { return nil }
func (lowBalanceQuota) RecordLLM(context.Context, string, string, int64, int64) error {
	return nil
}
func (q lowBalanceQuota) Status(context.Context, string) (domain.QuotaStatus, error) {
	return domain.QuotaStatus{RemainingCredits: q.remaining}, nil
}

func backgroundFixture(t *testing.T, respond func([]byte) string) (*Manager, *applicationanswers.Service, *StepInterpreter, *countingServer, domain.ResumeProfile, *sql.DB) {
	t.Helper()
	db := openMappingDB(t)
	_, err := db.Exec(`INSERT INTO users(id,email,password_hash) VALUES('candidate','candidate@fixture.test','fixture')`)
	require.NoError(t, err)
	cfg := config.NewStore(db)
	svc := applicationanswers.NewService(db, cfg)
	profile := noticeProfile("2 weeks")
	require.NoError(t, cfg.Set("candidate", "resume_profile", profile))
	server := newCountingServer(t, respond)
	si := &StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t)), Knowledge: newAnswerKnowledge(&facts.Store{DB: db}, &questions.Store{DB: db}), KnowledgeUser: "candidate", AnswerOptional: true}
	return &Manager{db: db, applicationAnswers: svc}, svc, si, server, profile, db
}

func recordGap(t *testing.T, svc *applicationanswers.Service, profile domain.ResumeProfile, id, platform, question string) string {
	t.Helper()
	e := domain.ApplicationAnswerEncounter{ID: id, FieldSignature: "sig-" + id, Question: question, Status: "required", Platform: platform, ProfileRevision: applicationanswers.ProfileRevision(&profile), Reason: domain.ApplicationAnswerMissingFactReason, Source: "review", Field: &domain.ApplicationAnswerField{Version: 1, Type: "text", Required: true}}
	reviewID, err := svc.RecordEncounter(context.Background(), "candidate", e)
	require.NoError(t, err)
	return reviewID
}

func TestBackgroundAnsweringSpendsNothingAtALowBalanceOrAfterAProviderFailure(t *testing.T) {
	m, svc, si, server, profile, db := backgroundFixture(t, func([]byte) string { return "not json" })
	ctx := llm.WithTask(context.Background(), domain.TaskBackgroundAnswer)
	recordGap(t, svc, profile, "notice", "linkedin", "How many weeks must you work out before leaving your current role?")

	m.llmQuota = lowBalanceQuota{remaining: BackgroundMinBalance - 1}
	res, err := m.runBackgroundBatches(ctx, "candidate", svc, si, &profile)
	require.NoError(t, err)
	assert.Equal(t, "low balance", res.Skipped)
	assert.Zero(t, server.requests.Load(), "nothing is spent below the balance floor")

	m.llmQuota = lowBalanceQuota{remaining: BackgroundMinBalance}
	_, err = m.runBackgroundBatches(ctx, "candidate", svc, si, &profile)
	require.Error(t, err, "a provider failure stays operational")
	assert.NotZero(t, server.requests.Load())
	var checks int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM background_answer_checks`).Scan(&checks))
	assert.Zero(t, checks, "a failed run marks nothing as checked, so a later run retries it")
}

func TestDuplicateSavedQuestionsShareOneBackgroundResult(t *testing.T) {
	m, svc, si, server, profile, _ := backgroundFixture(t, func(body []byte) string {
		if strings.Contains(string(body), "VERIFY_GROUNDED_FORM_ANSWERS_V1") {
			return fixtureGroundedVerdicts(body, true)
		}
		var proposals []LLMFieldProposal
		for _, ref := range extractRefsFromPromptBody(body) {
			proposals = append(proposals, LLMFieldProposal{Ref: ref, Action: "fill", IntentType: FieldIntentLLM, Value: "2 weeks", Evidence: []ProfileEvidence{{Path: "/application_defaults/notice_period", Quote: "2 weeks"}}})
		}
		raw, _ := json.Marshal(proposals)
		return string(raw)
	})
	question := "How many weeks must you work out before leaving your current role?"
	linkedin := recordGap(t, svc, profile, "on-linkedin", "linkedin", question)
	seek := recordGap(t, svc, profile, "on-seek", "seek", question)
	res, err := m.runBackgroundBatches(llm.WithTask(context.Background(), domain.TaskBackgroundAnswer), "candidate", svc, si, &profile)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Checked)
	assert.Equal(t, 2, res.Released, "both copies are released from one answer")
	assert.Equal(t, int32(2), server.requests.Load(), "the duplicate is not charged again")
	for _, id := range []string{linkedin, seek} {
		detail, err := svc.GetReview(context.Background(), "candidate", id)
		require.NoError(t, err)
		assert.Equal(t, "outdated", detail.Lifecycle)
	}
}

func TestBackgroundCallsAreBilledUnderTheirOwnTask(t *testing.T) {
	bg := formAnswerTask(llm.WithTask(context.Background(), domain.TaskBackgroundAnswer))
	assert.Equal(t, domain.TaskBackgroundAnswer, llm.CallContextFrom(bg).Task)
	normal := formAnswerTask(context.Background())
	assert.Equal(t, domain.TaskFormAnswer, llm.CallContextFrom(normal).Task)
}

// refBefore finds the field ref whose descriptor contains text in a prompt.
func refBefore(body []byte, text string) string {
	var req struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &req)
	for _, m := range req.Messages {
		i := strings.Index(m.Content, text)
		if i < 0 {
			continue
		}
		j := strings.LastIndex(m.Content[:i], `"ref":"`)
		if j < 0 {
			continue
		}
		rest := m.Content[j+len(`"ref":"`):]
		return rest[:strings.Index(rest, `"`)]
	}
	return ""
}
