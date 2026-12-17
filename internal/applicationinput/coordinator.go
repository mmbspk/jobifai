package applicationinput

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/domain"
)

// Answers is the existing review confirmation path. Saving an answer and
// resolving its request commit together.
type Answers interface {
	ConfirmWithin(ctx context.Context, userID, reviewID string, request domain.ApplicationAnswerConfirmation, within func(*sql.Tx) error) (domain.ApplicationAnswersView, error)
}

// SettingsStore reads and writes per-user settings.
type SettingsStore interface {
	Get(userID, key string, dst any) error
	Set(userID, key string, src any) error
}

// Outcome is how a held application continues.
type Outcome int

const (
	// Resume: every request was answered; re-check the application and continue.
	Resume Outcome = iota
	// Deferred: the application is released and keeps its deferred requests.
	Deferred
	// Skipped: the candidate chose to skip this application.
	Skipped
)

// Release reasons, for logs and messages. They never contain answers.
const (
	ReasonAnswered = "answered"
	ReasonTimeout  = "timeout"
	ReasonLater    = "later"
	ReasonSkipped  = "skipped"
	ReasonStopped  = "stopped"
	ReasonCapacity = "capacity"
	ReasonNotLive  = "not_live"
)

// WaitRequest describes one application blocked by required questions.
type WaitRequest struct {
	UserID string
	Job    JobRef
	Items  []Item
	// Live holds the application's tab for the response window when a slot
	// is free. False only records deferred requests.
	Live bool
}

type WaitResult struct {
	Outcome    Outcome
	Reason     string
	RequestIDs []string
}

type decision struct {
	requestID string
	kind      string
}

type waiter struct {
	userID    string
	requests  map[string]bool
	decisions chan decision
}

// Coordinator holds live waits in memory and persists every request first.
// One coordinator serves AI Apply and the Automation Bot.
type Coordinator struct {
	Store    *Store
	Answers  Answers
	Settings SettingsStore
	// Capacity bounds live waits per user by browser workers; 0 means only
	// the user's max_waiting setting applies.
	Capacity int

	// window overrides the response window in tests.
	window time.Duration
	// Tests can drive staggered deadlines without sleeping.
	deadlineTimer func(time.Time) (<-chan time.Time, func())

	mu      sync.Mutex
	waiters map[string]map[*waiter]bool // request ID
	byUser  map[string]map[*waiter]bool
	live    map[string]int
	changed map[string]chan struct{}
}

func NewCoordinator(store *Store, answers Answers, settings SettingsStore) *Coordinator {
	return &Coordinator{Store: store, Answers: answers, Settings: settings}
}

// LoadSettings returns the user's settings, or the defaults.
func (c *Coordinator) LoadSettings(userID string) domain.ApplicationInputSettings {
	var s domain.ApplicationInputSettings
	if c.Settings == nil {
		return domain.DefaultApplicationInputSettings()
	}
	if err := c.Settings.Get(userID, domain.ApplicationInputSettingsKey, &s); err != nil {
		return domain.DefaultApplicationInputSettings()
	}
	return s.Normalized()
}

// SaveSettings validates and stores the user's settings.
func (c *Coordinator) SaveSettings(userID string, s domain.ApplicationInputSettings) (domain.ApplicationInputSettings, error) {
	if err := s.Validate(); err != nil {
		return s, err
	}
	if c.Settings == nil {
		return s, errors.New("application input settings unavailable")
	}
	if err := c.Settings.Set(userID, domain.ApplicationInputSettingsKey, s); err != nil {
		return s, err
	}
	c.notify(userID)
	return s, nil
}

func (c *Coordinator) ceiling(userID string) int {
	limit := c.LoadSettings(userID).MaxWaiting
	if c.Capacity > 0 && c.Capacity < limit {
		limit = c.Capacity
	}
	return limit
}

func (c *Coordinator) init() {
	if c.waiters == nil {
		c.waiters = map[string]map[*waiter]bool{}
		c.byUser = map[string]map[*waiter]bool{}
		c.live = map[string]int{}
		c.changed = map[string]chan struct{}{}
	}
}

// notify wakes intake waiters for userID. Caller must not hold c.mu.
func (c *Coordinator) notify(userID string) {
	c.mu.Lock()
	c.init()
	if ch := c.changed[userID]; ch != nil {
		close(ch)
		delete(c.changed, userID)
	}
	c.mu.Unlock()
}

// IntakePaused reports whether the user's live waits reached the ceiling.
func (c *Coordinator) IntakePaused(userID string) bool {
	limit := c.ceiling(userID)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	return c.live[userID] >= limit
}

// LiveCount returns the user's live waiting applications.
func (c *Coordinator) LiveCount(userID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	return c.live[userID]
}

