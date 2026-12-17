// Package applicationinput coordinates required answers the candidate must
// give while an application waits. Requests link to the existing application
// answer reviews, which stay the only authority for saved answers. The store
// is durable; live browser holds exist only in the running process.
package applicationinput

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/jobpage"
)

var (
	// ErrConflict reports a stale revision or an action the current state does not allow.
	ErrConflict = domain.ErrApplicationAnswerConflict
	// ErrInvalidInput reports a malformed request body.
	ErrInvalidInput = errors.New("invalid application input request")
)

// Link states for one application blocked by a request.
const (
	linkWaiting   = "waiting"  // live: this application's tab is held
	linkDeferred  = "deferred" // released, still unanswered
	linkAnswered  = "answered" // released, answer saved, ready for retry
	linkResumed   = "resumed"  // the held application continued with the answer
	linkSkipped   = "skipped"
	linkRetried   = "retried"
	linkSubmitted = "submitted" // the listing reached a confirmed terminal outcome
)

// Item is one required question an application is blocked by.
type Item struct {
	ReviewID        string
	Kind            domain.ApplicationInputKind
	Question        string
	Reason          string
	Field           *domain.ApplicationAnswerField
	Country         string
	EmployerScope   string
	Platform        string
	TopicID         string
	ProfileRevision string
}

// JobRef identifies the blocked application.
type JobRef struct {
	JobID     string
	AttemptID string
	Title     string
	Employer  string
	Link      string
	Source    string
	Platform  string
}

// Store persists requests and their linked applications. Every query is
// scoped by user_id.
type Store struct {
	DB  *sql.DB
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	if s == nil || s.DB == nil {
		return errors.New("application input unavailable")
	}
	for retry := 0; ; retry++ {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		err = fn(tx)
		if err == nil {
			err = tx.Commit()
		}
		_ = tx.Rollback()
		if !appdb.IsSQLiteBusy(err) || retry == 4 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(20*(1<<retry)) * time.Millisecond):
		}
	}
}

func clean(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) > limit {
		s = s[:limit]
	}
	return s
}

