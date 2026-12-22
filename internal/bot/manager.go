package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/browser"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/jobpage"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/llmpolicy"
	"github.com/user/jobifai/internal/llmreuse"
	"github.com/user/jobifai/internal/pricing"
	"github.com/user/jobifai/internal/quota"
	"github.com/user/jobifai/internal/resume"
	"github.com/user/jobifai/internal/scraper"
	"github.com/user/jobifai/internal/usage"
)

// ConfigReader is the subset of config.Store the Manager needs.
type ConfigReader interface {
	Get(userID, key string, dst any) error
}

// SecretsReader is the subset of config.SecretsStore the Manager needs.
type SecretsReader interface {
	Get(userID, key string) (string, error)
	Has(userID, key string) bool
}

type botEntry struct {
	bot      *Bot
	cancel   context.CancelFunc
	status   domain.BotStatus
	runID    string // shared log stream
	applyRef bool   // one reference belongs to AI Apply
	runRefs  int    // number of operations currently holding the run registration
}

// Manager is the long-lived bot controller exposed to HTTP handlers.
// It supports concurrent bots, one per user, and satisfies handler.BotController.
type Manager struct {
	dryRun             bool
	pageReader         *jobpage.Reader
	pageStore          *jobpage.SQLStore
	mu                 sync.Mutex
	bots               map[string]*botEntry // key = userID
	db                 *sql.DB
	cfgStore           ConfigReader
	secrets            SecretsReader
	sessions           *browser.SessionStore
	tailor             ResumeTailor
	scorer             JobScorer
	halal              JobHalalChecker
	renderer           ResumeRenderer
	marketDir          string
	ctx                context.Context         // lifetime context; cancelled on server shutdown
	seekBrowsers       map[string]*rod.Browser // persistent Seek browser per user
	linkedInBrowsers   map[string]*rod.Browser // persistent LinkedIn browser per user
	browserMu          sync.Mutex              // protects seekBrowsers + linkedInBrowsers
	applications       applicationReservations
	applyMu            sync.Mutex      // protects applyInProgress
	applyInProgress    map[string]bool // userID → AI Apply call in flight
	quotaSessions      SessionQuota    // optional grace sessions for subscribers
	llmQuota           quota.LLMGuard  // optional cost enforcement on bot LLM calls
	llmPolicy          *llmpolicy.Store
	llmCatalog         *pricing.Catalog
	documents          *documents.Service
	usageLedger        *usage.Ledger
	retention          retentionAfterSubmit
	llmReuse           *llmreuse.Store
	formLearning       *FormLearningCoordinator
	submitWorkGuard    documents.UserWorkGuard
	userTypeChecker    func(userID string) (isAdmin, isTester bool) // optional; enables personal provider for testers
	browserMeterSvc    MeterService                                 // optional browser automation billing service
	runLogSink         *RunLogSink                                  // optional; persists dashboard-visible log lines
	activePrepares     sync.Map                                     // userID+jobID -> prepID; in-process prepare exclusivity
	applicationAnswers ApplicationAnswerRecorder
	applicationInput   InputCoordinator
	backgroundNightly  atomic.Bool
	backgroundWG       sync.WaitGroup
}

type retentionAfterSubmit interface {
	AfterSuccessfulSubmit(ctx context.Context, userID string)
}

// SessionQuota coordinates subscriber grace sessions (see internal/quota).
type SessionQuota interface {
	BeginSubscriberSession(userID string)
	EndSubscriberSession(userID string)
}

// SetSessionQuota attaches quota grace session callbacks (optional).
func (m *Manager) SetSessionQuota(q SessionQuota) {
	m.quotaSessions = q
}

// SetRetention wires post-submit PDF eviction (#60).
func (m *Manager) SetRetention(r retentionAfterSubmit) {
	m.retention = r
}

// SetLLMReuse wires exact-generation cache into bot-scoped LLM clients (#60).
func (m *Manager) SetLLMReuse(store *llmreuse.Store) {
	m.llmReuse = store
}

// SetSubmitWorkGuard serializes retention eviction with apply/export publication (#60).
func (m *Manager) SetSubmitWorkGuard(g documents.UserWorkGuard) {
	m.submitWorkGuard = g
}

// TryBeginPrepare registers an in-process document-preparation for user+job and reports
// whether the caller acquired exclusive ownership. It returns false when another prepare
// is already running in THIS process, which prevents overlapping browser sessions even
// after the DB stale-reclaim window elapses — wall-clock staleness alone is insufficient
// because a hung-but-alive run must not be run concurrently. A crashed run leaves no
// in-process entry (the map is empty after restart), so the DB stale-reclaim still recovers it.
// The caller MUST call EndPrepare with the same prepID when the prepare finishes.
func (m *Manager) TryBeginPrepare(userID, jobID, prepID string) bool {
	_, loaded := m.activePrepares.LoadOrStore(userID+"\x00"+jobID, prepID)
	return !loaded
}

// EndPrepare releases the in-process prepare ownership claimed by TryBeginPrepare. It deletes
// the entry only when prepID still matches, so a late call from a superseded run cannot
// release a newer run's ownership.
func (m *Manager) EndPrepare(userID, jobID, prepID string) {
	key := userID + "\x00" + jobID
	if cur, ok := m.activePrepares.Load(key); ok && cur == prepID {
		m.activePrepares.Delete(key)
	}
}

// SetDocuments wires the versioned document service into bot apply sessions (#59).
func (m *Manager) SetDocuments(svc *documents.Service) {
	m.documents = svc
}

// SetLLMQuota attaches quota checks to bot-side LLM clients.
func (m *Manager) SetLLMQuota(g quota.LLMGuard) {
	m.llmQuota = g
}

// SetRunLogSink wires the log persistence sink into the manager.
func (m *Manager) SetRunLogSink(sink *RunLogSink) {
	m.runLogSink = sink
}

// SetLLMBilling wires task policy resolution and synchronous usage ledger for bot LLM clients.
func (m *Manager) SetLLMBilling(store *llmpolicy.Store, catalog *pricing.Catalog, ledger *usage.Ledger) {
	m.llmPolicy = store
	m.llmCatalog = catalog
	m.usageLedger = ledger
}

// SetUserTypeChecker wires a lookup that reports whether a user is admin or tester,
// used to decide whether their personal LLM API key is eligible during automation.
func (m *Manager) SetUserTypeChecker(fn func(userID string) (isAdmin, isTester bool)) {
	m.userTypeChecker = fn
}

// SetBrowserMeter wires browser automation billing into the bot manager.
// resource.Service satisfies MeterService and should be passed directly.
func (m *Manager) SetBrowserMeter(svc MeterService) {
	m.browserMeterSvc = svc
}

func NewManager(
	ctx context.Context,
	db *sql.DB,
	cfgStore ConfigReader,
	secrets SecretsReader,
	sessions *browser.SessionStore,
	tailor ResumeTailor,
	scorer JobScorer,
	halal JobHalalChecker,
	renderer ResumeRenderer,
	marketDir string,
) *Manager {
	return &Manager{
		ctx:              ctx,
		db:               db,
		cfgStore:         cfgStore,
		secrets:          secrets,
		sessions:         sessions,
		tailor:           tailor,
		scorer:           scorer,
		halal:            halal,
		renderer:         renderer,
		marketDir:        marketDir,
		bots:             make(map[string]*botEntry),
		seekBrowsers:     make(map[string]*rod.Browser),
		linkedInBrowsers: make(map[string]*rod.Browser),
		applyInProgress:  make(map[string]bool),
		formLearning:     &FormLearningCoordinator{},
	}
}

func (m *Manager) entry(userID string) *botEntry {
	if e, ok := m.bots[userID]; ok {
		return e
	}
	e := &botEntry{status: domain.BotStatus{State: domain.BotStateIdle}}
	m.bots[userID] = e
	return e
}

// acquireRun atomically reserves or inherits the active run registration for userID.
// Must be called without m.mu held.
//
// If a run is already active (entry.runID != ""), its reference count is incremented
// and that run ID is returned — the caller MUST defer releaseRun.
// INVARIANT: because acquireRun holds m.mu throughout Register, a caller that sees
// entry.runID != "" is guaranteed that registration has already completed successfully.
// There is no "registering-in-progress" window that a second caller could observe.
//
// If no run is active and a sink is configured, m.mu is held through Register so that
// a concurrent caller that sees the new runID is guaranteed it is already registered.
// Registration failure rolls back the reservation under the same lock. The caller MUST
// defer releaseRun.
//
// If no run is active and no sink is configured, returns (proposedID, noop, nil).
// The returned cleanup func is always safe to defer.
func (m *Manager) acquireRun(ctx context.Context, userID, proposedID string) (runID string, cleanup func(), err error) {
	return m.acquireStream(ctx, userID, proposedID, false)
}

func (m *Manager) acquireStream(ctx context.Context, userID, proposedID string, apply bool) (string, func(), error) {
	m.mu.Lock()
	e := m.entry(userID)
	if e.runID != "" {
		e.runRefs++
		e.applyRef = e.applyRef || apply
		inherited := e.runID
		m.mu.Unlock()
		return inherited, func() { m.releaseRun(userID, inherited, apply) }, nil
	}
	if m.runLogSink == nil {
		m.mu.Unlock()
		return proposedID, func() {}, nil
	}
	// Reserve the slot and call Register while still holding m.mu. This mirrors
	// Start()'s pattern and establishes the invariant above: the lock is only
	// released after a definitive success or failure, so no concurrent caller can
	// ever see a runID that is mid-registration.
	e.runID = proposedID
	e.runRefs = 1
	e.status.AutomationRunID = proposedID

	if regErr := m.runLogSink.Register(ctx, userID, proposedID); regErr != nil {
		e.runID = ""
		e.runRefs = 0
		e.status.AutomationRunID = ""
		m.mu.Unlock()
		return "", func() {}, regErr
	}
	e.applyRef = apply
	m.mu.Unlock()
	return proposedID, func() { m.releaseRun(userID, proposedID, apply) }, nil
}

// releaseRun decrements the reference count for userID's active run.
// When the count reaches zero, it clears the run slot and calls Unregister.
// Safe to call even if runID no longer matches the active run (no-op in that case).
func (m *Manager) releaseRun(userID, runID string, apply bool) {
	m.mu.Lock()
	e := m.entry(userID)
	if e.runID != runID {
		m.mu.Unlock()
		return
	}
	if apply {
		e.applyRef = false
	}
	e.runRefs--
	unregister := e.runRefs <= 0
	if unregister {
		e.runID = ""
		e.runRefs = 0
		if e.status.AutomationRunID == runID {
			e.status.AutomationRunID = ""
		}
	}
	m.mu.Unlock()
	if unregister && m.runLogSink != nil {
		m.runLogSink.Unregister(userID, runID)
	}
}

// Start builds the bot config from DB and launches the loop for userID.
func (m *Manager) Start(ctx context.Context, userID string, platform domain.Platform) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	e := m.entry(userID)
	// Only an AI Apply stream may be joined. A stopping bot retains its
	// reference until its goroutine exits, even after Stop changes status.
	joinApply := e.applyRef && e.runRefs == 1
	if e.status.State == domain.BotStateRunning || (e.runID != "" && !joinApply) {
		return errors.New("bot is already running")
	}

	cfg, err := m.buildConfig(userID, platform)
	if err != nil {
		return err
	}
	runID := cfg.AutomationRunID

	if joinApply {
		runID = e.runID
		cfg.AutomationRunID = runID
		e.runRefs++
	} else {
		// Reserve the run slot under the manager lock before any external operations.
		e.runID = runID
		e.runRefs = 1
		e.status.AutomationRunID = runID

		// Register the log sink while the lock prevents concurrent starts.
		if m.runLogSink != nil {
			if regErr := m.runLogSink.Register(ctx, userID, runID); regErr != nil {
				// Registration failed — release the reservation and clear status.
				e.runID = ""
				e.runRefs = 0
				e.status.AutomationRunID = ""
				return fmt.Errorf("register run log sink: %w", regErr)
			}
		}
	}
	cfg.applications = &m.applications
	// Build a run-scoped logger with user_id, automation_run_id, and per-line log_id.
	runLogger := log.Logger.
		With().Str("user_id", userID).Str("automation_run_id", runID).Logger().
		Hook(logIDHook{})
	cfg.Logger = &runLogger

	botCtx, cancel := context.WithCancel(m.ctx)
	e.cancel = cancel
	e.bot = New(*cfg)
	now := time.Now()
	location := ""
	if targets := cfg.Preferences.EffectiveSearchTargets(); len(targets) > 0 {
		location = targets[0].Location
	}

	runLogger.Info().
		Str("event", "run_start").
		Str("schema_version", "1").
		Str("platform", string(platform)).
		Msg("run started")
	e.status = domain.BotStatus{
		State:           domain.BotStateRunning,
		AutomationRunID: runID,
		Platform:        platform,
		Location:        location,
		StartedAt:       &now,
		DailyLimit:      cfg.Settings.HumanBehavior.DailyApplicationLimit,
	}

	capturedRunID := runID
	go func() {
		if m.quotaSessions != nil {
			m.quotaSessions.BeginSubscriberSession(userID)
			defer m.quotaSessions.EndSubscriberSession(userID)
		}
		_ = e.bot.Start(botCtx)
		cancel()
		m.mu.Lock()
		fin := time.Now()
		// Update State/FinishedAt if this goroutine's run is still the active one.
		// Do NOT clear runID or AutomationRunID here — releaseRun handles that
		// once all operations sharing this run (e.g., concurrent approvals) finish.
		if e.status.AutomationRunID == capturedRunID {
			e.status.State = e.bot.State()
			e.status.FinishedAt = &fin
		}
		m.mu.Unlock()
		runLogger.Info().
			Str("event", "run_end").
			Str("schema_version", "1").
			Str("platform", string(platform)).
			Str("outcome", string(e.bot.State())).
			Msg("run ended")
		m.releaseRun(userID, capturedRunID, false)
	}()

	return nil
}