// AwaitIntake blocks a new application while the user's live waits are at
// the ceiling. Running work, timers and answers continue; intake resumes as
// soon as an answer, timeout or release frees a slot.
func (c *Coordinator) AwaitIntake(ctx context.Context, userID string) error {
	var resumeBudget func()
	defer func() {
		if resumeBudget != nil {
			resumeBudget()
		}
	}()
	for {
		limit := c.ceiling(userID)
		c.mu.Lock()
		c.init()
		if c.live[userID] < limit {
			c.mu.Unlock()
			return nil
		}
		ch := c.changed[userID]
		if ch == nil {
			ch = make(chan struct{})
			c.changed[userID] = ch
		}
		c.mu.Unlock()
		if resumeBudget == nil {
			resumeBudget = pauseBudget(ctx)
			log.Info().Str("user_id", userID).Msg("application input: intake paused at the waiting ceiling")
		}
		recheck := time.NewTimer(30 * time.Second)
		select {
		case <-ch:
		case <-ctx.Done():
			recheck.Stop()
			return ctx.Err()
		case <-recheck.C:
			// Re-read settings in case the ceiling was raised.
		}
		recheck.Stop()
	}
}

type observerKey struct{}
type noLiveKey struct{}

// Observer is told when an application starts and stops waiting.
type Observer func(requestID string, waiting bool)

// WithObserver attaches an observer for waits started under ctx.
func WithObserver(ctx context.Context, fn Observer) context.Context {
	return context.WithValue(ctx, observerKey{}, fn)
}

// WithoutLiveWait records requests without holding a tab, for callers that
// cannot keep an application open (for example a synchronous HTTP request).
func WithoutLiveWait(ctx context.Context) context.Context {
	return context.WithValue(ctx, noLiveKey{}, true)
}

func (c *Coordinator) reserve(userID string) bool {
	limit := c.ceiling(userID)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	if c.live[userID] >= limit {
		return false
	}
	c.live[userID]++
	return true
}

func (c *Coordinator) unreserve(userID string) {
	c.mu.Lock()
	c.init()
	if c.live[userID] > 0 {
		c.live[userID]--
	}
	if ch := c.changed[userID]; ch != nil {
		close(ch)
		delete(c.changed, userID)
	}
	c.mu.Unlock()
}

func (c *Coordinator) register(w *waiter) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	for id := range w.requests {
		if c.waiters[id] == nil {
			c.waiters[id] = map[*waiter]bool{}
		}
		c.waiters[id][w] = true
	}
	if c.byUser[w.userID] == nil {
		c.byUser[w.userID] = map[*waiter]bool{}
	}
	c.byUser[w.userID][w] = true
}

func (c *Coordinator) unregister(w *waiter) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range w.requests {
		delete(c.waiters[id], w)
		if len(c.waiters[id]) == 0 {
			delete(c.waiters, id)
		}
	}
	delete(c.byUser[w.userID], w)
	if len(c.byUser[w.userID]) == 0 {
		delete(c.byUser, w.userID)
	}
}

func (c *Coordinator) deliver(requestID, kind string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	for w := range c.waiters[requestID] {
		select {
		case w.decisions <- decision{requestID: requestID, kind: kind}:
		default:
		}
	}
}

