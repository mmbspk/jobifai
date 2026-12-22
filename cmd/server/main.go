package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/billing"
	"github.com/user/jobifai/internal/bot"
	"github.com/user/jobifai/internal/browser"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/db"
	_ "github.com/user/jobifai/internal/db" // imported for IncrementUsage via alias below
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/handler"
	"github.com/user/jobifai/internal/jobpage"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/llmpolicy"
	"github.com/user/jobifai/internal/llmreuse"
	"github.com/user/jobifai/internal/pricing"
	"github.com/user/jobifai/internal/questions"
	"github.com/user/jobifai/internal/quota"
	"github.com/user/jobifai/internal/resource"
	"github.com/user/jobifai/internal/resume"
	"github.com/user/jobifai/internal/retention"
	"github.com/user/jobifai/internal/scraper"
	"github.com/user/jobifai/internal/usage"
	"github.com/user/jobifai/internal/version"
	jobws "github.com/user/jobifai/internal/ws"
)

func main() {
	dryRun := flag.Bool("dry-run", false, "scan native application forms without submitting or processing approved jobs")
	addr := flag.String("addr", ":8081", "HTTP listen address")
	dbPath := flag.String("db", "data/jobifai.db", "SQLite database path")
	showVersion := flag.Bool("version", false, "print build metadata and exit")
	flag.Parse()
	if *showVersion {
		if err := json.NewEncoder(os.Stdout).Encode(version.Current()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	// Lifetime context cancelled on graceful shutdown; passed to long-running goroutines.
	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
	defer shutdownCancel()

	// ── Logger (phase 1: before DB so startup errors are structured) ────────
	// LOG_FORMAT=json|console; defaults to json in production, console otherwise.
	logFmt, logEnv := logEnvFromEnv()
	logBroadcaster := jobws.NewBroadcaster()
	stdoutWriter, logErr := buildBaseWriter(logFmt, billing.IsProduction(), os.Stdout)
	if logErr != nil {
		fmt.Fprintln(os.Stderr, logErr.Error())
		os.Exit(1)
	}
	log.Logger = buildLogger(logEnv, version.GitSHA, zerolog.MultiLevelWriter(stdoutWriter, logBroadcaster))

	// ── Database ────────────────────────────────────────────────────────
	if err := os.MkdirAll("data", 0o750); err != nil {
		log.Fatal().Err(err).Msg("create data dir")
	}
	database, err := db.Open(*dbPath)
	if err != nil {
		log.Fatal().Err(err).Msg("open database")
	}
	defer func() { _ = database.Close() }()
	log.Info().Str("path", *dbPath).Msg("database ready")
	if err := billing.ValidateProductionStripeConfig(); err != nil {
		log.Fatal().Err(err).Msg("stripe configuration")
	}

	// ── Run log sink (adds DB persistence to the writer chain) ─────────────
	runLogSink := bot.NewRunLogSink(database)
	log.Logger = log.Logger.Output(zerolog.MultiLevelWriter(stdoutWriter, logBroadcaster, runLogSink))

	// ── Config + Secrets ────────────────────────────────────────────────
	machineKey, err := config.MachineKey(database)
	if err != nil {
		log.Fatal().Err(err).Msg("machine key")
	}
	cfgStore := config.NewStore(database)
	secretsStore := config.NewSecretsStore(database, machineKey)

	// ── Auth ────────────────────────────────────────────────────────────
	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		// Auto-generate and persist so restarts don't invalidate existing tokens.
		if stored, err := secretsStore.Get("__system__", "jwt_secret"); err == nil && stored != "" {
			jwtSecret = stored
		} else {
			raw, genErr := auth.GenerateRefreshToken() // re-use random-bytes generator
			if genErr != nil {
				log.Fatal().Err(genErr).Msg("generate jwt secret")
			}
			jwtSecret = raw
			_ = secretsStore.Set("__system__", "jwt_secret", jwtSecret)
		}
	}
	tokenManager := auth.NewTokenManager(jwtSecret)
	userStore := auth.NewUserStore(database)
	logBroadcaster.SetStreamPolicy(jobws.StreamPolicy{
		Production: billing.IsProduction(),
		Verbose:    userStore.VerboseLogsEnabled,
	})
	quotaSvc := quota.NewService(database, cfgStore, userStore)

	// ── Google OAuth (optional, requires env vars) ──────────────────────
	var googleHandler handler.GoogleOAuthHandler
	googleClientID := os.Getenv("GOOGLE_CLIENT_ID")
	googleClientSecret := os.Getenv("GOOGLE_CLIENT_SECRET")
	googleRedirectURL := os.Getenv("GOOGLE_REDIRECT_URL")
	if googleClientID != "" && googleClientSecret != "" && googleRedirectURL != "" {
		googleHandler = auth.NewGoogleHandler(
			auth.GoogleConfig{
				ClientID:     googleClientID,
				ClientSecret: googleClientSecret,
				RedirectURL:  googleRedirectURL,
			},
			database,
			tokenManager,
			func(ctx context.Context, googleID, email, name, avatar string) (string, error) {
				u, err := userStore.UpsertGoogle(googleID, email, name, avatar)
				if err != nil {
					return "", err
				}
				_ = quotaSvc.InitTrial(ctx, u.ID)
				return u.ID, nil
			},
		)
		log.Info().Msg("Google OAuth enabled")
	} else {
		log.Info().Msg("Google OAuth disabled (set GOOGLE_CLIENT_ID/SECRET/REDIRECT_URL to enable)")
	}

	// ── Browser + Session store ─────────────────────────────────────────
	if err := browser.InitVirtualDisplay(); err != nil {
		log.Warn().Err(err).Msg("virtual display not available — Connect browser needs Docker/Xvfb on Linux servers")
	}
	browserMgr := browser.NewManager()
	sessionStore := browser.NewSessionStore(database, secretsStore)

	catalog := pricing.DefaultCatalog()
	policyStore := &llmpolicy.Store{DB: database}
	usageLedger := &usage.Ledger{
		DB:      database,
		Catalog: catalog,
		Quota:   quotaSvc,
		Defaults: func() domain.QuotaDefaults {
			return quotaSvc.LoadDefaults()
		},
	}
	usageStore := llm.NewUserUsageStore()
	quotaSvc.SetPricingCatalog(catalog)
	llmReuseStore := &llmreuse.Store{DB: database}

	// ── User type checker (for LLM personal key resolution) ─────────────
	userTypeChecker := func(uid string) (isAdmin, isTester bool) {
		u, err := userStore.ByID(uid)
		if err != nil {
			return false, false
		}
		return u.IsAdmin, u.IsTester
	}

	// ── LLM deps (nil if no API key stored yet) ─────────────────────────
	extractor, tailor, renderer, llmClient, _ := buildLLMDeps("__default__", noPersonalKey, cfgStore, secretsStore, usageStore.For("__default__"), quotaSvc, usageLedger, policyStore, catalog, llmReuseStore)

	// ── Bot manager ──────────────────────────────────────────────────────
	var botTailor bot.ResumeTailor
	var botRenderer bot.ResumeRenderer
	var botScorer bot.JobScorer
	var botHalalChecker bot.JobHalalChecker
	if tailor != nil {
		botTailor = tailor.(bot.ResumeTailor)
	}
	botRenderer = renderer.(bot.ResumeRenderer)
	if llmClient != nil {
		var gs domain.GeneralSettings
		_ = cfgStore.Get("__default__", "general_settings", &gs)
		if scoreC, err := taskApply(llmClient, gs, policyStore, catalog, "scoring"); err == nil {
			botScorer = resume.NewScorer(scoreC)
		}
		if halalC, err := taskApply(llmClient, gs, policyStore, catalog, "halal"); err == nil {
			botHalalChecker = resume.NewHalalChecker(halalC)
		}
	}
	botMgr := bot.NewManager(shutdownCtx, database, cfgStore, secretsStore, sessionStore, botTailor, botScorer, botHalalChecker, botRenderer, "resume_markets")
	if *dryRun {
		botMgr.EnableDryRun()
	}
	botMgr.SetRunLogSink(runLogSink)
	answerSvc := applicationanswers.NewService(database, cfgStore)
	answerSvc.RecheckInBackground = true
	answerSvc.BackgroundContext = shutdownCtx
	answerSvc.ConfirmMapping = bot.ConfirmFormMappingTx
	botMgr.SetApplicationAnswers(answerSvc)
	// One coordinator holds applications waiting for a required answer, for
	// AI Apply and the Automation Bot. No tab survives a restart, so live
	// waits left by the previous process become deferred requests.
	inputStore := &applicationinput.Store{DB: database}
	if n, err := inputStore.ReleaseAllLive(shutdownCtx); err != nil {
		log.Error().Err(err).Msg("application input: could not release live waits from the previous run")
	} else if n > 0 {
		log.Info().Int64("released", n).Msg("application input: live waits from the previous run are now deferred")
	}
	if n, err := inputStore.ReconcileRecordedSubmissions(shutdownCtx); err != nil {
		log.Error().Err(err).Msg("application input: could not reconcile submitted applications")
	} else if n > 0 {
		log.Info().Int("closed_links", n).Msg("application input: reconciled submitted applications")
	}
	inputCoord := applicationinput.NewCoordinator(inputStore, answerSvc, cfgStore)
	inputCoord.Capacity = bot.BrowserWorkersPerUser
	botMgr.SetApplicationInput(inputCoord)
	// After a profile save's free recheck, answer remaining saved questions in
	// the background on the user's own credits, within the daily cap.
	answerSvc.AfterRecheck = func(userID string) {
		if _, err := botMgr.BackgroundAnswer(shutdownCtx, userID); err != nil && shutdownCtx.Err() == nil {
			log.Warn().Err(err).Str("user_id", userID).Msg("background answering stopped")
		}
	}

	botMgr.SetSessionQuota(quotaSvc)
	botMgr.SetLLMQuota(quotaSvc)
	botMgr.SetLLMBilling(policyStore, catalog, usageLedger)
	pageStore := jobpage.NewSQLStore(database)
	botMgr.SetJobPageReading(pageStore)

	const marketDir = "resume_markets"
	if n := countYAMLFiles(marketDir); n == 0 {
		log.Warn().Str("dir", marketDir).Msg("resume markets missing — Default market and Generate presets will be empty; ship resume_markets/ with the binary or rebuild the Docker image")
	} else {
		log.Info().Str("dir", marketDir).Int("markets", n).Msg("resume markets loaded from disk")
	}

	docStorageRoot := os.Getenv("JOBIFAI_DOCUMENTS_STORAGE")
	if docStorageRoot == "" {
		docStorageRoot = filepath.Join("data", "user_documents")
	}
	docBlobs, err := documents.NewLocalBlobStore(docStorageRoot)
	if err != nil {
		log.Fatal().Err(err).Str("root", docStorageRoot).Msg("document blob storage")
	}
	docStore := documents.NewStore(database)
	// Create resource service early so it can be wired into docSvc.Biller.
	resourceSvc := resource.NewService(database, cfgStore, quotaSvc, quotaSvc.LoadDefaults)
	docSvc := &documents.Service{
		Store:     docStore,
		Blobs:     docBlobs,
		Renderer:  renderer,
		MarketDir: marketDir,
		StylesDir: documents.StylesDirRelative,
		LoadProfile: func(userID string) (*domain.ResumeProfile, error) {
			var p domain.ResumeProfile
			if err := cfgStore.Get(userID, "resume_profile", &p); errors.Is(err, domain.ErrNotFound) {
				return nil, nil
			} else if err != nil {
				return nil, err
			}
			return &p, nil
		},
		DefaultsMeta: func(userID string) (documents.DefaultsMeta, error) {
			var m documents.DefaultsMeta
			if err := cfgStore.Get(userID, "document_defaults_meta", &m); errors.Is(err, domain.ErrNotFound) {
				return documents.DefaultsMeta{}, nil
			} else if err != nil {
				return documents.DefaultsMeta{}, err
			}
			return documents.CoalesceDefaultsMeta(m), nil
		},
		SaveDefaultsMeta: func(userID string, m documents.DefaultsMeta) error {
			return cfgStore.Set(userID, "document_defaults_meta", m)
		},
	}
	log.Info().Str("root", docStorageRoot).Msg("document storage (local; transitional — plan durable object storage for production scale)")
	retentionCoord := &retention.ActivityCoordinator{}
	docSvc.WorkGuard = retentionCoord
	docSvc.Metrics = &documents.ServiceMetrics{}
	docSvc.Biller = resourceSvc
	docSvc.ServerWork = resourceSvc
	botMgr.SetDocuments(docSvc)
	botMgr.SetSubmitWorkGuard(retentionCoord)
	retentionSvc := &retention.Service{
		DB:       database,
		Config:   cfgStore,
		Root:     ".",
		Blobs:    docBlobs,
		Activity: retentionCoord,
	}
	botMgr.SetRetention(retentionSvc)
	botMgr.SetLLMReuse(llmReuseStore)
	botMgr.SetUserTypeChecker(userTypeChecker)
	botMgr.SetBrowserMeter(resourceSvc)

	// ── Router ──────────────────────────────────────────────────────────
	rawAppBaseURL := os.Getenv("APP_BASE_URL")
	appBaseURL, appURLErr := handler.NormalizeAndValidateURL(rawAppBaseURL)
	if appURLErr != nil {
		log.Warn().Err(appURLErr).Str("url", rawAppBaseURL).Msg("invalid APP_BASE_URL — ignoring environment value")
		appBaseURL = ""
	}
	handler.BootstrapPublicAppURL(cfgStore, appBaseURL)
	svc := &handler.Services{
		StartedAt:            time.Now(),
		DB:                   database,
		Config:               cfgStore,
		Secrets:              secretsStore,
		Extractor:            extractor,
		Tailor:               tailor,
		Renderer:             renderer,
		BrowserMgr:           browserMgr,
		SessionStore:         sessionStore,
		Logs:                 logBroadcaster,
		Bot:                  botMgr,
		MarketDir:            marketDir,
		StylesDir:            documents.StylesDirRelative,
		FileToText:           resume.TextFromReader,
		FetchJobPage:         resume.FetchJobPage,
		FetchJobLocation:     scraper.FetchJobLocation,
		JobPages:             pageStore,
		QuestionCatalog:      &questions.Store{DB: database},
		FetchVerifiedJobPage: botMgr.FetchJobPage,
		ReadJobPage:          botMgr.ReadJobPage,
		ApplicationAnswers:   answerSvc,
		ApplicationInput:     inputCoord,
		MarketLoader: func(path, yamlFile string) (*domain.ResumeMarket, error) {
			m, err := resume.LoadMarket(path)
			if err != nil {
				return nil, err
			}
			return &domain.ResumeMarket{
				Name: m.Name, YAMLFile: yamlFile, HasCSS: m.CSSFile != "",
				Locale: m.Locale, DocumentLanguage: m.DocumentLanguage,
				RegionGroup: m.RegionGroup, PageSize: m.PageSize,
			}, nil
		},
		MarketPrefixLookup: func(marketDir, name, section string) string {
			m := resume.LoadMarketByName(marketDir, name)
			if m == nil {
				return ""
			}
			switch section {
			case "resume":
				return m.ResumePrompt
			case "tailored":
				return m.TailoredPrompt
			case "cover":
				return m.CoverLetterPrompt
			}
			return ""
		},
		MarketCSSFileLookup: func(marketDir, name string) string {
			m := resume.LoadMarketByName(marketDir, name)
			if m == nil {
				return ""
			}
			return m.CSSFile
		},
		Users:        userStore,
		TokenManager: tokenManager,
		Google:       googleHandler,
		UsageStore:   &usageStoreAdapter{s: usageStore},
		Quota:        quotaSvc,
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
		LLMFactory: func(userID string) (handler.ResumeExtractor, handler.ResumeTailor) {
			e, t, _, _, _ := buildLLMDeps(userID, userTypeChecker, cfgStore, secretsStore, usageStore.For(userID), quotaSvc, usageLedger, policyStore, catalog, llmReuseStore)
			return e, t
		},
		EvaluatorFactory: func(userID string) handler.JobEvaluator {
			_, _, _, client, _ := buildLLMDeps(userID, userTypeChecker, cfgStore, secretsStore, usageStore.For(userID), quotaSvc, usageLedger, policyStore, catalog, llmReuseStore)
			if client == nil {
				return nil
			}
			isAdmin, isTester := userTypeChecker(userID)
			gs := config.ResolveOperationalSettings(cfgStore, userID, isAdmin || isTester)
			scoreC, err := taskApply(client, gs, policyStore, catalog, "scoring")
			if err != nil {
				return nil
			}
			return resume.NewScorer(scoreC)
		},
		HalalCheckerFactory: func(userID string) handler.JobHalalChecker {
			_, _, _, client, _ := buildLLMDeps(userID, userTypeChecker, cfgStore, secretsStore, usageStore.For(userID), quotaSvc, usageLedger, policyStore, catalog, llmReuseStore)
			if client == nil {
				return nil
			}
			isAdmin, isTester := userTypeChecker(userID)
			gs := config.ResolveOperationalSettings(cfgStore, userID, isAdmin || isTester)
			halalC, err := taskApply(client, gs, policyStore, catalog, "halal")
			if err != nil {
				return nil
			}
			return resume.NewHalalChecker(halalC)
		},
		Documents:       docSvc,
		Retention:       retentionSvc,
		BotRunLogs:      runLogSink,
		LLMReuseMetrics: llmReuseStore,
		Resource:        resourceSvc,
		AppBaseURL:      appBaseURL,
		QuestionAnswererFactory: func(userID string) handler.JobQuestionAnswerer {
			_, _, _, client, _ := buildLLMDeps(userID, userTypeChecker, cfgStore, secretsStore, usageStore.For(userID), quotaSvc, usageLedger, policyStore, catalog, llmReuseStore)
			if client == nil {
				return nil
			}
			isAdmin, isTester := userTypeChecker(userID)
			gs := config.ResolveOperationalSettings(cfgStore, userID, isAdmin || isTester)
			qC, err := taskApply(client, gs, policyStore, catalog, "questions")
			if err != nil {
				return nil
			}
			return resume.NewQuestionAnswerer(qC)
		},
		SalaryResearcherFactory: func(userID string) handler.JobSalaryResearcher {
			_, _, _, client, _ := buildLLMDeps(userID, userTypeChecker, cfgStore, secretsStore, usageStore.For(userID), quotaSvc, usageLedger, policyStore, catalog, llmReuseStore)
			if client == nil {
				return nil
			}
			isAdmin, isTester := userTypeChecker(userID)
			gs := config.ResolveOperationalSettings(cfgStore, userID, isAdmin || isTester)
			salaryC, err := taskApply(client, gs, policyStore, catalog, "salary_research")
			if err != nil {
				return nil
			}
			return resume.NewSalaryResearcher(salaryC)
		},
		LLMConnectionTester: func(ctx context.Context, userID string) (string, string, int64, error) {
			_, _, _, client, _ := buildLLMDeps(userID, userTypeChecker, cfgStore, secretsStore, usageStore.For(userID), quotaSvc, usageLedger, policyStore, catalog, llmReuseStore)
			if client == nil {
				return "", "", 0, errors.New("no API key configured")
			}
			return client.TestConnection(ctx)
		},
	}
	router := handler.NewRouter(svc)

	// ── HTTP server ─────────────────────────────────────────────────────
	srv := &http.Server{
		Addr:         *addr,
		Handler:      router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	// ── Background: sweep expired verification tokens daily ─────────────
	go func() {
		if err := (&questions.Store{DB: database}).PruneTraining(shutdownCtx); err != nil {
			log.Warn().Err(err).Msg("training retention sweep failed")
		}
		if err := pageStore.PurgePrivateCaptures(shutdownCtx); err != nil {
			log.Error().Err(err).Msg("purge expired page captures")
		}
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := (&questions.Store{DB: database}).PruneTraining(shutdownCtx); err != nil {
					log.Warn().Err(err).Msg("training retention sweep failed")
				}
				if err := pageStore.PurgePrivateCaptures(shutdownCtx); err != nil {
					log.Error().Err(err).Msg("purge expired page captures")
				}
				if _, err := auth.SweepExpiredVerificationTokens(database); err != nil {
					log.Error().Err(err).Msg("sweep verification tokens")
				}
				botMgr.StartBackgroundAnswerAll(shutdownCtx)
			case <-shutdownCtx.Done():
				return
			}
		}
	}()

	go func() {
		log.Info().Str("addr", *addr).Msg("jobifai server starting")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal().Err(err).Msg("server error")
		}
	}()

	// ── Graceful shutdown ───────────────────────────────────────────────
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Info().Msg("")
	log.Info().Msg("shutting down...")
	shutdownCancel() // signal background goroutines (e.g. SubmitNow) to stop
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Error().Err(err).Msg("graceful shutdown failed")
	}
	// Rechecks are atomic and idempotent; waiting only avoids cutting one
	// off mid-write. The next save repeats any recheck that did not finish.
	if !answerSvc.WaitForRechecks(ctx) {
		log.Warn().Msg("application answer rechecks still running at shutdown")
	}
	if !botMgr.WaitForBackgroundAnswering(ctx) {
		log.Warn().Msg("nightly background answering still running at shutdown")
	}
	log.Info().Msg("bye")
}

