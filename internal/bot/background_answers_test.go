package bot

import (
	"context"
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
	"github.com/user/jobifai/internal/questions"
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
	si := &StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t)), Knowledge: newAnswerKnowledge(&facts.Store{DB: db}, &questions.Store{DB: db}), KnowledgeUser: "candidate", AnswerOptional: true}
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