// link records that job is blocked by item and returns the request ID. An
// open request for the same review is reused, so equivalent questions in a
// compatible scope (one review group) are asked once.
func (s *Store) link(ctx context.Context, tx *sql.Tx, userID string, item Item, job JobRef, live bool, deadline time.Time) (string, error) {
	if userID == "" || item.ReviewID == "" || job.JobID == "" || strings.TrimSpace(item.Question) == "" {
		return "", ErrInvalidInput
	}
	fieldJSON := ""
	if item.Field != nil {
		if err := item.Field.Validate(); err != nil {
			return "", err
		}
		raw, err := json.Marshal(item.Field)
		if err != nil {
			return "", err
		}
		fieldJSON = string(raw)
	}
	now := stamp(s.now())
	var reviewRevision int64
	if err := tx.QueryRowContext(ctx, `SELECT revision FROM application_answer_reviews WHERE id=? AND user_id=?`, item.ReviewID, userID).Scan(&reviewRevision); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", domain.ErrNotFound
		}
		return "", err
	}
	var id, oldField string
	var alreadyLinked bool
	err := tx.QueryRowContext(ctx, `SELECT id,field_json,EXISTS(SELECT 1 FROM application_input_jobs j WHERE j.request_id=q.id AND j.user_id=q.user_id AND j.job_id=?) FROM application_input_requests q WHERE user_id=? AND review_id=? AND closed_at IS NULL AND state IN ('waiting','deferred')`, job.JobID, userID, item.ReviewID).Scan(&id, &oldField, &alreadyLinked)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id = uuid.NewString()
		_, err = tx.ExecContext(ctx, `INSERT INTO application_input_requests(id,user_id,review_id,kind,state,question,reason,field_json,country,employer_scope,platform,topic_id,review_revision,profile_revision,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,?,?)`,
			id, userID, item.ReviewID, string(item.Kind), string(domain.ApplicationInputDeferred), clean(item.Question, 2000), clean(item.Reason, 500), fieldJSON, clean(item.Country, 120), clean(item.EmployerScope, 240), clean(item.Platform, 40), clean(item.TopicID, 80), reviewRevision, item.ProfileRevision, now, now)
		if err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	default:
		// The current control's choices replace the saved ones. A changed
		// control is a new question for anyone holding the old revision.
		bump := 0
		// A new linked job changes the set the candidate is answering for.
		if !alreadyLinked || oldField != fieldJSON {
			bump = 1
		}
		if _, err := tx.ExecContext(ctx, `UPDATE application_input_requests SET question=?,reason=?,field_json=?,review_revision=?,profile_revision=?,revision=revision+?,updated_at=? WHERE id=? AND user_id=?`,
			clean(item.Question, 2000), clean(item.Reason, 500), fieldJSON, reviewRevision, item.ProfileRevision, bump, now, id, userID); err != nil {
			return "", err
		}
	}
	state, liveFlag, deadlineValue := linkDeferred, 0, any(nil)
	if live {
		state, liveFlag, deadlineValue = linkWaiting, 1, stamp(deadline)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO application_input_jobs(request_id,user_id,job_id,attempt_id,title,employer,link,source,platform,state,live,deadline,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(request_id,job_id) DO UPDATE SET attempt_id=excluded.attempt_id,title=excluded.title,employer=excluded.employer,link=excluded.link,source=excluded.source,platform=excluded.platform,state=excluded.state,live=excluded.live,deadline=excluded.deadline,updated_at=excluded.updated_at`,
		id, userID, job.JobID, job.AttemptID, clean(job.Title, 240), clean(job.Employer, 240), clean(job.Link, 2000), job.Source, job.Platform, state, liveFlag, deadlineValue, now, now); err != nil {
		return "", err
	}
	return id, refreshState(ctx, tx, userID, id, now)
}

// refreshState keeps an unanswered request waiting while any application
// holds its tab for it, and deferred otherwise.
func refreshState(ctx context.Context, tx *sql.Tx, userID, id, now string) error {
	_, err := tx.ExecContext(ctx, `UPDATE application_input_requests SET state=CASE WHEN EXISTS (SELECT 1 FROM application_input_jobs j WHERE j.request_id=application_input_requests.id AND j.user_id=application_input_requests.user_id AND j.live=1) THEN 'waiting' ELSE 'deferred' END,updated_at=? WHERE id=? AND user_id=? AND closed_at IS NULL AND state IN ('waiting','deferred')`, now, id, userID)
	return err
}

// Open persists every item for one application before anything is shown.
func (s *Store) Open(ctx context.Context, userID string, items []Item, job JobRef, live bool, deadline time.Time) ([]string, error) {
	var ids []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		ids = ids[:0]
		for _, item := range items {
			id, err := s.link(ctx, tx, userID, item, job, live, deadline)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	return ids, err
}

// answered reports, for each request, whether its answer has been saved.
func (s *Store) answered(ctx context.Context, userID string, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, id := range ids {
		var state string
		err := s.DB.QueryRowContext(ctx, `SELECT state FROM application_input_requests WHERE id=? AND user_id=?`, id, userID).Scan(&state)
		if err != nil {
			return nil, err
		}
		out[id] = state == string(domain.ApplicationInputAnswered)
	}
	return out, nil
}

// release ends one application's live hold. If every request was answered
// and resume is allowed, the hold resolves as resumed even when a timer or
// later choice raced the answer. It reports whether the application resumes.
func (s *Store) release(ctx context.Context, userID, jobID string, ids []string, allowResume bool) (bool, error) {
	resume := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := stamp(s.now())
		all := len(ids) > 0
		for _, id := range ids {
			var state string
			if err := tx.QueryRowContext(ctx, `SELECT state FROM application_input_requests WHERE id=? AND user_id=?`, id, userID).Scan(&state); err != nil {
				return err
			}
			all = all && state == string(domain.ApplicationInputAnswered)
		}
		resume = all && allowResume
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE application_input_jobs SET live=0,deadline=NULL,state=CASE WHEN (SELECT state FROM application_input_requests r WHERE r.id=application_input_jobs.request_id)='answered' THEN 'answered' WHEN state IN ('skipped','resumed','retried') THEN state ELSE 'deferred' END,updated_at=? WHERE request_id=? AND user_id=? AND job_id=?`, now, id, userID, jobID); err != nil {
				return err
			}
			if err := refreshState(ctx, tx, userID, id, now); err != nil {
				return err
			}
		}
		return nil
	})
	return resume, err
}