// noPersonalKey is a checker that always denies personal-key lookup (used for system/startup calls).
func noPersonalKey(_ string) (bool, bool) { return false, false }

// buildLLMDeps returns an Extractor, Tailor, PDFRenderer, raw LLM client, and a bool indicating
// whether a personal provider key was used. Extractor/Tailor/Client are nil if no API key is saved.
// checker reports (isAdmin, isTester) for userID; pass noPersonalKey for system/startup calls.
func buildLLMDeps(userID string, checker func(string) (bool, bool), cfgStore *config.Store, secrets *config.SecretsStore, tracker *llm.UsageTracker, quotaGuard quota.LLMGuard, ledger *usage.Ledger, policyStore *llmpolicy.Store, catalog *pricing.Catalog, reuseStore *llmreuse.Store) (handler.ResumeExtractor, handler.ResumeTailor, handler.ResumeRenderer, *llm.Client, bool) {
	renderer := resume.NewPDFRenderer("resume_style")

	isAdmin, isTester := checker(userID)
	allowPersonal := isAdmin || isTester
	gs := config.ResolveOperationalSettings(cfgStore, userID, allowPersonal)
	// Single-pass: enforce consistency and resolve the credential atomically so that
	// gs.LLM and the API key are always derived from the same UseProxy probe.
	apiKey, isPersonal, err := config.ResolveEffectiveLLMKey(cfgStore, secrets, userID, allowPersonal, &gs)
	if err != nil || apiKey == "" {
		return nil, nil, renderer, nil, false
	}

	client := llm.New(gs.LLM, apiKey).WithUserID(userID).WithPersonalProvider(isPersonal)
	if tracker != nil {
		client = client.WithTracker(tracker)
	}
	if quotaGuard != nil && userID != "" && userID != "__default__" {
		client = client.WithQuota(quotaGuard, userID)
	}
	if ledger != nil {
		client = client.WithBilling(llm.BillingHooks{Ledger: ledger})
	}
	if reuseStore != nil {
		client = client.WithReuse(&llm.ReuseCoordinator{Store: reuseStore})
	}
	extractC := taskApplyWithFallback(client, gs, policyStore, catalog, domain.TaskResumeExtract, userID)
	tailorC := taskApplyWithFallback(client, gs, policyStore, catalog, "tailoring", userID)
	coverC := taskApplyWithFallback(client, gs, policyStore, catalog, "cover_letter", userID)
	formAnswerC := taskApplyWithFallback(client, gs, policyStore, catalog, domain.TaskFormAnswer, userID)
	formVisionC := taskApplyWithFallback(client, gs, policyStore, catalog, domain.TaskFormVision, userID)
	tailor := resume.NewTailor(tailorC, coverC, formAnswerC, formVisionC)
	return resume.NewExtractor(extractC), tailor, renderer, client, isPersonal
}