// Await persists the application's requests and, when a slot is free, holds
// the application until every request is answered, the response window ends,
// the candidate releases it, or ctx ends. No model is called while waiting.
func (c *Coordinator) Await(ctx context.Context, req WaitRequest) (WaitResult, error) {
	if c == nil || c.Store == nil || len(req.Items) == 0 {
		return WaitResult{Outcome: Deferred, Reason: ReasonNotLive}, errors.New("application input unavailable")
	}
	settings := c.LoadSettings(req.UserID)
	live := req.Live && ctx.Value(noLiveKey{}) == nil && ctx.Err() == nil
	reserved := live && c.reserve(req.UserID)
	window := time.Duration(settings.ResponseMinutes) * time.Minute
	if c.window > 0 {
		window = c.window
	}
	deadline := c.Store.now().Add(window)
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	ids, err := c.Store.Open(persistCtx, req.UserID, req.Items, req.Job, reserved, deadline)
	cancel()
	if err != nil {
		if reserved {
			c.unreserve(req.UserID)
		}
		return WaitResult{Outcome: Deferred, Reason: ReasonNotLive}, err
	}
	result := WaitResult{Outcome: Deferred, RequestIDs: ids, Reason: ReasonNotLive}
	if !reserved {
		if live {
			result.Reason = ReasonCapacity
		}
		return result, nil
	}
	w := &waiter{userID: req.UserID, requests: map[string]bool{}, decisions: make(chan decision, 4*len(ids)+4)}
	for _, id := range ids {
		w.requests[id] = true
	}
	c.register(w)
	defer func() {
		c.unregister(w)
		c.unreserve(req.UserID)
	}()
	resumeBudget := pauseBudget(ctx)
	defer resumeBudget()
	observer, _ := ctx.Value(observerKey{}).(Observer)
	if observer != nil {
		observer(ids[0], true)
		defer observer(ids[0], false)
	}
	log.Info().Str("user_id", req.UserID).Str("job_id", req.Job.JobID).Int("requests", len(ids)).Str("deadline", deadline.Format(time.RFC3339)).Msg("application input: application waiting for the candidate")

	pending := map[string]bool{}
	for _, id := range ids {
		pending[id] = true
	}
	// An answer saved before registration has no waiter to deliver to.
	if answered, err := c.Store.answered(ctx, req.UserID, ids); err == nil {
		for id, ok := range answered {
			if ok {
				delete(pending, id)
			}
		}
	}
	var timeout <-chan time.Time
	if c.deadlineTimer != nil {
		ch, stop := c.deadlineTimer(deadline)
		defer stop()
		timeout = ch
	} else {
		timer := time.NewTimer(deadline.Sub(c.Store.now()))
		defer timer.Stop()
		timeout = timer.C
	}
	reason := ReasonAnswered
	for len(pending) > 0 && reason == ReasonAnswered {
		select {
		case d := <-w.decisions:
			switch d.kind {
			case ReasonAnswered:
				delete(pending, d.requestID)
			default:
				reason = d.kind
			}
		case <-timeout:
			reason = ReasonTimeout
		case <-ctx.Done():
			reason = ReasonStopped
		}
	}
	releaseCtx, cancelRelease := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelRelease()
	// A timer that raced a saved answer still resumes; a candidate release,
	// stop or logout never does.
	allowResume := ctx.Err() == nil && (reason == ReasonAnswered || reason == ReasonTimeout)
	resumed, err := c.Store.release(releaseCtx, req.UserID, req.Job.JobID, ids, allowResume)
	if err != nil {
		log.Error().Err(err).Str("user_id", req.UserID).Str("job_id", req.Job.JobID).Msg("application input: could not release a live hold")
		return result, err
	}
	switch {
	case resumed:
		result.Outcome, result.Reason = Resume, ReasonAnswered
	case reason == ReasonSkipped:
		result.Outcome, result.Reason = Skipped, ReasonSkipped
	default:
		if reason == ReasonAnswered {
			reason = ReasonStopped
		}
		result.Outcome, result.Reason = Deferred, reason
	}
	log.Info().Str("user_id", req.UserID).Str("job_id", req.Job.JobID).Str("release", result.Reason).Msg("application input: live hold ended")
	return result, nil
}

// Resumed records that the held application passed its fresh checks.
func (c *Coordinator) Resumed(ctx context.Context, userID, jobID string, ids []string) error {
	return c.Store.Resumed(ctx, userID, jobID, ids)
}

// ReleaseUser ends every live hold for userID, for example on logout. The
// applications keep deferred requests.
func (c *Coordinator) ReleaseUser(userID string) {
	c.mu.Lock()
	c.init()
	var targets []*waiter
	for w := range c.byUser[userID] {
		targets = append(targets, w)
	}
	c.mu.Unlock()
	for _, w := range targets {
		select {
		case w.decisions <- decision{kind: ReasonStopped}:
		default:
		}
	}
}

// Summary is cheap: two indexed counts and an in-memory ceiling check.
func (c *Coordinator) Summary(ctx context.Context, userID string) (domain.ApplicationInputSummary, error) {
	waiting, deferred, err := c.Store.Counts(ctx, userID)
	return domain.ApplicationInputSummary{Waiting: waiting, Deferred: deferred, IntakePaused: c.IntakePaused(userID)}, err
}

