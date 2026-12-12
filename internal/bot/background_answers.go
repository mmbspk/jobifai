package bot

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/questions"
)

// Background answering limits, agreed for the user's own credits.
const (
	// BackgroundDailyCredits caps background answering per user per UTC day.
	BackgroundDailyCredits = 20
	// BackgroundMinBalance pauses background answering below this balance, so
	// it never competes with the user's applications for their last credits.
	BackgroundMinBalance = 100
	// BackgroundBatchSize is the most questions sent in one model request.
	BackgroundBatchSize = 20
	// BackgroundOptionalSightings is how often an optional question must have
	// been seen before background answering spends anything on it. It is the
	// same threshold that lists those questions for the candidate.
	BackgroundOptionalSightings = applicationanswers.MinOptionalSightings
)

// Background check outcomes, remembered per question and saved-information
// revision.
const (
	BackgroundAnswerable   = "answerable"
	BackgroundUnanswerable = "unanswerable"
	// BackgroundUnsupported marks questions this path never sends: uploads,
	// declarations, written responses and unsupported controls.
	BackgroundUnsupported = "unsupported"
)

// backgroundMaxBatches bounds one run; the daily credit cap bounds the day.
const backgroundMaxBatches = 10

// BackgroundAnswerStore is the owned saved-question access background
// answering needs. The application-answers service implements it.
type BackgroundAnswerStore interface {
	BackgroundCandidates(ctx context.Context, userID string, limit, minOptionalSightings int) ([]domain.BackgroundQuestion, string, error)
	ReleaseGap(ctx context.Context, userID, reviewID string) (bool, error)
	RecordBackgroundCheck(ctx context.Context, userID, reviewID, revision, outcome string) error
	BackgroundUsers(ctx context.Context) ([]string, error)
}

// BackgroundResult reports one background run for one user.
type BackgroundResult struct {
	Checked    int
	Answerable int
	Released   int
	Skipped    string // why nothing ran, if anything
}

type backgroundGuard struct {
	mu      sync.Mutex
	running map[string]bool
}

func (g *backgroundGuard) start(user string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running == nil {
		g.running = map[string]bool{}
	}
	if g.running[user] {
		return false
	}
	g.running[user] = true
	return true
}

func (g *backgroundGuard) done(user string) {
	g.mu.Lock()
	delete(g.running, user)
	g.mu.Unlock()
}

var backgroundRuns backgroundGuard