// Resumed records that the held application passed its checks and continued.
// A request is closed once no application is left waiting for it.
func (s *Store) Resumed(ctx context.Context, userID, jobID string, ids []string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := stamp(s.now())
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE application_input_jobs SET state='resumed',live=0,deadline=NULL,updated_at=? WHERE request_id=? AND user_id=? AND job_id=? AND state='answered'`, now, id, userID, jobID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE application_input_requests SET closed_at=?,updated_at=? WHERE id=? AND user_id=? AND state='answered' AND closed_at IS NULL AND NOT EXISTS (SELECT 1 FROM application_input_jobs j WHERE j.request_id=application_input_requests.id AND j.state IN ('waiting','deferred','answered'))`, now, now, id, userID); err != nil {
				return err
			}
		}
		return nil
	})
}

// listingKey identifies a platform listing across separately generated job IDs.
// Only verified listing URLs participate; titles, employers and raw URL text
// are not reliable identities for submission reconciliation.
func listingKey(platform, link string) string {
	target, _, err := jobpage.NormalizeTarget(jobpage.Target{Platform: platform, URL: link})
	if err != nil {
		return ""
	}
	return target.Platform + ":" + target.JobID
}

type submittedListing struct {
	userID string
	key    string
}

type submittedRequest struct {
	userID    string
	requestID string
}

// reconcileSubmittedTx closes actionable links for confirmed listings. A
// shared question remains open while another listing still needs it.
func (s *Store) reconcileSubmittedTx(ctx context.Context, tx *sql.Tx, listings map[submittedListing]bool) (int, error) {
	if len(listings) == 0 {
		return 0, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT j.request_id,j.user_id,j.job_id,j.platform,j.link FROM application_input_jobs j JOIN application_input_requests q ON q.id=j.request_id AND q.user_id=j.user_id WHERE q.closed_at IS NULL AND j.state IN ('waiting','deferred','answered')`)
	if err != nil {
		return 0, err
	}
	type linkRef struct{ requestID, userID, jobID string }
	var matches []linkRef
	for rows.Next() {
		var ref linkRef
		var platform, link string
		if err := rows.Scan(&ref.requestID, &ref.userID, &ref.jobID, &platform, &link); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if key := listingKey(platform, link); key != "" && listings[submittedListing{ref.userID, key}] {
			matches = append(matches, ref)
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return 0, err
	}
	now := stamp(s.now())
	affected := map[submittedRequest]bool{}
	for _, ref := range matches {
		if _, err := tx.ExecContext(ctx, `UPDATE application_input_jobs SET state=?,live=0,deadline=NULL,updated_at=? WHERE request_id=? AND user_id=? AND job_id=? AND state IN ('waiting','deferred','answered')`, linkSubmitted, now, ref.requestID, ref.userID, ref.jobID); err != nil {
			return 0, err
		}
		affected[submittedRequest{ref.userID, ref.requestID}] = true
	}
	for ref := range affected {
		if _, err := tx.ExecContext(ctx, `UPDATE application_input_requests SET closed_at=?,revision=revision+1,updated_at=? WHERE id=? AND user_id=? AND closed_at IS NULL AND NOT EXISTS (SELECT 1 FROM application_input_jobs j WHERE j.request_id=application_input_requests.id AND j.user_id=application_input_requests.user_id AND j.state IN ('waiting','deferred','answered'))`, now, now, ref.requestID, ref.userID); err != nil {
			return 0, err
		}
		if err := refreshState(ctx, tx, ref.userID, ref.requestID, now); err != nil {
			return 0, err
		}
	}
	return len(matches), nil
}

// ReconcileSubmitted removes retry offers after a confirmed submission or
// already-applied outcome, including cards from an earlier internal job ID.
func (s *Store) ReconcileSubmitted(ctx context.Context, userID, platform, link string) (int, error) {
	key := listingKey(platform, link)
	if userID == "" || key == "" {
		return 0, nil
	}
	var n int
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		n, err = s.reconcileSubmittedTx(ctx, tx, map[submittedListing]bool{{userID, key}: true})
		return err
	})
	return n, err
}

// ReconcileRecordedSubmissions repairs cards left open by older server builds.
// It runs after live holds are released during startup.
func (s *Store) ReconcileRecordedSubmissions(ctx context.Context) (int, error) {
	var n int
	err := s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT user_id,platform,link FROM jobs_applied
		 UNION ALL SELECT user_id,platform,url FROM apply_attempts WHERE outcome IN ('submitted_confirmed','already_applied')`)
		if err != nil {
			return err
		}
		listings := map[submittedListing]bool{}
		for rows.Next() {
			var userID, platform, link string
			if err := rows.Scan(&userID, &platform, &link); err != nil {
				_ = rows.Close()
				return err
			}
			if key := listingKey(platform, link); key != "" {
				listings[submittedListing{userID, key}] = true
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
		n, err = s.reconcileSubmittedTx(ctx, tx, listings)
		return err
	})
	return n, err
}