func (c *Coordinator) List(ctx context.Context, userID string) ([]domain.ApplicationInputRequest, error) {
	items, err := c.Store.List(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i, r := range items {
		items[i].Group = answerGroup(userID, r)
		items[i].PermissionDecisions, err = permissionPreview(ctx, c.Store.DB, userID, r)
		if err != nil {
			return nil, err
		}
	}
	return items, nil
}

// AnswerRequest is the body of an answer.
type AnswerRequest struct {
	Group               *GroupTarget                      `json:"group,omitempty"`
	Selections          []string                          `json:"selections,omitempty"`
	PermissionDecisions []string                          `json:"permission_decisions,omitempty"`
	Answer              string                            `json:"answer"`
	Revision            int64                             `json:"revision"`
	Reuse               *domain.AnswerMeaningConfirmation `json:"reuse,omitempty"`
}

// Answer saves the answer through the review confirmation path. The request
// is resolved in the same transaction; a live application then resumes.
func (c *Coordinator) Answer(ctx context.Context, userID, id string, body AnswerRequest) (domain.ApplicationInputRequest, error) {
	current, err := c.Store.Get(ctx, userID, id)
	if err != nil {
		return current, err
	}
	if current.Revision != body.Revision {
		return current, ErrConflict
	}
	if body.Group != nil {
		body.Reuse, err = groupedConfirmation(userID, current, body)
		if err != nil {
			return current, err
		}
	}
	// Older clients may only remember the original employer shortcut.
	if body.Reuse != nil && body.Reuse.Meaning.PolicyVersion != 0 {
		original := domain.ConfirmedAnswerOriginal{Question: current.Question, Answer: body.Answer, Field: current.Field, Employer: current.EmployerScope}
		if current.Kind != domain.ApplicationInputPermission || !domain.ValidPermission(body.Reuse.Meaning, body.Reuse.Scope, original) {
			return current, ErrInvalidInput
		}
	} else if current.Kind == domain.ApplicationInputPermission && body.Reuse != nil {
		if body.Reuse.Meaning.Kind == "fact" {
			return current, fmt.Errorf("%w: a permission must be saved as a permission, not as general information", ErrInvalidInput)
		}
		if body.Reuse.Scope == "equivalent" {
			return current, fmt.Errorf("%w: a permission applies to this employer or this question only", ErrInvalidInput)
		}
		m := body.Reuse.Meaning
		decision := map[string]string{"Yes": "allow", "No": "decline"}[body.Answer]
		if current.VerificationMethod == domain.PrivacyMethod || current.VerificationMethod == "" || len(m.Methods) != 1 || m.Methods[0] != current.VerificationMethod || decision == "" || decision != m.Decision {
			return current, fmt.Errorf("%w: this decision cannot be remembered for that verification method", ErrInvalidInput)
		}
	}
	if c.Answers == nil {
		return current, errors.New("application answers unavailable")
	}
	var reviewRevision int64
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT review_revision FROM application_input_requests WHERE id=? AND user_id=?`, id, userID).Scan(&reviewRevision); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return current, domain.ErrNotFound
		}
		return current, err
	}
	confirmation := domain.ApplicationAnswerConfirmation{Answer: body.Answer, Revision: reviewRevision, Reuse: body.Reuse, AnswerOnly: body.Reuse == nil}
	var liveAtAnswer bool
	_, err = c.Answers.ConfirmWithin(ctx, userID, current.ReviewID, confirmation, func(tx *sql.Tx) error {
		if body.Group != nil {
			live, err := checkGroupLink(ctx, tx, userID, id, body.Group)
			if err != nil {
				return err
			}
			liveAtAnswer = live
		}
		if err := validateSelections(ctx, tx, userID, current, body); err != nil {
			return err
		}
		return c.Store.markAnswered(ctx, tx, userID, id, body.Revision)
	})
	if err != nil {
		return current, err
	}
	c.deliver(id, ReasonAnswered)
	log.Info().Str("user_id", userID).Str("request_id", id).Msg("application input: answer saved")
	out, err := c.Store.Get(ctx, userID, id)
	if body.Group != nil {
		out.LiveAtAnswer = &liveAtAnswer
	}
	return out, err
}

// ReviewConfirmed resumes waiting applications after the same review was
// confirmed in Settings.
func (c *Coordinator) ReviewConfirmed(ctx context.Context, userID, reviewID string) {
	id, err := c.Store.reviewAnswered(ctx, userID, reviewID)
	if err != nil {
		log.Warn().Err(err).Str("user_id", userID).Msg("application input: could not link a confirmed review")
		return
	}
	if id != "" {
		c.deliver(id, ReasonAnswered)
	}
}

// Later releases the request's live applications and keeps it deferred.
func (c *Coordinator) Later(ctx context.Context, userID, id string, revision int64) (domain.ApplicationInputRequest, error) {
	if err := c.Store.later(ctx, userID, id, revision); err != nil {
		return domain.ApplicationInputRequest{}, err
	}
	c.deliver(id, ReasonLater)
	return c.Store.Get(ctx, userID, id)
}

// Skip releases every linked application as skipped by the candidate.
func (c *Coordinator) Skip(ctx context.Context, userID, id string, revision int64) (domain.ApplicationInputRequest, error) {
	if err := c.Store.skip(ctx, userID, id, revision); err != nil {
		return domain.ApplicationInputRequest{}, err
	}
	c.deliver(id, ReasonSkipped)
	return c.Store.Get(ctx, userID, id)
}

// Retry queues each released job through the normal apply path.
func (c *Coordinator) Retry(ctx context.Context, userID, id string, revision int64, enqueue RetryFunc) (int, error) {
	return c.Store.retry(ctx, userID, id, revision, enqueue)
}