// taskApplyWithFallback uses the base client for legacy/user misconfiguration only.
// Invalid approved system policies fail loudly (HTTP handlers may still fall back to base).
func taskApplyWithFallback(base *llm.Client, gs domain.GeneralSettings, policyStore *llmpolicy.Store, catalog *pricing.Catalog, task, userID string) *llm.Client {
	c, err := taskApply(base, gs, policyStore, catalog, task)
	if err != nil {
		if errors.Is(err, llmpolicy.ErrApprovedPolicy) {
			log.Error().Err(err).Str("event", "approved_task_policy_invalid").Str("user_id", userID).Str("task", task).
				Msg("approved task policy invalid; refusing task override (using base client for this request)")
		} else {
			log.Error().Err(err).Str("user_id", userID).Str("task", task).Msg("task model resolution failed; using base LLM client")
		}
		return base
	}
	if c == nil {
		return base
	}
	return c
}

func taskApply(base *llm.Client, gs domain.GeneralSettings, policyStore *llmpolicy.Store, catalog *pricing.Catalog, task string) (*llm.Client, error) {
	var pol *domain.TaskModelPolicyRow
	if policyStore != nil {
		p, err := policyStore.ApprovedPolicy(task)
		if err != nil {
			return nil, err
		}
		pol = p
	}
	return llmpolicy.ApplyTask(base, gs.LLM, gs.LLM.TaskModels, pol, catalog, task)
}

// usageStoreAdapter adapts *llm.UserUsageStore to the handler.UsageStore interface.
type usageStoreAdapter struct{ s *llm.UserUsageStore }

func (a *usageStoreAdapter) Session(userID string) domain.SessionUsage {
	snap := a.s.For(userID).Snapshot()
	return domain.SessionUsage{
		InputTokens:  snap.InputTokens,
		OutputTokens: snap.OutputTokens,
		Calls:        snap.Calls,
	}
}

// buildEmailSender is replaced by handler.NewDynamicEmailSender, which
// resolves SMTP configuration on every send so admin changes take effect
// without restart. This function has been removed.

func countYAMLFiles(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".yaml" {
			n++
		}
	}
	return n
}