// ReleaseAllLive turns every live hold into a deferral. The server calls it
// at startup: no browser tab survives a restart.
func (s *Store) ReleaseAllLive(ctx context.Context) (int64, error) {
	var n int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := stamp(s.now())
		result, err := tx.ExecContext(ctx, `UPDATE application_input_jobs SET live=0,deadline=NULL,state=CASE WHEN (SELECT state FROM application_input_requests r WHERE r.id=application_input_jobs.request_id)='answered' THEN 'answered' ELSE 'deferred' END,updated_at=? WHERE live=1`, now)
		if err != nil {
			return err
		}
		n, _ = result.RowsAffected()
		_, err = tx.ExecContext(ctx, `UPDATE application_input_requests SET state='deferred',updated_at=? WHERE state='waiting' AND closed_at IS NULL`, now)
		return err
	})
	return n, err
}

// effectiveState shows a deferred request as answered once its review was
// resolved elsewhere, for example in Settings.
const effectiveState = `CASE WHEN q.state='deferred' AND r.lifecycle IN ('resolved','outdated') THEN 'answered' ELSE q.state END`

const requestColumns = `q.id,q.review_id,q.kind,` + effectiveState + `,q.question,q.reason,q.field_json,q.country,q.employer_scope,q.revision,q.created_at,q.updated_at,
 EXISTS (SELECT 1 FROM application_input_jobs j WHERE j.request_id=q.id AND j.user_id=q.user_id AND j.live=1),
 COALESCE((SELECT MIN(j.deadline) FROM application_input_jobs j WHERE j.request_id=q.id AND j.user_id=q.user_id AND j.live=1),''),
 COALESCE((SELECT e.evidence_json FROM application_answer_encounters e WHERE e.user_id=q.user_id AND e.review_id=q.review_id ORDER BY e.seq DESC LIMIT 1),'[]')
 FROM application_input_requests q LEFT JOIN application_answer_reviews r ON r.id=q.review_id AND r.user_id=q.user_id`

// maxEvidence bounds the saved-information quotes shown with a question.
const maxEvidence = 5