// Stop signals the running bot to stop for userID.
func (m *Manager) Stop(userID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.bots[userID]
	if !ok {
		return
	}
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	if e.bot != nil {
		e.bot.Stop()
	}
	fin := time.Now()
	e.status.State = domain.BotStateStopped
	e.status.FinishedAt = &fin
}

// Pause suspends the bot at the next job boundary for userID.
func (m *Manager) Pause(userID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.bots[userID]
	if !ok || e.bot == nil {
		return
	}
	e.bot.Pause()
	e.status.State = domain.BotStatePaused
}

// Resume unblocks a paused bot for userID.
func (m *Manager) Resume(userID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.bots[userID]
	if !ok || e.bot == nil {
		return
	}
	e.bot.Resume()
	e.status.State = domain.BotStateRunning
}

// Status returns the current bot status for userID.
func (m *Manager) Status(userID string) domain.BotStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entry(userID)
	if m.db != nil {
		var n int
		_ = m.db.QueryRowContext(m.ctx,
			"SELECT COUNT(*) FROM jobs_applied WHERE user_id = ? AND date(applied_at) = date('now')", userID,
		).Scan(&n)
		e.status.TodayCount = n
	}
	if e.status.State == domain.BotStateIdle && m.cfgStore != nil {
		gs := config.ResolveOperationalSettings(m.cfgStore, userID, false)
		e.status.DailyLimit = gs.HumanBehavior.DailyApplicationLimit
	}
	s := e.status
	if e.bot != nil {
		// Stop cancels immediately, but the run retains its slot until cleanup.
		s.Stopping = s.State == domain.BotStateStopped && e.runID != "" && !(e.applyRef && e.runRefs == 1)
		s.Keyword, s.Location = e.bot.SearchQuery()
		if e.bot.IsPaused() {
			s.State = domain.BotStatePaused
		}
	}
	return s
}

// SubmitNow immediately submits a job from the approved queue for userID.
func (m *Manager) SubmitNow(userID string, req SubmitRequest) {
	go func() {
		if err := m.runSubmit(m.ctx, userID, req); err != nil {
			log.Error().Err(err).Str("job_id", req.JobID).Str("user_id", userID).Msg("submitNow: background apply failed")
		}
	}()
}

// SubmitSync runs the apply flow synchronously and returns the outcome error.
// Used by the "Apply Anyway" path so the HTTP response reflects the real result.
func (m *Manager) SubmitSync(ctx context.Context, userID string, req SubmitRequest) error {
	return m.runSubmit(ctx, userID, req)
}

