package bot

import (
	"encoding/json"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
)

// The same fixture runs against the parent of phase one. Only use APIs
// present in both revisions. Count actual requests to an abstaining loopback
// provider, including retries. No provider or production profile is needed.
func TestQAReleaseReplayAnswers(t *testing.T) {
	db, cfg, k, _ := knowledgeFixture(t)
	svc := applicationanswers.NewService(db, cfg)
	ctx := t.Context()
	for _, user := range []string{"first", "second", "third"} {
		p := domain.ResumeProfile{}
		require.NoError(t, cfg.Set(user, "resume_profile", &p))
		if user == "third" {
			continue
		}
		value := map[string]string{"first": "three months", "second": "six months"}[user]
		id, err := svc.RecordEncounter(ctx, user, domain.ApplicationAnswerEncounter{
			ID: user, JobID: "original", Employer: "Acme", Platform: "linkedin",
			FieldSignature: "notice", Question: "Notice period", Status: "required",
			ProfileRevision: applicationanswers.ProfileRevision(&p),
			Field:           &domain.ApplicationAnswerField{Version: 1, Type: "text"},
		})
		require.NoError(t, err)
		_, err = svc.Confirm(ctx, user, id, domain.ApplicationAnswerConfirmation{
			Revision: 1, Answer: value,
			Reuse: &domain.AnswerMeaningConfirmation{
				Scope:   "employer",
				Meaning: domain.AnswerMeaning{Kind: "fact", Statement: "Question: Notice period\nConfirmed answer: " + value},
			},
		})
		require.NoError(t, err)
	}
	server := newCountingServer(t, func([]byte) string { return `[{"ref":"f0","action":"skip"}]` })
	tracker := &llm.UsageTracker{}
	interpreter := NewLLMFormInterpreter(server.newClient(t).WithTracker(tracker))
	numeric := SnapField{Ref: "f0", Type: SnapTypeNumber, Label: "What is your notice period in months?", Required: true, JobID: "next"}
	choice := SnapField{Ref: "f0", Type: SnapTypeSelect, Label: "Notice period", Options: []string{"6 months", "1 month", "3 months"}, Required: true, JobID: "next"}
	cases := []struct {
		owner, employer string
		field           SnapField
		want            string
	}{
		{"first", "Acme", numeric, "3"}, {"second", "Acme", numeric, "6"},
		{"first", "Acme", choice, "3 months"}, {"second", "Acme", choice, "6 months"},
		{"third", "Acme", numeric, ""}, {"first", "Other", numeric, ""},
	}
	var repeats, wrong, correct, correctAbstentions, holds, asks int
	latencies := make([]int64, 0, len(cases))
	for _, tc := range cases {
		var profile domain.ResumeProfile
		require.NoError(t, cfg.Get(tc.owner, "resume_profile", &profile))
		var err error
		profile.ConfirmedAnswers, err = svc.LoadConfirmedAnswers(ctx, tc.owner)
		require.NoError(t, err)
		snap := makeSnap(tc.field)
		snap.EmployerKey = tc.employer
		started := time.Now()
		r := interpretOne(t, &StepInterpreter{LLM: interpreter, Knowledge: k, KnowledgeUser: tc.owner}, snap, &profile)
		latencies = append(latencies, time.Since(started).Microseconds())
		switch {
		case candidatePending(r) && r.Value == "" && r.Action != ActionFill:
			asks++
			if tc.want != "" {
				repeats++
			} else {
				correctAbstentions++
			}
		case !r.Pending && r.Action == ActionFill && r.Value != "" && r.Value == tc.want:
			correct++
		case r.Value != "" || r.Action == ActionFill:
			wrong++
		default:
			holds++
		}
	}
	usage := tracker.Snapshot()
	require.Equal(t, int(server.requests.Load()), usage.Calls)
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p95Latency := latencies[(95*len(latencies)+99)/100-1]
	require.LessOrEqual(t, p95Latency, int64(2_000_000), "synthetic interpreter p95 latency budget is 2 seconds")
	// Fixed reference tariff in USD per million tokens, independent of date.
	// Each mock input token costs 3 microdollars and each output token 15.
	cost := 3*usage.InputTokens + 15*usage.OutputTokens
	raw, err := json.Marshal(map[string]int64{
		"questions":                int64(len(cases)),
		"correct_reuse":            int64(correct),
		"correct_abstentions":      int64(correctAbstentions),
		"abstentions":              int64(asks),
		"wrong_reuse":              int64(wrong),
		"candidate_prompts":        int64(asks),
		"repeat_prompts":           int64(repeats),
		"other_holds":              int64(holds),
		"provider_calls":           int64(usage.Calls),
		"mock_input_tokens":        usage.InputTokens,
		"mock_output_tokens":       usage.OutputTokens,
		"reference_cost_micro_usd": cost,
		"latency_p95_us":           p95Latency,
	})
	require.NoError(t, err)
	t.Logf("QA_RELEASE %s", raw)
	require.Zero(t, wrong)
	require.Zero(t, holds)
	if os.Getenv("JOBIFAI_REPLAY_BASELINE") != "1" {
		require.Equal(t, 4, correct)
		require.Zero(t, repeats)
		require.LessOrEqual(t, usage.Calls, 2)
	}
}