// Offer employer reuse only for an unqualified affirmative question with
// two literal choices. Other wording (including negation) remains answerable.
func verificationShortcut(r domain.ApplicationInputRequest) string {
	f := r.Field
	if r.Kind != domain.ApplicationInputPermission || f == nil || f.Truncated || f.HelpText != "" || f.Group != "" || (f.Type != "radio" && f.Type != "select") {
		return ""
	}
	if len(f.Options) != 2 || !(f.Options[0] == "Yes" && f.Options[1] == "No" || f.Options[0] == "No" && f.Options[1] == "Yes") {
		return ""
	}
	question := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.Question)), "?")
	for _, prefix := range []string{"do you consent to ", "do you agree to ", "do you authorize ", "do you authorise "} {
		if method, ok := strings.CutPrefix(question, prefix); ok {
			switch method {
			case "a reference check", "reference checks":
				return "reference_check"
			case "a background check", "background checks", "background screening":
				return "background_check"
			case "biometric verification", "facial verification":
				return "facial_biometrics"
			case "a government-issued id check", "government-issued id verification":
				return "identity_document"
			}
		}
	}
	return ""
}

func scanRequest(row interface{ Scan(...any) error }) (domain.ApplicationInputRequest, error) {
	var r domain.ApplicationInputRequest
	var kind, state, field, evidence string
	err := row.Scan(&r.ID, &r.ReviewID, &kind, &state, &r.Question, &r.Reason, &field, &r.Country, &r.EmployerScope, &r.Revision, &r.CreatedAt, &r.UpdatedAt, &r.Live, &r.Deadline, &evidence)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = domain.ErrNotFound
		}
		return r, err
	}
	r.Kind, r.State = domain.ApplicationInputKind(kind), domain.ApplicationInputState(state)
	if field != "" {
		var f domain.ApplicationAnswerField
		if err := json.Unmarshal([]byte(field), &f); err == nil {
			r.Field = &f
		}
	}
	r.VerificationMethod = verificationShortcut(r)
	var quotes []string
	if json.Unmarshal([]byte(evidence), &quotes) == nil {
		for _, quote := range quotes {
			if quote = clean(quote, 300); quote != "" && len(r.Evidence) < maxEvidence {
				r.Evidence = append(r.Evidence, quote)
			}
		}
	}
	if !r.Live {
		r.Deadline = ""
	} else if t, err := time.Parse(time.RFC3339Nano, r.Deadline); err == nil {
		r.Deadline = t.UTC().Format(time.RFC3339)
		left := int(math.Ceil(time.Until(t).Seconds()))
		if left < 0 {
			left = 0
		}
		r.SecondsLeft = &left
	}
	r.Jobs = []domain.ApplicationInputJob{}
	return r, nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) attachJobs(ctx context.Context, q queryer, userID string, items []domain.ApplicationInputRequest) error {
	for i := range items {
		rows, err := q.QueryContext(ctx, `SELECT job_id,title,employer,link,source FROM application_input_jobs WHERE request_id=? AND user_id=? AND state NOT IN ('resumed','retried','submitted') ORDER BY created_at,job_id LIMIT 50`, items[i].ID, userID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var j domain.ApplicationInputJob
			if err := rows.Scan(&j.JobID, &j.Title, &j.Employer, &j.Link, &j.Source); err != nil {
				_ = rows.Close()
				return err
			}
			items[i].Jobs = append(items[i].Jobs, j)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Get returns one request owned by userID, open or not.
func (s *Store) Get(ctx context.Context, userID, id string) (domain.ApplicationInputRequest, error) {
	r, err := scanRequest(s.DB.QueryRowContext(ctx, `SELECT `+requestColumns+` WHERE q.id=? AND q.user_id=?`, id, userID))
	if err != nil {
		return r, err
	}
	items := []domain.ApplicationInputRequest{r}
	err = s.attachJobs(ctx, s.DB, userID, items)
	return items[0], err
}

// List returns open requests, waiting first, bounded to 50.
func (s *Store) List(ctx context.Context, userID string) ([]domain.ApplicationInputRequest, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+requestColumns+` WHERE q.user_id=? AND q.closed_at IS NULL AND q.state IN ('waiting','deferred','answered') ORDER BY CASE q.state WHEN 'waiting' THEN 0 ELSE 1 END,q.updated_at DESC,q.id LIMIT ?`, userID, domain.MaxApplicationInputRequestsList)
	if err != nil {
		return nil, err
	}
	items := []domain.ApplicationInputRequest{}
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		items = append(items, r)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	return items, s.attachJobs(ctx, s.DB, userID, items)
}

// Counts returns open waiting and deferred requests, the ones blocking an
// application. Answered requests ready to retry are not counted.
func (s *Store) Counts(ctx context.Context, userID string) (waiting, deferred int, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN q.state='waiting' THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN q.state='deferred' AND COALESCE(r.lifecycle,'') NOT IN ('resolved','outdated') THEN 1 ELSE 0 END),0) FROM application_input_requests q LEFT JOIN application_answer_reviews r ON r.id=q.review_id AND r.user_id=q.user_id WHERE q.user_id=? AND q.closed_at IS NULL AND q.state IN ('waiting','deferred')`, userID).Scan(&waiting, &deferred)
	return waiting, deferred, err
}

// lockRequest reads a request's stored state inside tx and checks the
// caller's revision. A closed request accepts no further action.
func lockRequest(ctx context.Context, tx *sql.Tx, userID, id string, revision int64) (state, lifecycle string, err error) {
	var current int64
	var closed bool
	err = tx.QueryRowContext(ctx, `SELECT q.state,q.revision,COALESCE(r.lifecycle,''),q.closed_at IS NOT NULL FROM application_input_requests q LEFT JOIN application_answer_reviews r ON r.id=q.review_id AND r.user_id=q.user_id WHERE q.id=? AND q.user_id=?`, id, userID).Scan(&state, &current, &lifecycle, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", domain.ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	if current != revision || closed {
		return "", "", ErrConflict
	}
	return state, lifecycle, nil
}

// markAnswered records a saved answer inside the answer transaction.
func (s *Store) markAnswered(ctx context.Context, tx *sql.Tx, userID, id string, revision int64) error {
	now := stamp(s.now())
	result, err := tx.ExecContext(ctx, `UPDATE application_input_requests SET state='answered',revision=revision+1,updated_at=? WHERE id=? AND user_id=? AND revision=? AND closed_at IS NULL AND state IN ('waiting','deferred')`, now, id, userID, revision)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		if err == nil {
			err = ErrConflict
		}
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE application_input_jobs SET state='answered',updated_at=? WHERE request_id=? AND user_id=? AND state='deferred'`, now, id, userID)
	return err
}