// backgroundSpentToday is what background answering has burned today (UTC).
func (m *Manager) backgroundSpentToday(ctx context.Context, userID string) (int64, error) {
	var spent int64
	err := m.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(credits_burned),0) FROM llm_usage_events WHERE user_id=? AND task=? AND datetime(created_at)>=datetime('now','start of day')`, userID, domain.TaskBackgroundAnswer).Scan(&spent)
	return spent, err
}

// backgroundBalanceLow reports whether the user's balance is below the floor.
// Without a quota service there is nothing to protect.
func (m *Manager) backgroundBalanceLow(ctx context.Context, userID string) bool {
	status, ok := m.llmQuota.(interface {
		Status(context.Context, string) (domain.QuotaStatus, error)
	})
	if !ok {
		return false
	}
	st, err := status.Status(ctx, userID)
	return err != nil || st.RemainingCredits < BackgroundMinBalance
}

// BackgroundAnswer tries to answer saved questions from the user's profile
// outside an application, in batched model requests through the normal
// proposal and independent verification path. Verified meanings are learned
// into the shared catalog, and missing-information gaps the profile can now
// answer are released for ordinary re-evaluation. It never fills a form,
// starts an application or submits anything. One run per user at a time.
func (m *Manager) BackgroundAnswer(ctx context.Context, userID string) (BackgroundResult, error) {
	var result BackgroundResult
	store, ok := m.applicationAnswers.(BackgroundAnswerStore)
	if !ok || m.db == nil || userID == "" {
		result.Skipped = "unavailable"
		return result, nil
	}
	if !backgroundRuns.start(userID) {
		result.Skipped = "already running"
		return result, nil
	}
	defer backgroundRuns.done(userID)
	if m.backgroundBalanceLow(ctx, userID) {
		result.Skipped = "low balance"
		return result, nil
	}
	allowLLMOverrides := false
	if m.userTypeChecker != nil {
		isAdmin, isTester := m.userTypeChecker(userID)
		allowLLMOverrides = isAdmin || isTester
	}
	gs := config.ResolveOperationalSettings(m.cfgStore, userID, allowLLMOverrides)
	apiKey, isPersonal, keyErr := config.ResolveEffectiveLLMKey(m.cfgStore, m.secrets, userID, allowLLMOverrides, &gs)
	if keyErr != nil {
		result.Skipped = "no AI provider"
		return result, nil
	}
	base := m.userLLMClient(userID, gs, apiKey, isPersonal)
	if base == nil {
		result.Skipped = "no AI provider"
		return result, nil
	}
	client, err := m.taskClient(base, gs, "form_filling")
	if err != nil {
		return result, err
	}
	var profile domain.ResumeProfile
	if err := m.cfgStore.Get(userID, "resume_profile", &profile); err != nil {
		result.Skipped = "no profile"
		return result, nil
	}
	enriched := m.enrichConfirmedProfile(userID, &profile)
	ctx = llm.AttachAttribution(llm.WithTask(ctx, domain.TaskBackgroundAnswer), domain.LLMCallContext{UserID: userID})
	si := &StepInterpreter{
		LLM:            NewLLMFormInterpreter(client),
		Preferences:    m.loadCurrentWorkPreferences(userID),
		Knowledge:      newAnswerKnowledge(&facts.Store{DB: m.db}, &questions.Store{DB: m.db}),
		KnowledgeUser:  userID,
		AnswerOptional: true,
	}
	return m.runBackgroundBatches(ctx, userID, store, si, enriched)
}

func (m *Manager) runBackgroundBatches(ctx context.Context, userID string, store BackgroundAnswerStore, si *StepInterpreter, profile *domain.ResumeProfile) (BackgroundResult, error) {
	var result BackgroundResult
	runRevision := ""
	for batch := 0; batch < backgroundMaxBatches; batch++ {
		spent, err := m.backgroundSpentToday(ctx, userID)
		if err != nil {
			return result, err
		}
		if spent >= BackgroundDailyCredits {
			result.Skipped = "daily limit reached"
			return result, nil
		}
		if m.backgroundBalanceLow(ctx, userID) {
			result.Skipped = "low balance"
			return result, nil
		}
		candidates, revision, err := store.BackgroundCandidates(ctx, userID, BackgroundBatchSize, BackgroundOptionalSightings)
		if err != nil {
			return result, err
		}
		if len(candidates) == 0 {
			return result, nil
		}
		// The profile is read once per run. If the saved information changed
		// since, stop: the save's own trigger runs again with current facts,
		// and nothing is recorded against a revision it was not checked with.
		if runRevision == "" {
			runRevision = revision
		} else if revision != runRevision {
			result.Skipped = "profile changed"
			return result, nil
		}
		snap, byRef, unsupported, duplicates := backgroundSnapshot(candidates)
		for _, q := range unsupported {
			if err := store.RecordBackgroundCheck(ctx, userID, q.ReviewID, revision, BackgroundUnsupported); err != nil {
				return result, err
			}
		}
		if len(byRef) == 0 {
			if len(unsupported) == 0 {
				return result, nil
			}
			continue
		}
		interp, err := si.InterpretStep(ctx, snap, profile)
		if err != nil {
			// Provider, quota and cancellation failures stay operational: no
			// question is marked as checked, so a later run retries it.
			return result, fmt.Errorf("background answering: %w", err)
		}
		for _, r := range interp.Fields {
			q, ok := byRef[r.Ref]
			if !ok {
				continue
			}
			// The same question saved for another platform or employer shares
			// this result, so it is not charged again in a later batch.
			same := append([]domain.BackgroundQuestion{q}, duplicates[r.Ref]...)
			outcome := BackgroundUnanswerable
			if r.Action == ActionFill && !r.Pending && (r.Source != SourceLLM || r.Provenance == ProvenanceVerifiedByModel) {
				outcome = BackgroundAnswerable
			}
			for _, q := range same {
				if outcome == BackgroundAnswerable {
					result.Answerable++
					if !q.Optional {
						released, err := store.ReleaseGap(ctx, userID, q.ReviewID)
						if err != nil {
							return result, err
						}
						if released {
							result.Released++
						}
					}
				}
				if err := store.RecordBackgroundCheck(ctx, userID, q.ReviewID, revision, outcome); err != nil {
					return result, err
				}
				result.Checked++
			}
		}
	}
	return result, nil
}

// backgroundSnapshot turns saved questions into one neutral step. Duplicate
// question shapes are left for a later batch, and controls this path cannot
// answer (uploads, unsupported controls, declarations and written responses)
// are not sent at all.
func backgroundSnapshot(candidates []domain.BackgroundQuestion) (StepSnapshot, map[string]domain.BackgroundQuestion, []domain.BackgroundQuestion, map[string][]domain.BackgroundQuestion) {
	var unsupported []domain.BackgroundQuestion
	duplicates := map[string][]domain.BackgroundQuestion{}
	refBySig := map[string]string{}
	snap := StepSnapshot{V: SnapshotSchemaV1, Platform: "background", StepTitle: "background-answers"}
	byRef := map[string]domain.BackgroundQuestion{}
	seen := map[string]bool{}
	for _, q := range candidates {
		f := SnapField{
			Ref: fmt.Sprintf("f%d", len(snap.Fields)), Label: q.Question, Group: q.Field.Group, HelpText: q.Field.HelpText,
			Type: SnapFieldType(q.Field.Type), Options: append([]string(nil), q.Field.Options...), Required: q.Field.Required,
			MaxChars: q.Field.MaxChars, MinValue: q.Field.MinValue, MaxValue: q.Field.MaxValue, StepValue: q.Field.StepValue,
			Pattern: q.Field.Pattern, InputType: q.Field.InputType, JobID: q.JobID, JobLocation: q.Country,
		}
		if f.Type == SnapTypeFile || f.Type == SnapTypeUnsupported || f.Type == "" || q.Field.Truncated || manualDeclaration(f) || writtenResponseField(f) {
			unsupported = append(unsupported, q)
			continue
		}
		sig := f.FieldSignature(snap.Platform)
		if seen[sig] {
			duplicates[refBySig[sig]] = append(duplicates[refBySig[sig]], q)
			continue
		}
		seen[sig] = true
		refBySig[sig] = f.Ref
		byRef[f.Ref] = q
		snap.Fields = append(snap.Fields, f)
	}
	return snap, byRef, unsupported, duplicates
}

// BackgroundAnswerAll runs background answering for every user with saved
// questions, for the nightly schedule. Each user's limits apply separately.
func (m *Manager) BackgroundAnswerAll(ctx context.Context) {
	store, ok := m.applicationAnswers.(BackgroundAnswerStore)
	if !ok {
		return
	}
	users, err := store.BackgroundUsers(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("background answering: users unavailable")
		return
	}
	for _, user := range users {
		if ctx.Err() != nil {
			return
		}
		if res, err := m.BackgroundAnswer(ctx, user); err != nil && !errors.Is(err, context.Canceled) {
			log.Warn().Err(err).Str("user_id", user).Msg("background answering stopped")
		} else if res.Checked > 0 {
			log.Info().Str("user_id", user).Int("checked", res.Checked).Int("answerable", res.Answerable).Int("released", res.Released).Msg("background answering finished")
		}
	}
}

// StartBackgroundAnswerAll runs the nightly pass on its own goroutine, so it
// never delays other periodic work. A pass still running is not restarted.
func (m *Manager) StartBackgroundAnswerAll(ctx context.Context) {
	if !m.backgroundNightly.CompareAndSwap(false, true) {
		return
	}
	m.backgroundWG.Add(1)
	go func() {
		defer m.backgroundWG.Done()
		defer m.backgroundNightly.Store(false)
		m.BackgroundAnswerAll(ctx)
	}()
}

// WaitForBackgroundAnswering waits for a nightly pass to finish or ctx to end,
// for shutdown. Cancelling a pass is safe: unfinished questions are not
// marked checked.
func (m *Manager) WaitForBackgroundAnswering(ctx context.Context) bool {
	done := make(chan struct{})
	go func() {
		m.backgroundWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}