// runSubmit executes the full apply flow for a queued job and records the result.
// Called directly by SubmitSync and inside a goroutine by SubmitNow.
func (m *Manager) runSubmit(ctx context.Context, userID string, req SubmitRequest) error {
	if m.dryRun {
		return errDryRun
	}
	ac := newAttemptContext(userID, req.Platform, req.JobID, req.Link, req.Role, req.Company, "runSubmit", "")
	ac.Engine = pinnedEngine(m.cfgStore, userID, domain.Platform(req.Platform))
	beginAttempt(m.db, ac)
	if m.submitWorkGuard != nil {
		if err := m.submitWorkGuard.BeginWork(ctx, userID); err != nil {
			finishAttempt(m.db, ac, OutcomeFailed, "document_work_guard", "begin_work_failed", err.Error())
			return err
		}
		defer m.submitWorkGuard.EndWork(userID)
	}
	b, gs, err := m.setupBot(userID, domain.Platform(req.Platform), "")
	if err != nil {
		log.Error().Err(err).Str("attempt_id", ac.AttemptID).Str("job_id", req.JobID).Str("role", req.Role).Msg("approve: setup bot")
		finishAttempt(m.db, ac, OutcomeFailed, "setup", "bot_setup_failed", err.Error())
		return err
	}
	release, err := b.reserveApplication(domain.Platform(req.Platform), req.Link, req.JobID)
	if err != nil {
		log.Warn().Err(err).Str("job_id", req.JobID).Msg("approve: application reservation denied")
		finishAttempt(m.db, ac, OutcomeBlocked, "intake", "application_busy", err.Error())
		return err
	}
	defer release()

	// Wire the run log sink. acquireRun atomically reserves or inherits the active run
	// registration, preventing a concurrent Start from wiping this operation's logs.
	// If a search run is active, this operation inherits its run ID so approval logs
	// appear in the same stream. The returned cleanup must always be deferred.
	acquiredRunID, cleanupRun, acquireErr := m.acquireRun(ctx, userID, b.cfg.AutomationRunID)
	if acquireErr != nil {
		finishAttempt(m.db, ac, OutcomeFailed, "setup", "sink_register_failed", acquireErr.Error())
		return fmt.Errorf("runSubmit: register run log sink: %w", acquireErr)
	}
	defer cleanupRun()
	if acquiredRunID != b.cfg.AutomationRunID {
		b.cfg.AutomationRunID = acquiredRunID
		m.alignReadRunMeter(b)
		b.log = log.Logger.With().
			Str("user_id", userID).Str("automation_run_id", acquiredRunID).Logger().
			Hook(logIDHook{})
	}
	ac.AutomationRunID = acquiredRunID

	// Reject immediately if this job has already been attempted twice.
	var attemptCount int
	_ = m.db.QueryRow(
		`SELECT COALESCE(attempt_count,0) FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`,
		req.JobID, userID,
	).Scan(&attemptCount)
	if attemptCount >= 2 {
		var earlyScore int
		var earlyReason string
		_ = m.db.QueryRow(
			`SELECT COALESCE(suitability_score,0), COALESCE(suitability_reasoning,'')
			 FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`,
			req.JobID, userID,
		).Scan(&earlyScore, &earlyReason)
		earlyLabel := "easy apply"
		if req.Platform == "seek" {
			earlyLabel = "quick apply"
		}
		log.Warn().
			Str("attempt_id", ac.AttemptID).
			Str("job_id", req.JobID).
			Str("url", req.Link).
			Str("platform", req.Platform).
			Str("company", req.Company).
			Str("role", req.Role).
			Int("attempt_count", attemptCount).
			Msgf("approve: %s attempted %d times and could not complete — moving to Cannot Apply", earlyLabel, attemptCount)
		_, _ = m.db.Exec(
			`INSERT OR IGNORE INTO jobs_skipped(id,user_id,platform,company,role,location,link,skip_reason,suitability_score,suitability_reasoning,viewed_at)
			 VALUES(?,?,?,?,?,?,?,?,?,?,datetime('now'))`,
			req.JobID, userID, req.Platform, req.Company, req.Role, req.Location, req.Link,
			earlyLabel+": application attempted twice, could not complete", earlyScore, earlyReason,
		)
		_, _ = m.db.Exec(`DELETE FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`, req.JobID, userID)
		finishAttempt(m.db, ac, OutcomeFailed, "attempt_guard", "max_attempts_exceeded", fmt.Sprintf("attempted %d times", attemptCount))
		return fmt.Errorf("application has already been attempted twice — it has been moved to Cannot Apply")
	}

	submitCtx := m.ctx
	if submitCtx == nil {
		submitCtx = ctx
	}
	if b.cfg.BrowserMeter != nil {
		defer b.cfg.BrowserMeter.Stop()
		meterErr := preflightReadMeter(submitCtx, b.cfg.BrowserMeter)
		if meterErr != nil {
			finishAttempt(m.db, ac, OutcomeBlocked, "billing", "quota_exceeded", meterErr.Error())
			return meterErr
		}
	}
	// Seek: reuse a persistent browser per user so auth0 session state (including
	// the post-PKCE cookies from each Quick Apply) is preserved naturally between
	// consecutive approvals — no token-rotation issues.
	// LinkedIn (and remote-debug mode): new browser per job, same as before.
	var br *rod.Browser
	var jobPage *rod.Page
	ownsBr := false
	if req.Platform == "seek" && gs.Browser.RemoteDebugPort == 0 {
		seekBr, brErr := m.getSeekBrowser(userID, gs, submitCtx)
		if brErr != nil {
			log.Error().Err(brErr).Str("attempt_id", ac.AttemptID).Str("job_id", req.JobID).Str("url", redactURL(req.Link)).Str("role", req.Role).Msg("approve: seek browser")
			finishAttempt(m.db, ac, classifyApplyOutcome(brErr), "browser", "seek_browser_error", brErr.Error())
			return brErr
		}
		p, pageErr := seekBr.Context(submitCtx).Page(proto.TargetCreateTarget{URL: req.Link})
		if pageErr != nil {
			m.InvalidateSeekBrowser(userID)
			log.Error().Str("error", sanitizeErr(pageErr)).Str("attempt_id", ac.AttemptID).Str("job_id", req.JobID).Str("url", redactURL(req.Link)).Str("role", req.Role).Msg("approve: open seek job tab")
			finishAttempt(m.db, ac, classifyApplyOutcome(pageErr), "open_page", "browser_error", pageErr.Error())
			return pageErr
		}
		br, jobPage = seekBr, p
	} else {
		newBr, newPage, launchErr := b.launchBrowser(submitCtx)
		if launchErr != nil {
			log.Error().Err(launchErr).Str("attempt_id", ac.AttemptID).Str("job_id", req.JobID).Str("url", redactURL(req.Link)).Str("role", req.Role).Msg("approve: launch browser")
			finishAttempt(m.db, ac, classifyApplyOutcome(launchErr), "browser", "launch_failed", launchErr.Error())
			return launchErr
		}
		if gs.Browser.RemoteDebugPort == 0 {
			ownsBr = true
		}
		if navErr := newPage.Context(submitCtx).Navigate(req.Link); navErr != nil {
			log.Error().Str("error", sanitizeErr(navErr)).Str("attempt_id", ac.AttemptID).Str("job_id", req.JobID).Str("url", redactURL(req.Link)).Str("role", req.Role).Msg("approve: navigate to job")
			_ = newPage.Close()
			if ownsBr {
				_ = newBr.Close()
			}
			finishAttempt(m.db, ac, classifyApplyOutcome(navErr), "navigate", "navigate_failed", navErr.Error())
			return navErr
		}
		br, jobPage = newBr, newPage
	}
	defer func() { _ = jobPage.Context(context.WithoutCancel(submitCtx)).Timeout(3 * time.Second).Close() }()
	if ownsBr {
		defer func() { _ = br.Close() }()
	}
	submitCtx, err = activateReadMeter(submitCtx, b.cfg.BrowserMeter, req.JobID)
	if err != nil {
		finishAttempt(m.db, ac, OutcomeBlocked, "billing", "quota_exceeded", err.Error())
		return err
	}
	jobPage = jobPage.Context(submitCtx)

	var score int
	var halalVerdict string
	if err := m.db.QueryRow(
		`SELECT COALESCE(suitability_score,0), COALESCE(halal_verdict,'') FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`,
		req.JobID, userID,
	).Scan(&score, &halalVerdict); err != nil {
		log.Warn().Err(err).Str("job_id", req.JobID).Msg("runSubmit: failed to fetch score from pending review")
	}

	if req.Platform == "seek" {
		_ = jobPage.Timeout(30 * time.Second).WaitLoad()
		_ = jobPage.Timeout(5 * time.Second).WaitStable(500 * time.Millisecond)
	}
	managerLazy, readErr := managerLazyWithReadError(b, submitCtx, req, jobPage)
	if readErr != nil {
		m.persistSubmissionReadHold(submitCtx, userID, req, readErr)
		finishAttempt(m.db, ac, OutcomeBlocked, "extraction", string(jobpage.ErrorCode(readErr)), readErr.Error())
		return readErr
	}
	managerLazy.attemptID = ac.AttemptID

	// Extract location from the job page; fall back to the value stored in pending_review.
	location := extractJobLocation(jobPage, domain.Platform(req.Platform))
	if location == "" {
		location = req.Location
	}

	var applyErr error
	// Kill-switch guard: re-read engine mode before entering the apply path.
	// In Legacy mode this is a no-op; it aborts non-legacy paths if the admin
	// reverted the mode while this attempt was in-flight.
	if ksErr := killSwitchCheck(m.cfgStore, ac); ksErr != nil {
		finishAttempt(m.db, ac, OutcomeCancelled, "engine_switch", "kill_switch_reverted", ksErr.Error())
		return ksErr
	}
	applyErr = b.applyAttempt(submitCtx, jobPage, managerLazy, ac)
	if applyErr != nil {
		if errors.Is(applyErr, errLinkedInSubmissionUnknown) && domain.Platform(req.Platform) == domain.PlatformLinkedIn {
			if linkedInSubmitReconciled(jobPage, req.Link, req.Company, req.Role) {
				log.Info().Str("attempt_id", ac.AttemptID).Str("job_id", req.JobID).Str("url", redactURL(req.Link)).
					Msg("approve: submission confirmed on job page after reconcile")
				applyErr = nil
			}
		}
	}
	if applyErr != nil {
		if linkedInNeedsReview(applyErr) {
			b.preserveLinkedInReview(ctx, managerLazy.job, score, req.SuitabilityReasoning, applyErr)
			_, _ = m.db.Exec(`DELETE FROM jobs_approved_queue WHERE job_id=? AND user_id=?`, req.JobID, userID)
			outcome, stage, code := linkedInReviewOutcome(applyErr)
			finishAttempt(m.db, ac, outcome, stage, code, applyErr.Error())
			return applyErr
		}
		if errors.Is(applyErr, errAlreadyApplied) {
			log.Info().Str("attempt_id", ac.AttemptID).Str("job_id", req.JobID).Str("url", redactURL(req.Link)).Str("company", req.Company).Str("role", req.Role).Msg("approve: already applied, recording ✓")
			// fall through to success path so queues are cleaned up; finishAttempt below uses OutcomeAlreadyApplied
		} else if errors.Is(applyErr, quota.ErrExceeded) {
			// Quota exhausted mid-run: preserve pending_review state for retry after top-up.
			// Do NOT increment attempt_count or insert into jobs_skipped.
			log.Warn().Err(applyErr).Str("attempt_id", ac.AttemptID).Str("job_id", req.JobID).Str("company", req.Company).Str("role", req.Role).Msg("approve: browser quota exceeded mid-run — job preserved in pending review")
			finishAttempt(m.db, ac, OutcomeBlocked, "billing", "quota_exceeded", applyErr.Error())
			return applyErr
		} else {
			applyLabel := "easy apply"
			if req.Platform == "seek" {
				applyLabel = "quick apply"
			}
			fullReason := applyLabel + ": " + applyErr.Error()
			log.Error().Str("error", sanitizeErr(applyErr)).Str("attempt_id", ac.AttemptID).Str("job_id", req.JobID).Str("url", redactURL(req.Link)).Str("company", req.Company).Str("role", req.Role).Msgf("approve: %s failed", applyLabel)
			if skipReasonBelongsInTopMatches(fullReason) {
				genResume, genCover := managerLazy.peek()
				savedResume := genResume
				if savedResume == "" {
					savedResume = req.ResumePath
				}
				savedCover := genCover
				if savedCover == "" {
					savedCover = req.CoverPath
				}
				packJSON := managerLazy.packJSONForPersist()
				if packJSON == "" {
					packJSON = req.DocumentRefsJSON
				}
				if packJSON == "" {
					packJSON = documents.WriteApplicationPackJSON(documents.PackFromPrepared(
						"", documents.ResolvedDocument{}, documents.ResolvedDocument{}, savedResume, savedCover,
					))
				}
				_, _ = m.db.Exec(
					// INSERT OR IGNORE preserves the existing row (and its attempt_count).
					// INSERT OR REPLACE would delete then re-insert, resetting attempt_count to 0.
					`INSERT OR IGNORE INTO jobs_pending_review
					 (job_id,user_id,company,role,location,platform,link,resume_path,cover_letter_path,
					  resume_content_version_id,cover_letter_content_version_id,document_refs_json,
					  suitability_score,suitability_reasoning,easy_apply,created_at)
					 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,datetime('now'))`,
					req.JobID, userID, req.Company, req.Role, location, req.Platform, req.Link,
					savedResume, savedCover, managerLazy.resumeVersionID, managerLazy.coverVersionID, packJSON,
					score, req.SuitabilityReasoning,
				)
				_, _ = m.db.Exec(
					`UPDATE jobs_pending_review
					 SET resume_path = CASE WHEN ? != '' THEN ? ELSE resume_path END,
					     cover_letter_path = CASE WHEN ? != '' THEN ? ELSE cover_letter_path END,
					     resume_content_version_id = CASE WHEN ? != '' THEN ? ELSE resume_content_version_id END,
					     cover_letter_content_version_id = CASE WHEN ? != '' THEN ? ELSE cover_letter_content_version_id END,
					     document_refs_json = CASE WHEN ? != '' THEN ? ELSE document_refs_json END,
					     attempt_count = attempt_count + 1
					 WHERE job_id = ? AND user_id = ?`,
					savedResume, savedResume, savedCover, savedCover,
					managerLazy.resumeVersionID, managerLazy.resumeVersionID,
					managerLazy.coverVersionID, managerLazy.coverVersionID,
					packJSON, packJSON,
					req.JobID, userID,
				)
				finishAttempt(m.db, ac, OutcomeBlocked, "apply", "not_automatable", fullReason)
				return fmt.Errorf("%s not automatable: %w", applyLabel, applyErr)
			}
			if _, err := m.db.Exec(
				`INSERT OR IGNORE INTO jobs_skipped(id,user_id,platform,company,role,location,link,skip_reason,suitability_score,suitability_reasoning,viewed_at)
				 VALUES(?,?,?,?,?,?,?,?,?,?,datetime('now'))`,
				req.JobID, userID, req.Platform, req.Company, req.Role, location, req.Link, applyLabel+": "+applyErr.Error(), score, req.SuitabilityReasoning,
			); err != nil {
				log.Error().Err(err).Str("job_id", req.JobID).Msg("runSubmit: failed to record skipped job")
			}
			// Persist any generated doc paths and increment attempt count so the
			// next re-approval reuses the docs instead of re-running the LLM.
			genResume, genCover := managerLazy.peek()
			savedResume := genResume
			if savedResume == "" {
				savedResume = req.ResumePath
			}
			savedCover := genCover
			if savedCover == "" {
				savedCover = req.CoverPath
			}
			packJSON := managerLazy.packJSONForPersist()
			if packJSON == "" {
				packJSON = req.DocumentRefsJSON
			}
			if packJSON == "" {
				packJSON = documents.WriteApplicationPackJSON(documents.PackFromPrepared(
					"", documents.ResolvedDocument{}, documents.ResolvedDocument{}, savedResume, savedCover,
				))
			}
			_, _ = m.db.Exec(
				`UPDATE jobs_pending_review
				 SET attempt_count = attempt_count + CASE WHEN ? THEN 0 ELSE 1 END,
				     resume_path = CASE WHEN ? != '' THEN ? ELSE resume_path END,
				     cover_letter_path = CASE WHEN ? != '' THEN ? ELSE cover_letter_path END,
				     resume_content_version_id = CASE WHEN ? != '' THEN ? ELSE resume_content_version_id END,
				     cover_letter_content_version_id = CASE WHEN ? != '' THEN ? ELSE cover_letter_content_version_id END,
				     document_refs_json = CASE WHEN ? != '' THEN ? ELSE document_refs_json END
				 WHERE job_id = ? AND user_id = ?`,
				isCandidateDeferral(applyErr), savedResume, savedResume, savedCover, savedCover,
				managerLazy.resumeVersionID, managerLazy.resumeVersionID,
				managerLazy.coverVersionID, managerLazy.coverVersionID,
				packJSON, packJSON,
				req.JobID, userID,
			)
			if isSeekSubmitUnconfirmedError(applyErr) {
				finishAttempt(m.db, ac, OutcomeSubmissionUnknown, "confirmation", "seek_submit_unconfirmed", applyErr.Error())
			} else {
				finishAttempt(m.db, ac, classifyApplyOutcome(applyErr), "apply", "apply_error", applyErr.Error())
			}
			return applyErr
		}
	}

	// Post-apply identity check for LinkedIn — fail-closed before recording as applied.
	// An unreadable or non-job-view URL after submission is treated as submission-unknown
	// rather than a confirmed apply. Leaves jobs_pending_review intact so the user can
	// reconcile the submission manually (the application may have gone through on a different job).
	if domain.Platform(req.Platform) == domain.PlatformLinkedIn {
		if err := verifyLinkedInCompletion(jobPage, req.Link, req.Company, req.Role); err != nil {
			log.Error().Err(err).
				Str("attempt_id", ac.AttemptID).
				Str("job_id", req.JobID).
				Str("url", req.Link).
				Str("company", req.Company).
				Str("role", req.Role).
				Msg("approve: post-apply identity check failed — preserving job for reconciliation")
			b.recordListingFailure(ctx, domain.PlatformLinkedIn, linkedInJob{ID: req.JobID, URL: req.Link, Title: req.Role, Company: req.Company}, score, "", []byte(halalVerdict), fmt.Errorf("%w: %v", errLinkedInSubmissionUnknown, err))
			_, _ = m.db.Exec(`DELETE FROM jobs_approved_queue WHERE job_id = ? AND user_id = ?`, req.JobID, userID)
			finishAttempt(m.db, ac, OutcomeSubmissionUnknown, "submitted", "job_identity_drift", err.Error())
			return fmt.Errorf("approve: post-apply identity verification failed: %w", err)
		}
	}

	resumePath, coverPath := managerLazy.peek()
	packJSON := managerLazy.refsJSON
	if packJSON == "" {
		packJSON = documents.WriteApplicationPackJSON(managerLazy.pack)
	}
	if _, err := m.db.Exec(
		`INSERT OR IGNORE INTO jobs_applied(id,user_id,platform,company,role,location,link,resume_path,cover_letter_path,resume_content_version_id,cover_letter_content_version_id,document_refs_json,suitability_score,halal_verdict,applied_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		req.JobID, userID, req.Platform, req.Company, req.Role, location, req.Link, resumePath, coverPath,
		managerLazy.resumeVersionID, managerLazy.coverVersionID, packJSON,
		score, halalVerdict, time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		log.Error().Err(err).Str("job_id", req.JobID).Msg("runSubmit: failed to record applied job")
	}
	if _, err := m.db.Exec(`DELETE FROM jobs_pending_review WHERE user_id = ? AND link = ?`, userID, req.Link); err != nil {
		log.Error().Err(err).Str("job_id", req.JobID).Msg("runSubmit: failed to delete from pending review")
	}
	if _, err := m.db.Exec(`DELETE FROM jobs_approved_queue WHERE job_id = ? AND user_id = ?`, req.JobID, userID); err != nil {
		log.Error().Err(err).Str("job_id", req.JobID).Msg("runSubmit: failed to delete from approved queue")
	}
	log.Info().Str("attempt_id", ac.AttemptID).Str("company", req.Company).Str("role", req.Role).Str("job_id", req.JobID).Str("url", redactURL(req.Link)).Msg("approve: submitted ✓")
	finalOutcome := OutcomeSubmittedConfirmed
	if errors.Is(applyErr, errAlreadyApplied) {
		finalOutcome = OutcomeAlreadyApplied
	}
	finishAttempt(m.db, ac, finalOutcome, "submitted", "", "")
	if m.retention != nil {
		m.retention.AfterSuccessfulSubmit(m.ctx, userID)
	}
	return nil
}

// checkLiveBrowser returns the browser for userID from store if it still responds to
// br.Pages(). If the browser is dead, it is removed from the map and nil is returned.
// Caller must hold m.browserMu.
func (m *Manager) checkLiveBrowser(store map[string]*rod.Browser, userID string, ctx context.Context) *rod.Browser {
	br, ok := store[userID]
	if !ok {
		return nil
	}
	if _, err := br.Context(ctx).Pages(); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		delete(store, userID)
		return nil
	}
	return br
}

// Cached application browsers outlive search runs. Never launch them with
// the search browser's profile (a Chrome singleton lock retry can kill it).
func applicationProfile(userID, platform, configured string) string {
	if configured != "" {
		return filepath.Clean(configured) + "-applications-" + userID + "-" + platform
	}
	return browser.ProfileDir(userID, platform+"-applications", "")
}

// getSeekBrowser returns the persistent Seek browser for userID, creating it if needed.
// The browser is kept alive across consecutive SubmitNow calls so auth0 session state
// (including post-PKCE cookies) is preserved naturally — no token rotation issues.
func (m *Manager) getSeekBrowser(userID string, gs domain.GeneralSettings, contexts ...context.Context) (*rod.Browser, error) {
	ctx := m.browserContext(contexts)
	if err := m.lockBrowserContext(ctx); err != nil {
		return nil, err
	}
	defer m.browserMu.Unlock()

	if br := m.checkLiveBrowser(m.seekBrowsers, userID, ctx); br != nil {
		return br, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	log.Info().Str("user_id", userID).Msg("seek: persistent browser was dead or missing, recreating")

	session, err := m.sessions.LoadState(userID, "seek")
	if err != nil {
		return nil, fmt.Errorf("load saved Seek session; reconnect via Settings → Connect: %w", err)
	}

	dir := applicationProfile(userID, "seek", gs.Browser.ChromeProfilePath)
	if readOnlyBrowserRequest(ctx) && (browser.ProfileInUse(dir) || browser.ProfileInUse(browser.ProfileDir(userID, "seek", gs.Browser.ChromeProfilePath))) {
		return nil, errors.New("jobsite browser profile is already active; retry the read after current work finishes")
	}
	browser.PrepareChromeProfileDir(dir)
	l := browser.NewLauncher().Context(ctx).Headless(!gs.Browser.ShowBrowser).UserDataDir(dir)
	wsURL, launchErr := l.Launch()
	if launchErr != nil && strings.Contains(launchErr.Error(), "SingletonLock") {
		if readOnlyBrowserRequest(ctx) {
			return nil, fmt.Errorf("jobsite browser profile became active during the read: %w", launchErr)
		}
		log.Warn().Err(launchErr).Str("dir", dir).Msg("seek: profile locked, force-unlocking and retrying")
		if old := m.seekBrowsers[userID]; old != nil {
			_ = old.Close()
			delete(m.seekBrowsers, userID)
		}
		browser.ForceUnlockChromeProfile(dir)
		wsURL, launchErr = browser.NewLauncher().Context(ctx).Headless(!gs.Browser.ShowBrowser).UserDataDir(dir).Launch()
	}
	if launchErr != nil {
		return nil, errors.New("launch chrome: " + launchErr.Error())
	}
	br := rod.New().ControlURL(wsURL)
	if connErr := br.Connect(); connErr != nil {
		return nil, errors.New("connect chrome: " + connErr.Error())
	}

	warmPage, pageErr := br.Context(ctx).Page(proto.TargetCreateTarget{URL: "about:blank"})
	if pageErr != nil {
		_ = br.Close()
		return nil, errors.New("open warm-up page: " + pageErr.Error())
	}
	if len(session.Cookies) > 0 {
		if err := warmPage.SetCookies(browser.ToCookieParams(session.Cookies)); err != nil {
			_ = br.Close()
			return nil, fmt.Errorf("restore Seek cookies: %w", err)
		}
	}
	removeStorage, storageErr := browser.RestoreSessionStorage(warmPage, "seek", session)
	if storageErr != nil {
		_ = br.Close()
		return nil, fmt.Errorf("restore Seek authentication storage: %w", storageErr)
	}
	if navErr := warmPage.Navigate("https://au.seek.com/jobs"); navErr != nil {
		_ = br.Close()
		return nil, errors.New("seek warm-up navigate: " + navErr.Error())
	}
	_ = warmPage.Timeout(30 * time.Second).WaitLoad()
	_ = warmPage.Timeout(5 * time.Second).WaitStable(2 * time.Second)
	if err := removeStorage(); err != nil {
		_ = br.Close()
		return nil, fmt.Errorf("finish Seek authentication storage restore: %w", err)
	}
	if err := browser.RecoverSeekBrowserUpgrade(warmPage, "https://au.seek.com/jobs"); err != nil {
		_ = br.Close()
		return nil, err
	}

	// Recover with stored credentials when warm-up lands logged out.
	if state, _ := browser.PageLoginState(warmPage, "seek"); state == browser.LoginStateNo {
		tmpBot, _, setupErr := m.setupBot(userID, domain.PlatformSeek, "")
		if setupErr != nil {
			_ = br.Close()
			return nil, setupErr
		}
		if recoverErr := tmpBot.seekEnsureLoggedIn(warmPage); recoverErr != nil {
			_ = br.Close()
			return nil, fmt.Errorf("Seek session could not be restored. Reconnect Seek in Settings → Connect and save the session again: %w", recoverErr)
		}
	}

	// Persist warm-up rotated tokens so the next server restart loads a valid
	// (unconsumed) refresh token — getSeekBrowser rotates on navigate but unlike
	// launchBrowser it must save explicitly here.
	if err := ctx.Err(); err != nil {
		_ = br.Close()
		return nil, err
	}
	m.saveBrowserCookies(warmPage, userID, "seek")

	_ = warmPage.Close()

	m.seekBrowsers[userID] = br
	log.Info().Str("user_id", userID).Msg("seek: persistent browser initialized")
	return br, nil
}

// InvalidateSeekBrowser closes and removes the persistent Seek browser for userID.
// Should be called when the user's Seek session is deleted so the next approval
// starts fresh with the new session cookies.
func (m *Manager) InvalidateSeekBrowser(userID string) {
	m.browserMu.Lock()
	defer m.browserMu.Unlock()
	if br, ok := m.seekBrowsers[userID]; ok {
		_ = br.Close()
		delete(m.seekBrowsers, userID)
		log.Info().Str("user_id", userID).Msg("seek: persistent browser closed")
	}
}

// saveBrowserCookies marshals all cookies from page and persists them for userID/platform.
// Skips persistence when the page is not confirmed logged in, so a guest jar cannot
// overwrite a previously-valid session.
func (m *Manager) saveBrowserCookies(page *rod.Page, userID, platform string) {
	if m.sessions == nil {
		return
	}
	state, stateErr := browser.PageLoginState(page, platform)
	if !browser.ShouldPersistCookies(state, stateErr) {
		log.Warn().Str("user_id", userID).Str("platform", platform).Str("state", string(state)).
			Msg("session cookies not saved after warm-up — not confirmed logged in")
		return
	}
	warmCookies, err := proto.NetworkGetAllCookies{}.Call(page)
	if err != nil {
		return
	}
	fresh := make([]browser.Cookie, 0, len(warmCookies.Cookies))
	for _, c := range warmCookies.Cookies {
		fresh = append(fresh, browser.Cookie{
			Name:     c.Name,
			Value:    c.Value,
			Domain:   string(c.Domain),
			Path:     c.Path,
			Expires:  float64(c.Expires),
			HTTPOnly: c.HTTPOnly,
			Secure:   bool(c.Secure),
			SameSite: string(c.SameSite),
		})
	}
	raw, marshalErr := browser.MarshalCookies(fresh)
	if marshalErr != nil {
		log.Warn().Err(marshalErr).Str("platform", platform).Msg("warm-up cookie marshal failed")
		return
	}
	if platform == "seek" {
		values, err := browser.CaptureLocalStorage(page, platform)
		if err != nil {
			log.Warn().Err(err).Msg("Seek authentication storage refresh failed")
			return
		}
		raw, err = json.Marshal(browser.SessionState{Cookies: fresh, LocalStorage: values})
		if err != nil {
			log.Warn().Err(err).Msg("Seek session marshal failed")
			return
		}
	}
	if saveErr := m.sessions.Save(userID, platform, "session", raw); saveErr != nil {
		log.Warn().Err(saveErr).Str("platform", platform).Msg("warm-up cookie save failed")
		return
	}
	log.Debug().Str("user_id", userID).Str("platform", platform).Msg("session cookies saved after warm-up")
}

// getLinkedInBrowser returns the persistent LinkedIn browser for userID, creating it if needed.
// Mirrors getSeekBrowser: cookies are loaded, a warm-up page is navigated to linkedin.com
// (so LinkedIn sets fresh session cookies), then the warm-up tab is closed and the browser
// is stored for reuse. Each AI Apply call opens a new tab in this browser.
func (m *Manager) getLinkedInBrowser(userID string, gs domain.GeneralSettings, contexts ...context.Context) (*rod.Browser, error) {
	ctx := m.browserContext(contexts)
	if err := m.lockBrowserContext(ctx); err != nil {
		return nil, err
	}
	defer m.browserMu.Unlock()

	if br := m.checkLiveBrowser(m.linkedInBrowsers, userID, ctx); br != nil {
		return br, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	log.Info().Str("user_id", userID).Msg("linkedin: persistent browser was dead or missing, recreating")

	cookies, err := m.sessions.Load(userID, "linkedin")
	if err != nil {
		return nil, errors.New("no saved LinkedIn session — log in via Settings → Secrets first")
	}

	dir := applicationProfile(userID, "linkedin", gs.Browser.ChromeProfilePath)
	if readOnlyBrowserRequest(ctx) && (browser.ProfileInUse(dir) || browser.ProfileInUse(browser.ProfileDir(userID, "linkedin", gs.Browser.ChromeProfilePath))) {
		return nil, errors.New("jobsite browser profile is already active; retry the read after current work finishes")
	}
	browser.PrepareChromeProfileDir(dir)
	l := browser.NewLauncher().Context(ctx).Headless(!gs.Browser.ShowBrowser).UserDataDir(dir)
	wsURL, launchErr := l.Launch()
	if launchErr != nil && strings.Contains(launchErr.Error(), "SingletonLock") {
		if readOnlyBrowserRequest(ctx) {
			return nil, fmt.Errorf("jobsite browser profile became active during the read: %w", launchErr)
		}
		log.Warn().Err(launchErr).Str("dir", dir).Msg("linkedin: profile locked, force-unlocking and retrying")
		if old := m.linkedInBrowsers[userID]; old != nil {
			_ = old.Close()
			delete(m.linkedInBrowsers, userID)
		}
		browser.ForceUnlockChromeProfile(dir)
		wsURL, launchErr = browser.NewLauncher().Context(ctx).Headless(!gs.Browser.ShowBrowser).UserDataDir(dir).Launch()
	}
	if launchErr != nil {
		return nil, errors.New("launch chrome: " + launchErr.Error())
	}
	br := rod.New().ControlURL(wsURL)
	if connErr := br.Connect(); connErr != nil {
		return nil, errors.New("connect chrome: " + connErr.Error())
	}

	warmPage, pageErr := br.Context(ctx).Page(proto.TargetCreateTarget{URL: "about:blank"})
	if pageErr != nil {
		_ = br.Close()
		return nil, errors.New("open warm-up page: " + pageErr.Error())
	}
	if len(cookies) > 0 {
		_ = warmPage.SetCookies(browser.ToCookieParams(cookies))
	}
	if navErr := warmPage.Navigate("https://www.linkedin.com"); navErr != nil {
		_ = br.Close()
		return nil, errors.New("linkedin warm-up: " + navErr.Error())
	}
	_ = warmPage.Timeout(30 * time.Second).WaitLoad()
	_ = warmPage.Timeout(8 * time.Second).WaitStable(2 * time.Second)

	if state, _ := browser.PageLoginState(warmPage, "linkedin"); state == browser.LoginStateNo {
		tmpBot, _, setupErr := m.setupBot(userID, domain.PlatformLinkedIn, "")
		if setupErr == nil && tmpBot.cfg.LinkedInEmail != "" {
			if recoverErr := tmpBot.linkedinEnsureLoggedIn(warmPage); recoverErr != nil {
				log.Warn().Err(recoverErr).Str("user_id", userID).Msg("linkedin: warm-up auto-login failed")
			}
		}
	}

	// Persist updated cookies so the next call starts with a fresh session.
	if err := ctx.Err(); err != nil {
		_ = br.Close()
		return nil, err
	}
	m.saveBrowserCookies(warmPage, userID, "linkedin")

	_ = warmPage.Close()
	m.linkedInBrowsers[userID] = br
	log.Info().Str("user_id", userID).Msg("linkedin: persistent browser initialized")
	return br, nil
}

// InvalidateLinkedInBrowser closes and removes the persistent LinkedIn browser for userID.
func (m *Manager) InvalidateLinkedInBrowser(userID string) {
	m.browserMu.Lock()
	defer m.browserMu.Unlock()
	if br, ok := m.linkedInBrowsers[userID]; ok {
		_ = br.Close()
		delete(m.linkedInBrowsers, userID)
		log.Info().Str("user_id", userID).Msg("linkedin: persistent browser closed")
	}
}

func (m *Manager) buildConfig(userID string, platform domain.Platform) (*Config, error) {
	allowLLMOverrides := false
	if m.userTypeChecker != nil {
		isAdmin, isTester := m.userTypeChecker(userID)
		allowLLMOverrides = isAdmin || isTester
	}
	gs := config.ResolveOperationalSettings(m.cfgStore, userID, allowLLMOverrides)
	// Single-pass: gs.LLM is updated in-place and the key is resolved consistently.
	apiKey, isPersonal, keyErr := config.ResolveEffectiveLLMKey(m.cfgStore, m.secrets, userID, allowLLMOverrides, &gs)
	if keyErr != nil {
		apiKey, isPersonal = "", false
	}
	if gs.HumanBehavior.DailyApplicationLimit == 0 {
		gs.HumanBehavior.DailyApplicationLimit = 40
	}

	var prefs domain.WorkPreferences
	if err := m.cfgStore.Get(userID, "work_preferences", &prefs); err != nil {
		log.Warn().Err(err).Str("user_id", userID).Msg("buildConfig: failed to load work preferences, using defaults")
	}
	prefs.Normalize()

	var profile domain.ResumeProfile
	if err := m.cfgStore.Get(userID, "resume_profile", &profile); err != nil {
		return nil, errors.New("no resume profile saved, add one at /api/settings/resume first")
	}

	resolved := platform
	if _, ok := runnerRegistry[resolved]; !ok {
		return nil, errors.New("unsupported platform: " + string(platform))
	}

	cookies, err := m.sessions.Load(userID, string(resolved))
	if err != nil {
		return nil, errors.New("no saved session for " + string(resolved) + ", log in via Settings → Secrets first")
	}

	runID := uuid.NewString()
	tailor, scorer, halal, tracker, formAnswerC, err := m.buildPerUserLLM(userID, gs, apiKey, isPersonal)
	if err != nil {
		return nil, err
	}

	config.EnsureDocumentPolicies(&gs)
	var browserMeter BrowserUsageMeter
	if m.browserMeterSvc != nil {
		inc, incErr := m.browserMeterSvc.BrowserIncrementDuration()
		if incErr != nil || inc <= 0 {
			inc = 30 * time.Second
		}
		browserMeter = NewLiveBrowserMeter(m.browserMeterSvc, userID, runID, inc, nil)
	}
	cfg := &Config{
		DryRun:      m.dryRun,
		Platform:    resolved,
		Settings:    gs,
		Preferences: prefs,
		PreferencesLoader: func() *domain.WorkPreferences {
			return m.loadCurrentWorkPreferences(userID)
		},
		Profile: &profile,
		ProfileLoader: func() *domain.ResumeProfile {
			var p domain.ResumeProfile
			if err := m.cfgStore.Get(userID, "resume_profile", &p); err != nil {
				return nil
			}
			return &p
		},
		Cookies:         cookies,
		Tailor:          tailor,
		Scorer:          scorer,
		HalalChecker:    halal,
		CoverLetterTone: gs.CoverLetterTone,
		Renderer:        m.renderer,
		DB:              m.db,
		UserID:          userID,
		AutomationRunID: runID,
		RequireReview:   gs.RequireReview,
		MarketDir:       m.marketDir,
		Documents:       m.documents,
		OnApplied: func() {
			if m.retention != nil {
				m.retention.AfterSuccessfulSubmit(m.ctx, userID)
			}
		},
		LLMTracker:   tracker,
		Sessions:     m.sessions,
		BrowserMeter: browserMeter,
		EngineMode:   pinnedEngine(m.cfgStore, userID, platform),
		EngineStore:  m.cfgStore,
	}
	m.configureApplyEngine(cfg, formAnswerC)
	cfg.JobPageReader, cfg.JobPageStore = m.pageReader, m.pageStore

	if platform == domain.PlatformSeek {
		if raw, err := m.secrets.Get(userID, "cred:seek"); err == nil {
			var cred struct {
				Email    string `json:"email"`
				Password string `json:"password"`
			}
			if json.Unmarshal([]byte(raw), &cred) == nil {
				cfg.SeekEmail = cred.Email
				cfg.SeekPassword = cred.Password
			}
		}
	}
	if platform == domain.PlatformLinkedIn {
		if raw, err := m.secrets.Get(userID, "cred:linkedin"); err == nil {
			var cred struct {
				Email    string `json:"email"`
				Password string `json:"password"`
			}
			if json.Unmarshal([]byte(raw), &cred) == nil {
				cfg.LinkedInEmail = cred.Email
				cfg.LinkedInPassword = cred.Password
			}
		}
	}

	return cfg, nil
}

// buildPerUserLLM constructs task-resolved LLM clients for one user session.
// Returns startup defaults when no API key is available.
// formAnswerC is the form_filling task client used to build LLMFormInterpreter in setupBot.
func (m *Manager) buildPerUserLLM(userID string, gs domain.GeneralSettings, apiKey string, isPersonal bool) (ResumeTailor, JobScorer, JobHalalChecker, *llm.UsageTracker, *llm.Client, error) {
	client := m.userLLMClient(userID, gs, apiKey, isPersonal)
	if client == nil {
		var halal JobHalalChecker
		if gs.HalalJobFilter {
			halal = m.halal
		}
		return m.tailor, m.scorer, halal, nil, nil, nil
	}
	tracker := &llm.UsageTracker{}
	client = client.WithTracker(tracker)
	tailorC, err := m.taskClient(client, gs, "tailoring")
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("tailoring task: %w", err)
	}
	coverC, err := m.taskClient(client, gs, "cover_letter")
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("cover_letter task: %w", err)
	}
	formAnswerC, err := m.taskClient(client, gs, "form_filling")
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("form_filling task: %w", err)
	}
	formVisionC, err := m.taskClient(client, gs, domain.TaskFormVision)
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("form_vision task: %w", err)
	}
	scoreC, err := m.taskClient(client, gs, "scoring")
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("scoring task: %w", err)
	}
	var halal JobHalalChecker
	if gs.HalalJobFilter {
		halalC, err := m.taskClient(client, gs, "halal")
		if err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("halal task: %w", err)
		}
		halal = resume.NewHalalChecker(halalC)
	}
	return resume.NewTailor(tailorC, coverC, formAnswerC, formVisionC), resume.NewScorer(scoreC), halal, tracker, formAnswerC, nil
}

// userLLMClient builds a ready LLM client from a pre-resolved API key and isPersonal flag.
// The key and flag must come from ResolveEffectiveLLMKey so that gs.LLM and the credential
// are guaranteed to be consistent (same UseProxy probe). Returns nil when apiKey is empty.
func (m *Manager) userLLMClient(userID string, gs domain.GeneralSettings, apiKey string, isPersonal bool) *llm.Client {
	if apiKey == "" {
		return nil
	}
	client := llm.New(gs.LLM, apiKey).WithUserID(userID).WithPersonalProvider(isPersonal)
	if m.usageLedger != nil {
		client = client.WithBilling(llm.BillingHooks{Ledger: m.usageLedger})
	}
	if m.llmQuota != nil {
		client = client.WithQuota(m.llmQuota, userID)
	}
	if m.llmReuse != nil {
		client = client.WithReuse(&llm.ReuseCoordinator{Store: m.llmReuse})
	}
	return client
}

func (m *Manager) taskClient(base *llm.Client, gs domain.GeneralSettings, task string) (*llm.Client, error) {
	var pol *domain.TaskModelPolicyRow
	if m.llmPolicy != nil {
		p, err := m.llmPolicy.ApprovedPolicy(task)
		if err != nil {
			return nil, err
		}
		pol = p
	}
	return llmpolicy.ApplyTask(base, gs.LLM, gs.LLM.TaskModels, pol, m.llmCatalog, task)
}

func (m *Manager) loadCurrentWorkPreferences(userID string) *domain.WorkPreferences {
	var preferences domain.WorkPreferences
	if err := m.cfgStore.Get(userID, "work_preferences", &preferences); err != nil {
		return nil
	}
	return &preferences
}

// setupBot loads user config and returns a ready Bot plus the resolved GeneralSettings.
// market overrides DefaultResumeMarket when non-empty (used by ApplyFromURL).
func (m *Manager) setupBot(userID string, platform domain.Platform, market string) (*Bot, domain.GeneralSettings, error) {
	allowLLMOverrides := false
	if m.userTypeChecker != nil {
		isAdmin, isTester := m.userTypeChecker(userID)
		allowLLMOverrides = isAdmin || isTester
	}
	gs := config.ResolveOperationalSettings(m.cfgStore, userID, allowLLMOverrides)
	// Single-pass: gs.LLM is updated in-place and the key is resolved consistently.
	apiKey, isPersonal, keyErr := config.ResolveEffectiveLLMKey(m.cfgStore, m.secrets, userID, allowLLMOverrides, &gs)
	if keyErr != nil {
		apiKey, isPersonal = "", false
	}
	if market != "" {
		gs.DefaultResumeMarket = market
	}

	var profile domain.ResumeProfile
	if err := m.cfgStore.Get(userID, "resume_profile", &profile); err != nil {
		return nil, gs, errors.New("no resume profile saved — add one at Settings first")
	}
	var preferences domain.WorkPreferences
	if current := m.loadCurrentWorkPreferences(userID); current != nil {
		preferences = *current
	}

	cookies, err := m.sessions.Load(userID, string(platform))
	if err != nil {
		if platform != domain.PlatformSeek {
			return nil, gs, fmt.Errorf("no saved %s session — log in via Settings → Secrets first", platform)
		}
		cookies = nil // Seek: getSeekBrowser handles session loading
	}

	runID := uuid.NewString()
	tailor, scorer, halal, tracker, formAnswerC, err := m.buildPerUserLLM(userID, gs, apiKey, isPersonal)
	if err != nil {
		return nil, gs, err
	}

	runLogger := log.Logger.
		With().Str("user_id", userID).Str("automation_run_id", runID).Logger().
		Hook(logIDHook{})

	cfg := Config{
		DryRun:          m.dryRun,
		Platform:        platform,
		Settings:        gs,
		Cookies:         cookies,
		DB:              m.db,
		UserID:          userID,
		AutomationRunID: runID,
		Tailor:          tailor,
		Scorer:          scorer,
		HalalChecker:    halal,
		Renderer:        m.renderer,
		Profile:         &profile,
		Preferences:     preferences,
		PreferencesLoader: func() *domain.WorkPreferences {
			return m.loadCurrentWorkPreferences(userID)
		},
		ProfileLoader: func() *domain.ResumeProfile {
			var latest domain.ResumeProfile
			if err := m.cfgStore.Get(userID, "resume_profile", &latest); err != nil {
				return nil
			}
			return &latest
		},
		MarketDir:    m.marketDir,
		LLMTracker:   tracker,
		Sessions:     m.sessions,
		Documents:    m.documents,
		Logger:       &runLogger,
		applications: &m.applications,
	}

	m.configureApplyEngine(&cfg, formAnswerC)
	cfg.JobPageReader, cfg.JobPageStore = m.pageReader, m.pageStore

	if m.browserMeterSvc != nil {
		inc, incErr := m.browserMeterSvc.BrowserIncrementDuration()
		if incErr != nil || inc <= 0 {
			inc = 30 * time.Second
		}
		cfg.BrowserMeter = NewLiveBrowserMeter(m.browserMeterSvc, userID, runID, inc, nil)
	}
	if platform == domain.PlatformSeek {
		if raw, err := m.secrets.Get(userID, "cred:seek"); err == nil {
			var cred struct{ Email, Password string }
			if json.Unmarshal([]byte(raw), &cred) == nil {
				cfg.SeekEmail = cred.Email
				cfg.SeekPassword = cred.Password
			}
		}
	}
	if platform == domain.PlatformLinkedIn {
		if raw, err := m.secrets.Get(userID, "cred:linkedin"); err == nil {
			var cred struct{ Email, Password string }
			if json.Unmarshal([]byte(raw), &cred) == nil {
				cfg.LinkedInEmail = cred.Email
				cfg.LinkedInPassword = cred.Password
			}
		}
	}
	return New(cfg), gs, nil
}

// ApplyFromURL opens a browser at jobURL, scores the job, checks for Easy/Quick Apply,
// and either applies immediately (background goroutine) or routes to the appropriate queue.
func (m *Manager) ApplyFromURL(ctx context.Context, userID, jobURL, market string, force bool) (ApplyFromURLResult, error) {
	if m.dryRun {
		force = false
	}
	// Detect platform first so an unrecognised URL never writes an attempt row.
	platform, err := detectAIApplyPlatformFromURL(jobURL)
	if err != nil {
		return ApplyFromURLResult{}, err
	}

	// Begin attempt before any guard so every subsequent failure is captured.
	// jobID and meta are unknown until the page loads — they are filled in below.
	ac := newAttemptContext(userID, string(platform), "", jobURL, "", "", "applyFromURL", "")
	ac.Engine = pinnedEngine(m.cfgStore, userID, platform)
	beginAttempt(m.db, ac)

	if m.submitWorkGuard != nil {
		if err := m.submitWorkGuard.BeginWork(ctx, userID); err != nil {
			finishAttempt(m.db, ac, OutcomeFailed, "work_guard", "begin_work_failed", err.Error())
			return ApplyFromURLResult{}, err
		}
		defer m.submitWorkGuard.EndWork(userID)
	}

	// Prevent concurrent AI Apply calls for the same user — a second call arriving
	// while the first is still in-flight (browser open, LLMs running) would open a
	// second browser session and apply twice to the same job.
	m.applyMu.Lock()
	if m.applyInProgress[userID] {
		m.applyMu.Unlock()
		finishAttempt(m.db, ac, OutcomeBlocked, "concurrency", "already_in_progress",
			"another apply is already running for this user")
		return ApplyFromURLResult{}, fmt.Errorf("an AI Apply is already in progress — please wait for it to finish")
	}
	m.applyInProgress[userID] = true
	m.applyMu.Unlock()
	defer func() {
		m.applyMu.Lock()
		delete(m.applyInProgress, userID)
		m.applyMu.Unlock()
	}()

	// Fast path: check our own DB before setting up the bot or opening a browser.
	// Skip when force=true — let the DOM check (detectSeekPageApplied) be authoritative.
	if !force {
		var dbApplied int
		if dbErr := m.db.QueryRow(
			`SELECT COUNT(*) FROM jobs_applied WHERE user_id = ? AND link = ?`, userID, jobURL,
		).Scan(&dbApplied); dbErr == nil && dbApplied > 0 {
			var company, role string
			_ = m.db.QueryRow(
				`SELECT company, role FROM jobs_applied WHERE user_id = ? AND link = ? LIMIT 1`, userID, jobURL,
			).Scan(&company, &role)
			ac.Role = role
			ac.Company = company
			finishAttempt(m.db, ac, OutcomeAlreadyApplied, "already_applied", "already_applied", "")
			return ApplyFromURLResult{Company: company, Role: role}, ErrAlreadyApplied
		}
	}

	// While the user's waiting applications are at the ceiling, a new
	// application is not started; it begins once a slot frees.
	if m.applicationInput != nil {
		if err := m.applicationInput.AwaitIntake(ctx, userID); err != nil {
			finishAttempt(m.db, ac, classifyApplyOutcome(err), "intake", "input_intake_paused", err.Error())
			return ApplyFromURLResult{}, err
		}
	}

	b, gs, err := m.setupBot(userID, platform, market)
	if err != nil {
		finishAttempt(m.db, ac, OutcomeFailed, "setup", "bot_setup_failed", err.Error())
		return ApplyFromURLResult{}, err
	}
	b.cfg.InputSource = domain.ApplicationInputSourceAIApply
	b.cfg.EnableExternalATS = false

	runID, releaseStream, err := m.acquireStream(ctx, userID, b.cfg.AutomationRunID, true)
	if err != nil {
		finishAttempt(m.db, ac, OutcomeFailed, "setup", "sink_register_failed", err.Error())
		return ApplyFromURLResult{}, fmt.Errorf("applyFromURL: register run log sink: %w", err)
	}
	defer releaseStream()
	ac.AutomationRunID, b.cfg.AutomationRunID = runID, runID
	b.log = log.Logger.With().Str("user_id", userID).Str("automation_run_id", runID).
		Str("workflow", "ai_apply").Str("apply_task_id", domain.ApplyTaskID(ctx)).Logger().Hook(logIDHook{})
	b.cfg.Logger = &b.log
	b.log.Info().Str("event", "ai_apply_start").Msg("AI Apply: starting")
	release, err := b.reserveApplication(platform, jobURL, "")
	if err != nil {
		b.log.Warn().Msg(err.Error())
		finishAttempt(m.db, ac, OutcomeBlocked, "intake", "application_busy", err.Error())
		return ApplyFromURLResult{}, err
	}
	defer release()
	b.log.Info().Msg("AI Apply: opening job")
	// Open browser and navigate — use persistent browsers for LinkedIn and Seek
	// (same tab-per-job pattern) so no warm-up window is left open.

	var jobPage *rod.Page

	if platform == domain.PlatformSeek && gs.Browser.RemoteDebugPort == 0 {
		seekBr, brErr := m.getSeekBrowser(userID, gs, ctx)
		if brErr != nil {
			finishAttempt(m.db, ac, classifyApplyOutcome(brErr), "browser", "seek_browser_error", brErr.Error())
			return ApplyFromURLResult{}, fmt.Errorf("seek browser: %w", brErr)
		}
		p, pageErr := seekBr.Context(ctx).Page(proto.TargetCreateTarget{URL: jobURL})
		if pageErr != nil {
			if ctx.Err() == nil {
				m.InvalidateSeekBrowser(userID)
			}
			finishAttempt(m.db, ac, classifyApplyOutcome(pageErr), "open_page", "browser_error", pageErr.Error())
			return ApplyFromURLResult{}, fmt.Errorf("open seek tab: %w", pageErr)
		}
		jobPage = p
	} else if platform == domain.PlatformLinkedIn && gs.Browser.RemoteDebugPort == 0 {
		liBr, brErr := m.getLinkedInBrowser(userID, gs, ctx)
		if brErr != nil {
			finishAttempt(m.db, ac, classifyApplyOutcome(brErr), "browser", "linkedin_browser_error", brErr.Error())
			return ApplyFromURLResult{}, fmt.Errorf("linkedin browser: %w", brErr)
		}
		p, pageErr := liBr.Context(ctx).Page(proto.TargetCreateTarget{URL: jobURL})
		if pageErr != nil {
			if ctx.Err() == nil {
				m.InvalidateLinkedInBrowser(userID)
			}
			finishAttempt(m.db, ac, classifyApplyOutcome(pageErr), "open_page", "browser_error", pageErr.Error())
			return ApplyFromURLResult{}, fmt.Errorf("open linkedin tab: %w", pageErr)
		}
		jobPage = p
	} else {
		// Remote debug port: connect to existing Chrome, open a new tab directly.
		newBr, warmPage, launchErr := b.launchBrowser(ctx)
		if launchErr != nil {
			finishAttempt(m.db, ac, classifyApplyOutcome(launchErr), "browser", "launch_failed", launchErr.Error())
			return ApplyFromURLResult{}, fmt.Errorf("launch browser: %w", launchErr)
		}
		if newBr != b.remoteBrowser {
			defer func() { _ = newBr.Close() }()
		}
		newPage, pageErr := newBr.Context(ctx).Page(proto.TargetCreateTarget{URL: jobURL})
		_ = warmPage.Close()
		if pageErr != nil {
			finishAttempt(m.db, ac, classifyApplyOutcome(pageErr), "open_page", "browser_error", pageErr.Error())
			return ApplyFromURLResult{}, fmt.Errorf("open job tab: %w", pageErr)
		}
		jobPage = newPage
	}

	// Only this tab belongs to the task. Cleanup must survive cancellation.
	defer func() { _ = jobPage.Context(context.WithoutCancel(ctx)).Timeout(3 * time.Second).Close() }()
	jobPage = jobPage.Context(ctx)
	// Wait for the page to render. Cap both to avoid hanging on dynamic SPAs:
	// WaitLoad waits for the window.onload event; WaitStable waits for DOM to stop
	// changing — LinkedIn's SPA updates indefinitely, so we must bound it.
	_ = jobPage.Timeout(30 * time.Second).WaitLoad()
	_ = jobPage.Timeout(8 * time.Second).WaitStable(2 * time.Second)

	// Log where we actually landed — helps diagnose session/redirect issues.
	if cu, cuErr := jobPage.Eval(`() => window.location.href`); cuErr == nil {
		b.log.Debug().Str("url", redactURL(cu.Value.String())).Str("platform", string(platform)).Msg("ai apply: page loaded")
	}

	// Validate we actually landed on a job page. LinkedIn may redirect when the
	// session is expired or bot-detection kicks in.
	if platform == domain.PlatformSeek {
		if browserErr := browser.RecoverSeekBrowserUpgrade(jobPage.Context(ctx), jobURL); browserErr != nil {
			finishAttempt(m.db, ac, OutcomeBlocked, "browser", "seek_browser_unsupported", browserErr.Error())
			return ApplyFromURLResult{}, browserErr
		}
	}
	if platform == domain.PlatformLinkedIn {
		if cu, cuErr := jobPage.Eval(`() => window.location.href`); cuErr == nil {
			cu := cu.Value.String()
			switch {
			case strings.Contains(cu, "/feed") || strings.Contains(cu, "/authwall"):
				finishAttempt(m.db, ac, OutcomeBlocked, "auth_redirect", "session_expired", cu)
				return ApplyFromURLResult{}, fmt.Errorf("LinkedIn redirected to %s — your session may be expired, please log in via Settings → Secrets and try again", cu)
			case strings.Contains(cu, "/login") || strings.Contains(cu, "/uas/login") || strings.Contains(cu, "/checkpoint"):
				finishAttempt(m.db, ac, OutcomeBlocked, "auth_redirect", "login_required", cu)
				return ApplyFromURLResult{}, fmt.Errorf("LinkedIn requires login — please save a fresh LinkedIn session in Settings → Secrets")
			case !strings.Contains(cu, "/jobs/"):
				finishAttempt(m.db, ac, OutcomeFailed, "navigate", "unexpected_page", cu)
				return ApplyFromURLResult{}, fmt.Errorf("unexpected LinkedIn page (%s) — paste a direct job URL (linkedin.com/jobs/view/…)", cu)
			}
		}
	}

	var linkedInResolved linkedInResolution
	if platform == domain.PlatformLinkedIn {
		var resolveErr error
		linkedInResolved, resolveErr = waitLinkedInJob(ctx, jobPage, linkedInExpectedID(jobURL))
		if errors.Is(resolveErr, errLinkedInClosed) {
			ac.JobID = linkedInExpectedID(jobURL)
			finishAttempt(m.db, ac, OutcomeSkipped, "classification", "listing_closed", resolveErr.Error())
			return ApplyFromURLResult{JobID: ac.JobID}, resolveErr
		}
		if resolveErr != nil {
			b.log.Warn().Interface("pane", linkedInResolved.PaneDiagnostics).Str("reason", linkedInResolved.Reason).Msg("linkedin: direct listing verification failed")
			job := linkedInJob{ID: linkedInExpectedID(jobURL), URL: jobURL, Title: "Listing requires verification", Company: "LinkedIn"}
			ac.JobID = job.ID
			if ctx.Err() == nil {
				b.preserveLinkedInReview(ctx, job, 0, "Not scored: listing could not be verified.", resolveErr)
			}
			outcome := OutcomeBlocked
			if !linkedInNeedsReview(resolveErr) {
				outcome = classifyApplyOutcome(resolveErr)
			}
			finishAttempt(m.db, ac, outcome, "classification", "linkedin_listing_unverified", resolveErr.Error())
			return ApplyFromURLResult{JobID: job.ID}, resolveErr
		}
	}
	company, role := extractJobMeta(jobPage, platform)
	if company == "" {
		company = string(platform)
	}
	if role == "" {
		role = "Unknown Role"
	}
	location := extractJobLocation(jobPage, platform)

	// Create the job ID now so all billing buckets from Activate onward carry the
	// correct job_id correlation. SetJobID must be called before Activate.
	jobID := newJobID()
	if platform == domain.PlatformSeek {
		// Native SEEK ownership compares the declared listing ID with both
		// URLs. Use that same ID throughout AI Apply and its persisted records.
		jobID = seekJobIDFromURL(jobURL)
	} else if gs.AIApplyReviewRequired() {
		// Keep repeated requests for the same listing on the same review.
		var existing string
		err := m.db.QueryRowContext(ctx, "SELECT job_id FROM jobs_pending_review WHERE user_id=? AND platform=? AND link=? AND easy_apply=1 LIMIT 1", userID, platform, jobURL).Scan(&existing)
		if err == nil {
			jobID = existing
		} else if !errors.Is(err, sql.ErrNoRows) {
			finishAttempt(m.db, ac, OutcomeBlocked, "review", "review_lookup_failed", err.Error())
			return ApplyFromURLResult{}, err
		}
	}

	// DOM check: page itself shows a prior application (handles jobs applied outside this app).
	var pageApplied bool
	switch platform {
	case domain.PlatformSeek:
		pageApplied = detectSeekPageApplied(jobPage)
	default:
		pageApplied = linkedInResolved.Kind == "already_applied"
	}
	if pageApplied {
		// Always surface as already_applied — never nil (which the UI treats as fresh Applied ✓).
		var alreadyTracked int
		if err := m.db.QueryRow(`SELECT COUNT(*) FROM jobs_applied WHERE user_id=? AND link=?`, userID, jobURL).Scan(&alreadyTracked); err != nil {
			b.log.Warn().Err(err).Str("url", redactURL(jobURL)).Msg("ai apply: failed to check already-tracked status")
		}
		if alreadyTracked == 0 {
			// A site badge is not evidence of a new submission or its date.
			observed := linkedInJob{ID: jobID, URL: jobURL, Title: role, Company: company, Location: location}
			if platform == domain.PlatformSeek {
				b.recordSeekSkipped(seekJob{ID: jobID, URL: jobURL, Title: role, Company: company, Location: location}, "already_applied_indicator", 0, "", nil)
			} else {
				b.recordSkipped(observed, "already_applied_indicator", 0, "", nil)
			}
		}
		ac.Role = role
		ac.Company = company
		finishAttempt(m.db, ac, OutcomeAlreadyApplied, "already_applied", "already_applied", "")
		return ApplyFromURLResult{Company: company, Role: role}, ErrAlreadyApplied
	}

	ac.JobID = jobID
	ac.Role = role
	ac.Company = company

	applyLabel := "easy apply"
	if platform == domain.PlatformSeek {
		applyLabel = "quick apply"
	}

	// AI Apply supports native forms only. Reject link-out listings before
	// evaluating the job or preparing any documents.
	var isEasyApply bool
	switch platform {
	case domain.PlatformSeek:
		isEasyApply = detectSeekEasyApply(jobPage)
	default:
		isEasyApply = linkedInResolved.Kind == "native"
	}
	if !isEasyApply {
		finishAttempt(m.db, ac, OutcomeSkipped, "classification", "not_easy_apply", "AI Apply supports only native Easy Apply / Quick Apply listings")
		return ApplyFromURLResult{Company: company, Role: role, JobID: jobID}, ErrNotEasyApply
	}
	if b.cfg.BrowserMeter != nil {
		defer b.cfg.BrowserMeter.Stop()
		b.cfg.BrowserMeter.SetJobID(jobID)
		if meterErr := b.cfg.BrowserMeter.Activate(ctx); meterErr != nil {
			finishAttempt(m.db, ac, OutcomeBlocked, "billing", "quota_exceeded", meterErr.Error())
			return ApplyFromURLResult{}, meterErr
		}
	}
	if err := b.captureExplicitTargetRole(ctx, jobID); err != nil {
		return ApplyFromURLResult{JobID: jobID}, err
	}

	job := linkedInJob{ID: jobID, URL: jobURL, Title: role, Company: company, Location: location}
	jobDesc := ""
	if platform == domain.PlatformLinkedIn {
		resolved, readErr := b.readLinkedInURLListing(ctx, jobPage, job, ac)
		if readErr != nil {
			return ApplyFromURLResult{JobID: jobID}, readErr
		}
		jobDesc = resolved.Description
		linkedInResolved = resolved
		isEasyApply = resolved.Kind == "native"
		if !isEasyApply {
			finishAttempt(m.db, ac, OutcomeSkipped, "classification", "not_easy_apply", "Listing no longer supports LinkedIn Easy Apply")
			return ApplyFromURLResult{Company: company, Role: role, JobID: jobID}, ErrNotEasyApply
		}
	} else if b.cfg.JobPageReader != nil {
		result, readErr := b.readJobPage(ctx, jobPage, platform, job)
		if readErr != nil {
			b.recordListingFailure(ctx, platform, job, 0, "", nil, readErr)
			finishAttempt(m.db, ac, OutcomeBlocked, "extraction", "listing_unverified", readErr.Error())
			return ApplyFromURLResult{JobID: jobID}, readErr
		}
		jobDesc = result.Description
	} else if rawHTML, htmlErr := jobPage.HTML(); htmlErr == nil {
		jobDesc = scraper.ParseHTML(rawHTML).Description
	}
	if evaluationErr := listingEvaluationError(strings.TrimSpace(jobDesc), b.cfg.Scorer); evaluationErr != nil {
		b.recordListingFailure(ctx, platform, job, 0, "", nil, evaluationErr)
		finishAttempt(m.db, ac, OutcomeBlocked, "evaluation", "evaluation_unavailable", evaluationErr.Error())
		return ApplyFromURLResult{JobID: jobID}, evaluationErr
	}
	jobDesc = listingScoringContext(job, jobDesc, linkedInResolved.HeaderText)
	b.log.Info().Msg("AI Apply: evaluating job")
	scoreCtx, scoreCancel := context.WithTimeout(ctx, 90*time.Second)
	jScore, scoreErr := b.cfg.Scorer.EvaluateJob(scoreCtx, b.cfg.Profile, jobDesc)
	scoreCancel()
	if scoreErr != nil {
		evaluationErr := fmt.Errorf("%w: %w", errJobEvaluationFailed, scoreErr)
		b.recordListingFailure(ctx, platform, job, 0, "", nil, evaluationErr)
		finishAttempt(m.db, ac, classifyApplyOutcome(scoreErr), "evaluation", "evaluation_failed", scoreErr.Error())
		return ApplyFromURLResult{JobID: jobID}, evaluationErr
	}
	score, scoreReason := jScore.Score, jScore.Reasoning
	b.log.Info().Msgf("AI Apply: match score %d/10", score)
	threshold := gs.JobSuitabilityScore
	if threshold == 0 {
		threshold = 7
	}
	if skipAtThreshold(score, threshold, force, isEasyApply) {
		if platform == domain.PlatformSeek {
			b.recordSeekSkipped(seekJob{ID: jobID, URL: jobURL, Title: role, Company: company, Location: location}, fmt.Sprintf("score %d < %d", score, threshold), score, scoreReason, nil)
		} else {
			b.recordSkipped(job, fmt.Sprintf("score %d < %d", score, threshold), score, scoreReason, nil)
		}
		finishAttempt(m.db, ac, OutcomeSkipped, "score", "score_below_threshold", fmt.Sprintf("score %d < %d", score, threshold))
		return ApplyFromURLResult{Company: company, Role: role, Score: score, ScoreReason: scoreReason, JobID: jobID, ScoreWarning: true}, nil
	}
	var halalJSON []byte
	if b.cfg.HalalChecker != nil {
		verdict, halalErr := b.cfg.HalalChecker.CheckHalal(ctx, role, company, jobDesc)
		if halalErr != nil {
			evaluationErr := fmt.Errorf("%w: halal evaluation: %w", errJobEvaluationFailed, halalErr)
			b.recordListingFailure(ctx, platform, job, score, scoreReason, nil, evaluationErr)
			finishAttempt(m.db, ac, classifyApplyOutcome(halalErr), "evaluation", "halal_evaluation_failed", halalErr.Error())
			return ApplyFromURLResult{JobID: jobID}, evaluationErr
		}
		halalJSON, _ = json.Marshal(verdict)
		if verdict.Verdict == "HARAM" {
			if platform == domain.PlatformSeek {
				b.recordSeekSkipped(seekJob{ID: jobID, URL: jobURL, Title: role, Company: company}, "halal filter", score, scoreReason, halalJSON)
			} else {
				b.recordSkipped(job, "halal filter", score, scoreReason, halalJSON)
			}
			finishAttempt(m.db, ac, OutcomeSkipped, "evaluation", "halal_filter", "Listing rejected by halal filter")
			return ApplyFromURLResult{JobID: jobID}, fmt.Errorf("listing rejected by halal filter")
		}
	}

	// Score overrides never override review. No submission or document generation
	// may start if persistence fails or an existing review conflicts.
	var latest domain.GeneralSettings
	if err := m.cfgStore.Get(userID, config.KeyGeneralSettings, &latest); err != nil && !errors.Is(err, domain.ErrNotFound) {
		finishAttempt(m.db, ac, OutcomeBlocked, "review", "review_settings_unavailable", err.Error())
		return ApplyFromURLResult{JobID: jobID}, fmt.Errorf("cannot verify AI Apply approval settings: %w", err)
	}
	if !m.dryRun && (gs.AIApplyReviewRequired() || config.ApplyUnsetUserApplicationFields(latest).AIApplyReviewRequired()) {
		result := ApplyFromURLResult{Company: company, Role: role, JobID: jobID, Score: score}
		if err := m.holdAIApply(ctx, userID, platform, job, score, scoreReason, halalJSON); err != nil {
			finishAttempt(m.db, ac, OutcomeBlocked, "review", "review_save_failed", err.Error())
			return result, err
		}
		result.PendingReview = true
		finishAttempt(m.db, ac, OutcomeBlocked, "review", "awaiting_approval", "")
		return result, nil
	}
	b.log.Info().Msg("AI Apply: preparing application")
	// STEP 4: Apply — use request ctx (includes 4m handler timeout) so a hung
	// browser/form cannot block "Submitting application…" indefinitely.
	lazy := &lazyDocGen{b: b, ctx: ctx, job: linkedInJob{ID: jobID, Company: company, Title: role, URL: jobURL}, jobDesc: jobDesc}
	lazy.attemptID = ac.AttemptID

	var applyErr error
	// Kill-switch guard: re-read engine mode before entering the apply path.
	if ksErr := killSwitchCheck(m.cfgStore, ac); ksErr != nil {
		finishAttempt(m.db, ac, OutcomeCancelled, "engine_switch", "kill_switch_reverted", ksErr.Error())
		return ApplyFromURLResult{}, ksErr
	}
	applyErr = b.applyAttempt(ctx, jobPage, lazy, ac)
	if m.dryRun {
		err := b.finishDryRun(ctx, ac, lazy, applyErr)
		return ApplyFromURLResult{DryRun: true, Company: company, Role: role, Score: score, JobID: jobID, InputRequestID: lazy.inputRequestID, InputSkipped: lazy.inputSkipped}, err
	}

	if heldForInput(applyErr, lazy) {
		m.recordHeldForInput(ctx, ac, userID, string(platform), company, role, location, jobURL, applyLabel+": "+applyErr.Error(), score, scoreReason, applyErr)
		return ApplyFromURLResult{Company: company, Role: role, Score: score, ScoreReason: scoreReason, JobID: jobID, InputRequestID: lazy.inputRequestID, InputSkipped: lazy.inputSkipped}, applyErr
	}

	if applyErr != nil && !errors.Is(applyErr, errAlreadyApplied) {
		if linkedInNeedsReview(applyErr) {
			b.preserveLinkedInReview(ctx, lazy.job, score, scoreReason, applyErr)
			outcome, stage, code := linkedInReviewOutcome(applyErr)
			finishAttempt(m.db, ac, outcome, stage, code, applyErr.Error())
			return ApplyFromURLResult{Company: company, Role: role, Score: score, ScoreReason: scoreReason, JobID: jobID}, applyErr
		}
		// Quota exhausted mid-run: do not write jobs_skipped and do not consume an attempt.
		if errors.Is(applyErr, quota.ErrExceeded) {
			b.log.Warn().Err(applyErr).Str("job_id", jobID).Str("url", redactURL(jobURL)).Msg("ai apply: browser quota exceeded mid-run")
			finishAttempt(m.db, ac, OutcomeBlocked, "billing", "quota_exceeded", applyErr.Error())
			return ApplyFromURLResult{Company: company, Role: role, Score: score, ScoreReason: scoreReason, JobID: jobID}, applyErr
		}
		b.log.Error().Err(applyErr).Str("job_id", jobID).Str("url", redactURL(jobURL)).Str("role", role).Msg("ai apply: failed")
		fullReason := applyLabel + ": " + applyErr.Error()
		if skipReasonBelongsInTopMatches(fullReason) {
			var pendingCount int
			if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs_pending_review WHERE user_id=? AND link=?`, userID, jobURL).Scan(&pendingCount); err != nil {
				b.log.Warn().Err(err).Str("url", redactURL(jobURL)).Msg("ai apply: pending check failed")
			}
			if pendingCount == 0 {
				if _, err := m.db.ExecContext(ctx,
					`INSERT OR IGNORE INTO jobs_pending_review
					 (job_id,user_id,company,role,location,platform,link,resume_path,cover_letter_path,
					  suitability_score,suitability_reasoning,easy_apply,created_at)
					 VALUES(?,?,?,?,?,?,?,?,?,?,?,0,datetime('now'))`,
					jobID, userID, company, role, location, string(platform), jobURL, "", "", score, scoreReason,
				); err != nil {
					b.log.Error().Err(err).Str("url", redactURL(jobURL)).Msg("ai apply: insert pending review failed")
				}
			}
			finishAttempt(m.db, ac, OutcomeBlocked, "apply", "not_automatable", fullReason)
			return ApplyFromURLResult{Company: company, Role: role, Score: score, ScoreReason: scoreReason, JobID: jobID},
				fmt.Errorf("%s not automatable: %w", applyLabel, applyErr)
		}
		var skippedCount int
		if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs_skipped WHERE user_id=? AND link=?`, userID, jobURL).Scan(&skippedCount); err != nil {
			b.log.Warn().Err(err).Str("url", redactURL(jobURL)).Msg("ai apply: skipped check failed")
		}
		if skippedCount == 0 {
			if _, err := m.db.ExecContext(ctx,
				`INSERT OR IGNORE INTO jobs_skipped(id,user_id,platform,company,role,location,link,skip_reason,suitability_score,suitability_reasoning,viewed_at)
				 VALUES(?,?,?,?,?,?,?,?,?,?,datetime('now'))`,
				jobID, userID, string(platform), company, role, location, jobURL,
				applyLabel+": "+applyErr.Error(), score, scoreReason,
			); err != nil {
				b.log.Error().Err(err).Str("url", redactURL(jobURL)).Msg("ai apply: insert skipped failed")
			}
		}
		if isSeekSubmitUnconfirmedError(applyErr) {
			finishAttempt(m.db, ac, OutcomeSubmissionUnknown, "confirmation", "seek_submit_unconfirmed", applyErr.Error())
		} else {
			finishAttempt(m.db, ac, classifyApplyOutcome(applyErr), "apply", "apply_error", applyErr.Error())
		}
		return ApplyFromURLResult{Company: company, Role: role, Score: score, ScoreReason: scoreReason},
			fmt.Errorf("%s failed: %w", applyLabel, applyErr)
	}

	// Defence in depth: never record Applied unless the platform UI confirms it.
	// Stops false "Applied ✓" when Easy Apply detection misfired on external Apply,
	// or when success-page heuristics fired without a real submission.
	if !errors.Is(applyErr, errAlreadyApplied) {
		confirmed := false
		switch platform {
		case domain.PlatformSeek:
			confirmed = detectSeekPageApplied(jobPage)
			if !confirmed {
				_ = jobPage.Navigate(jobURL)
				_ = jobPage.Timeout(30 * time.Second).WaitLoad()
				_ = jobPage.Timeout(5 * time.Second).WaitStable(2 * time.Second)
				confirmed = detectSeekPageApplied(jobPage)
			}
		default:
			confirmed = linkedInSubmissionConfirmed(jobPage, linkedInExpectedID(jobURL), company, role)
			if !confirmed {
				_ = jobPage.Navigate(jobURL)
				_ = jobPage.Timeout(30 * time.Second).WaitLoad()
				_ = jobPage.Timeout(5 * time.Second).WaitStable(2 * time.Second)
				confirmed = linkedInSubmissionConfirmed(jobPage, linkedInExpectedID(jobURL), company, role)
			}
		}
		if !confirmed {
			b.log.Warn().Str("attempt_id", ac.AttemptID).Str("job_id", jobID).Str("url", redactURL(jobURL)).Str("role", role).Msg("ai apply: bot reported success but job page does not show Applied")
			finishAttempt(m.db, ac, OutcomeSubmissionUnknown, "confirmation", "confirmation_failed", "submit clicked but Applied indicator absent from page")
			return ApplyFromURLResult{Company: company, Role: role, Score: score, ScoreReason: scoreReason},
				fmt.Errorf("%s failed: application was not confirmed on the job page (this may be an external Apply job — only Easy/Quick Apply is supported)", applyLabel)
		}
		// Post-apply identity check for LinkedIn — fail-closed: an unreadable or non-job-view
		// URL after submission is treated as submission-unknown rather than a confirmed apply.
		if platform == domain.PlatformLinkedIn {
			if err := verifyLinkedInCompletion(jobPage, jobURL, company, role); err != nil {
				b.log.Error().Err(err).Str("attempt_id", ac.AttemptID).Str("job_id", jobID).Str("url", redactURL(jobURL)).
					Msg("ai apply: post-apply identity check failed")
				b.recordListingFailure(ctx, platform, job, score, scoreReason, halalJSON, fmt.Errorf("%w: %v", errLinkedInSubmissionUnknown, err))
				finishAttempt(m.db, ac, OutcomeSubmissionUnknown, "submitted", "job_identity_drift", err.Error())
				return ApplyFromURLResult{Company: company, Role: role, Score: score, ScoreReason: scoreReason},
					fmt.Errorf("easy apply: post-apply identity verification failed: %w", err)
			}
		}
	}

	resumePath, coverPath := lazy.get()
	if _, err := m.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO jobs_applied(id,user_id,platform,company,role,location,link,resume_path,cover_letter_path,resume_content_version_id,cover_letter_content_version_id,document_refs_json,suitability_score,halal_verdict,applied_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		jobID, userID, string(platform), company, role, location, jobURL, resumePath, coverPath, lazy.resumeVersionID, lazy.coverVersionID, lazy.packJSONForPersist(), score, string(halalJSON),
		time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		b.log.Error().Err(err).Str("attempt_id", ac.AttemptID).Str("job_id", jobID).Str("url", redactURL(jobURL)).Msg("ai apply: insert applied failed")
	} else if m.retention != nil {
		m.retention.AfterSuccessfulSubmit(m.ctx, userID)
	}
	if _, err := m.db.ExecContext(ctx, `DELETE FROM jobs_pending_review WHERE user_id = ? AND link = ?`, userID, jobURL); err != nil {
		b.log.Error().Err(err).Str("url", redactURL(jobURL)).Msg("ai apply: delete pending review failed")
	}
	b.log.Info().Str("attempt_id", ac.AttemptID).Str("job_id", jobID).Str("url", redactURL(jobURL)).Str("role", role).Str("company", company).Msg("ai apply: submitted ✓")
	finalOutcome := OutcomeSubmittedConfirmed
	if errors.Is(applyErr, errAlreadyApplied) {
		finalOutcome = OutcomeAlreadyApplied
	}
	finishAttempt(m.db, ac, finalOutcome, "submitted", "", "")
	return ApplyFromURLResult{JobID: jobID, Company: company, Role: role, Score: score, ScoreReason: scoreReason}, nil
}

// heldForInput reports an AI Apply that waited for, or was deferred or
// skipped on, a required answer: not a failed application.
func heldForInput(err error, lazy *lazyDocGen) bool {
	return err != nil && !errors.Is(err, errAlreadyApplied) && lazy != nil && lazy.inputRequestID != "" && (lazy.inputSkipped || isCandidateDeferral(err))
}

// recordHeldForInput writes the job's diagnostic row and attempt outcome the
// way a native deferral does. The row is listed with questions to answer
// (not in Cannot Apply) while its request is open, and Retry queues it.
func (m *Manager) recordHeldForInput(ctx context.Context, ac *AttemptContext, userID, platform, company, role, location, jobURL, reason string, score int, scoreReason string, cause error) {
	if _, err := m.db.ExecContext(context.WithoutCancel(ctx),
		`INSERT OR IGNORE INTO jobs_skipped(id,user_id,platform,company,role,location,link,skip_reason,suitability_score,suitability_reasoning,viewed_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,datetime('now'))`,
		ac.JobID, userID, platform, company, role, location, jobURL, reason, score, scoreReason,
	); err != nil {
		log.Error().Err(err).Str("user_id", userID).Str("job_id", ac.JobID).Msg("ai apply: record deferred application failed")
	}
	finishAttempt(m.db, ac, classifyApplyOutcome(cause), "apply", "apply_error", cause.Error())
}

func newJobID() string {
	return uuid.NewString()
}

// extractJobLocation tries to read the job location from the loaded job page.
// Returns an empty string if no location can be found.
func extractJobLocation(page *rod.Page, platform domain.Platform) string {
	var js string
	switch platform {
	case domain.PlatformSeek:
		js = `() => {
			const sels = [
				'[data-automation="job-detail-location"]',
				'[data-automation="jobLocation"]',
				'[data-testid="job-detail-location"]',
				'[data-automation="job-location"]',
				'[data-automation="job-locations"]',
				'[data-testid="job-location"]',
				'span[class*="location"]',
			];
			for (const s of sels) {
				const el = document.querySelector(s);
				if (el) { const t = el.textContent.trim(); if (t) return t; }
			}
			return '';
		}`
	default: // LinkedIn and others
		js = `() => {
			const sels = [
				'.jobs-unified-top-card__bullet',
				'[data-test-job-location]',
				'span[class*="topcard__flavor--bullet"]',
				'.job-details-jobs-unified-top-card__primary-description span',
			];
			for (const s of sels) {
				const el = document.querySelector(s);
				if (el) { const t = el.textContent.trim(); if (t) return t; }
			}
			return '';
		}`
	}
	res, err := page.Eval(js)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(res.Value.String())
}

// extractJobMeta pulls company and role from the job page.
// Seek uses DOM data-automation selectors. LinkedIn and others use a JS extractor
// that reads the aria-label accessibility attribute for company (stable across
// LinkedIn's hashed CSS class deployments) and derives role from document.title.
func extractJobMeta(page *rod.Page, platform domain.Platform) (company, role string) {
	if platform == domain.PlatformSeek {
		for _, sel := range []string{
			"[data-automation='advertiser-name']",
			"[data-automation='job-detail-company-name']",
			"[data-automation*='advertiser']",
		} {
			if elems, err := page.Elements(sel); err == nil && len(elems) > 0 {
				if txt, err := elems[0].Text(); err == nil && txt != "" {
					company = txt
					break
				}
			}
		}
		for _, sel := range []string{
			"[data-automation='job-detail-title']",
			"h1[data-automation]",
			"h1",
		} {
			if elems, err := page.Elements(sel); err == nil && len(elems) > 0 {
				if txt, err := elems[0].Text(); err == nil && txt != "" {
					role = txt
					break
				}
			}
		}
		if company != "" || role != "" {
			return
		}
	}

	// LinkedIn's new UI uses fully hashed CSS class names that change on every
	// deployment, so class-based selectors are unreliable. Instead we use:
	//   • aria-label="Company, <name>." — LinkedIn sets this for screen-reader
	//     accessibility and it is stable across UI changes.
	//   • document.title — parse role after stripping known suffixes.
	res, err := page.Eval(`() => {
		let company = '';
		const companyEl = document.querySelector('[aria-label^="Company, "]');
		if (companyEl) {
			const lbl = companyEl.getAttribute('aria-label') || '';
			company = lbl.replace(/^Company,\s*/i, '').replace(/[.,]\s*$/, '').trim();
		}
		if (!company) {
			for (const a of document.querySelectorAll('a[href*="/company/"]')) {
				const t = (a.textContent || '').trim();
				if (t && t.length > 0 && t.length < 100) { company = t; break; }
			}
		}

		// LinkedIn title format: "Role | Company | LinkedIn"  OR  "Role at Company | LinkedIn"
		let title = (document.title || '').trim();
		title = title.replace(/\s*\|\s*LinkedIn\s*$/i, '').trim();
		if (company) {
			const esc = company.replace(/[-[\]{}()*+?.,\\^$|#]/g, '\\$&');
			title = title.replace(new RegExp('\\s*\\|\\s*' + esc + '\\s*$'), '').trim();
			title = title.replace(new RegExp('\\s+at\\s+' + esc + '\\s*$', 'i'), '').trim();
		} else {
			const idx = title.lastIndexOf(' | ');
			if (idx > 0) {
				company = title.substring(idx + 3).trim();
				title   = title.substring(0, idx).trim();
			} else {
				const atIdx = title.indexOf(' at ');
				if (atIdx > 0) {
					company = title.substring(atIdx + 4).trim();
					title   = title.substring(0, atIdx).trim();
				}
			}
		}
		if (!title) {
			const h1 = document.querySelector('h1');
			if (h1) title = (h1.textContent || '').trim();
		}
		return JSON.stringify({title, company});
	}`)
	if err != nil {
		return "", ""
	}
	var m struct{ Title, Company string }
	if json.Unmarshal([]byte(res.Value.String()), &m) == nil {
		return m.Company, m.Title
	}
	return "", ""
}

// holdAIApply never replaces an existing prepared pack or another user's job.
func (m *Manager) holdAIApply(ctx context.Context, user string, platform domain.Platform, job linkedInJob, score int, reason string, verdict []byte) error {
	pack := documents.WriteApplicationPackJSON(documents.ApplicationDocumentPack{HoldReason: requireReviewHoldReason(true)})
	_, err := m.db.ExecContext(ctx, `INSERT INTO jobs_pending_review
 (job_id,user_id,company,role,location,platform,link,document_refs_json,suitability_score,suitability_reasoning,easy_apply,halal_verdict,created_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,1,?,?) ON CONFLICT(job_id) DO NOTHING`,
		job.ID, user, job.Company, job.Title, job.Location, platform, job.URL, pack, score, reason, verdict, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save AI Apply review: %w", err)
	}
	var exists int
	if err = m.db.QueryRowContext(ctx, `SELECT 1 FROM jobs_pending_review WHERE job_id=? AND user_id=? AND platform=? AND link=? AND easy_apply=1`, job.ID, user, platform, job.URL).Scan(&exists); err != nil {
		return fmt.Errorf("cannot verify pending review for this listing: %w", err)
	}
	return nil
}