// reviewAnswered marks the open request for a review answered after the
// review was confirmed elsewhere. It returns the request ID, if any.
func (s *Store) reviewAnswered(ctx context.Context, userID, reviewID string) (string, error) {
	var id string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var revision int64
		err := tx.QueryRowContext(ctx, `SELECT q.id,q.revision FROM application_input_requests q JOIN application_answer_reviews r ON r.id=q.review_id AND r.user_id=q.user_id WHERE q.user_id=? AND q.review_id=? AND q.closed_at IS NULL AND q.state IN ('waiting','deferred') AND r.lifecycle='resolved'`, userID, reviewID).Scan(&id, &revision)
		if errors.Is(err, sql.ErrNoRows) {
			id = ""
			return nil
		}
		if err != nil {
			return err
		}
		return s.markAnswered(ctx, tx, userID, id, revision)
	})
	return id, err
}

// later releases every live hold for a request and keeps it deferred.
func (s *Store) later(ctx context.Context, userID, id string, revision int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		state, _, err := lockRequest(ctx, tx, userID, id, revision)
		if err != nil {
			return err
		}
		switch state {
		case string(domain.ApplicationInputDeferred):
			return nil
		case string(domain.ApplicationInputWaiting):
		default:
			return ErrConflict
		}
		now := stamp(s.now())
		if _, err := tx.ExecContext(ctx, `UPDATE application_input_jobs SET live=0,deadline=NULL,state='deferred',updated_at=? WHERE request_id=? AND user_id=? AND state='waiting'`, now, id, userID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE application_input_requests SET state='deferred',revision=revision+1,updated_at=? WHERE id=? AND user_id=?`, now, id, userID)
		return err
	})
}

// skip releases every linked application as skipped by the candidate.
func (s *Store) skip(ctx context.Context, userID, id string, revision int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		state, lifecycle, err := lockRequest(ctx, tx, userID, id, revision)
		if err != nil {
			return err
		}
		// Skip applies to waiting and deferred requests; an answered one is
		// ready to retry instead.
		answeredElsewhere := state == string(domain.ApplicationInputDeferred) && (lifecycle == "resolved" || lifecycle == "outdated")
		if state != string(domain.ApplicationInputWaiting) && state != string(domain.ApplicationInputDeferred) || answeredElsewhere {
			return ErrConflict
		}
		now := stamp(s.now())
		if _, err := tx.ExecContext(ctx, `UPDATE application_input_jobs SET live=0,deadline=NULL,state='skipped',updated_at=? WHERE request_id=? AND user_id=? AND state IN ('waiting','deferred','answered')`, now, id, userID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE application_input_requests SET state='skipped',revision=revision+1,closed_at=?,updated_at=? WHERE id=? AND user_id=?`, now, now, id, userID)
		return err
	})
}

// RetryFunc queues one linked job through the normal apply path inside tx.
// It returns ErrNotQueued when the job cannot be queued safely.
type RetryFunc func(ctx context.Context, tx *sql.Tx, userID, jobID string) error

// ErrNotQueued reports a linked job that the normal path did not accept.
var ErrNotQueued = errors.New("job could not be queued")

// ErrAnswersPending means another question for the same application still
// needs an answer before its released tab can be retried.
var ErrAnswersPending = errors.New("application has unanswered questions")

// retry queues each released listing once the answer is saved.
func (s *Store) retry(ctx context.Context, userID, id string, revision int64, enqueue RetryFunc) (int, error) {
	queued := 0
	err := s.tx(ctx, func(tx *sql.Tx) error {
		queued = 0
		state, lifecycle, err := lockRequest(ctx, tx, userID, id, revision)
		if err != nil {
			if errors.Is(err, ErrConflict) {
				var alreadyQueued int
				if queryErr := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM application_input_requests r JOIN application_input_jobs j ON j.request_id=r.id AND j.user_id=r.user_id JOIN jobs_approved_queue q ON q.job_id=j.job_id AND q.user_id=j.user_id WHERE r.id=? AND r.user_id=? AND r.closed_at IS NOT NULL AND j.state='retried'`, id, userID).Scan(&alreadyQueued); queryErr != nil {
					return queryErr
				}
				if alreadyQueued > 0 {
					return nil
				}
			}
			return err
		}
		saved := state == string(domain.ApplicationInputAnswered) || state == string(domain.ApplicationInputDeferred) && (lifecycle == "resolved" || lifecycle == "outdated")
		if !saved {
			return ErrConflict
		}
		rows, err := tx.QueryContext(ctx, `SELECT job_id,platform,link FROM application_input_jobs WHERE request_id=? AND user_id=? AND state IN ('deferred','answered') ORDER BY created_at,job_id LIMIT 50`, id, userID)
		if err != nil {
			return err
		}
		type retryJob struct {
			id, platform, link string
		}
		type retryGroup struct {
			key  string
			jobs []retryJob
		}
		var groups []retryGroup
		groupByKey := make(map[string]int)
		for rows.Next() {
			var job retryJob
			if err := rows.Scan(&job.id, &job.platform, &job.link); err != nil {
				_ = rows.Close()
				return err
			}
			key := listingKey(job.platform, job.link)
			if key == "" {
				key = "job_id:" + job.id
			}
			groupIndex, ok := groupByKey[key]
			if !ok {
				groupIndex = len(groups)
				groupByKey[key] = groupIndex
				groups = append(groups, retryGroup{key: key})
			}
			groups[groupIndex].jobs = append(groups[groupIndex].jobs, job)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
		queuedListings := make(map[string][]string)
		queuedRows, err := tx.QueryContext(ctx, `SELECT job_id,platform,link FROM jobs_approved_queue WHERE user_id=?`, userID)
		if err != nil {
			return err
		}
		for queuedRows.Next() {
			var jobID, platform, link string
			if err := queuedRows.Scan(&jobID, &platform, &link); err != nil {
				_ = queuedRows.Close()
				return err
			}
			if key := listingKey(platform, link); key != "" {
				queuedListings[key] = append(queuedListings[key], jobID)
			}
		}
		err = queuedRows.Err()
		_ = queuedRows.Close()
		if err != nil {
			return err
		}
		now := stamp(s.now())
		for _, group := range groups {
			// Retry belongs to an application, not to one question card. Do not
			// queue a form while any linked question is unanswered or its tab is
			// still held by the running bot.
			for _, job := range group.jobs {
				var pending int
				if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM application_input_jobs j JOIN application_input_requests q ON q.id=j.request_id AND q.user_id=j.user_id LEFT JOIN application_answer_reviews r ON r.id=q.review_id AND r.user_id=q.user_id WHERE j.user_id=? AND j.job_id=? AND j.state IN ('waiting','deferred','answered') AND (j.live=1 OR q.state NOT IN ('answered') AND COALESCE(r.lifecycle,'') NOT IN ('resolved','outdated'))`, userID, job.id).Scan(&pending); err != nil {
					return err
				}
				if pending > 0 {
					return ErrAnswersPending
				}
			}

			queueIDs := queuedListings[group.key]
			queuedListing := len(queueIDs) > 0
			if !queuedListing {
				for _, job := range group.jobs {
					if enqueue != nil {
						if err := enqueue(ctx, tx, userID, job.id); err != nil {
							if !errors.Is(err, ErrNotQueued) {
								return err
							}
							var existing int
							if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs_approved_queue WHERE user_id=? AND job_id=?`, userID, job.id).Scan(&existing); err != nil {
								return err
							}
							if existing == 0 {
								continue
							}
							queueIDs = append(queueIDs, job.id)
						} else {
							queueIDs = append(queueIDs, job.id)
						}
					} else {
						queueIDs = append(queueIDs, job.id)
					}
					queuedListing = true
					break
				}
			}
			if !queuedListing {
				continue
			}
			for _, jobID := range queueIDs {
				if _, err := tx.ExecContext(ctx, `UPDATE jobs_approved_queue SET needs_evaluation=1 WHERE user_id=? AND job_id=?`, userID, jobID); err != nil {
					return err
				}
			}

			// Different attempts can assign different internal IDs to the same
			// verified listing. One queue entry represents that application.
			for _, job := range group.jobs {
				if _, err := tx.ExecContext(ctx, `UPDATE application_input_jobs SET state='retried',updated_at=? WHERE user_id=? AND job_id=? AND state IN ('deferred','answered') AND live=0`, now, userID, job.id); err != nil {
					return err
				}
			}
			queued++
		}
		if queued == 0 {
			return ErrNotQueued
		}
		// Close every card whose linked jobs were queued, while keeping shared
		// questions open if another application still needs them.
		_, err = tx.ExecContext(ctx, `UPDATE application_input_requests SET state=CASE WHEN state='deferred' THEN 'answered' ELSE state END,revision=revision+1,closed_at=CASE WHEN EXISTS (SELECT 1 FROM application_input_jobs j WHERE j.request_id=application_input_requests.id AND j.user_id=application_input_requests.user_id AND j.state IN ('waiting','deferred','answered')) THEN NULL ELSE ? END,updated_at=? WHERE user_id=? AND id IN (SELECT request_id FROM application_input_jobs WHERE user_id=? AND job_id IN (SELECT job_id FROM application_input_jobs WHERE user_id=? AND request_id=? AND state='retried'))`, now, now, userID, userID, userID, id)
		return err
	})
	return queued, err
}
