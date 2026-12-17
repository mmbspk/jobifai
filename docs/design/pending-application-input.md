# Pending application input: shared contract (#217, #218, #219)

## Amendments

Agreed between #218 (backend) and #219 (UI, PR #224). They extend the contract below; nothing was removed.

1. `input_request_id` (optional string) is set on both AI Apply objects: `ApplyURLResponse` and `ApplyTask` (web/src/api/bot.ts, and the Go task record in internal/handler/apply_tasks.go). It is part of the persisted task response, so a reloaded page sees it. Response `status` values added for it: `awaiting_input` (task still `running`, the application holds its tab), `input_deferred` (task finished; the job waits in the queue) and `skipped` (the candidate skipped it).
2. Skip is allowed for `waiting` and `deferred` requests. An `answered` request is ready to retry instead (409 for skip).
3. `GET /api/application-input/requests` returns `waiting`, `deferred` and `answered` requests whose linked jobs have not been retried yet ("ready to retry"). A deferred request whose review was resolved elsewhere (for example in Profile → Application answers) is shown as `answered`, so the UI can offer Retry. Summary counts only `waiting` and `deferred`; answered requests that are ready to retry do not count as blocking. Retrying one job closes every answered question card for that job; a shared question remains open if another job still needs it.
4. `ApplicationInputRequest` has optional `evidence: string[]`: up to 5 short quotes of saved information relevant to the question, from the linked review's latest evidence (the same source as the review), never secrets. Mirrored in web/src/types.ts.
5. `ApplicationInputRequest` has `seconds_left` (integer): seconds until the response window ends, computed by the server when the response is built, present only when `live` (0 at the very end). The UI counts down from it instead of the browser clock. Mirrored in web/src/types.ts.
6. Answering a `permission` request rejects (400) a `reuse` whose meaning `kind` is `fact`, and a `reuse` with scope `equivalent` (it would apply to every employer). Permissions are stored as a scoped permission (`verification_consent`, employer scope by default, or question scope), on top of the existing `AnswerMeaningConfirmation` validation. An answer without `reuse` stays scoped to that question and employer.

Backend (#218) implements this exactly; frontend (#219) builds against it. Any change must be agreed and reflected in both.

## Domain types (internal/domain/application_input.go, mirrored in web/src/types.ts)

```go
type ApplicationInputKind string   // "missing_information" | "permission" | "conflict"
type ApplicationInputState string  // "waiting" | "deferred" | "answered" | "skipped"

type ApplicationInputJob struct {
    JobID    string `json:"job_id"`
    Title    string `json:"title"`
    Employer string `json:"employer"`          // readable display name, never an internal key
    Link     string `json:"link,omitempty"`     // job description URL when known
    Source   string `json:"source"`            // "ai_apply" | "bot"
}

type ApplicationInputRequest struct {
    ID         string                  `json:"id"`
    ReviewID   string                  `json:"review_id"`          // existing application answer review
    Kind       ApplicationInputKind    `json:"kind"`
    State      ApplicationInputState   `json:"state"`
    Question   string                  `json:"question"`
    Reason     string                  `json:"reason"`             // plain sentence, no em dashes
    Field      *ApplicationAnswerField `json:"field,omitempty"`    // full current choices and constraints
    Country    string                  `json:"country,omitempty"`
    Jobs       []ApplicationInputJob   `json:"jobs"`               // 1+ linked applications
    Live       bool                    `json:"live"`               // a browser session is held for it
    Deadline   string                  `json:"deadline,omitempty"` // RFC3339 UTC, only when Live
    Revision   int64                   `json:"revision"`
    CreatedAt  string                  `json:"created_at"`
    UpdatedAt  string                  `json:"updated_at"`
}

type ApplicationInputSummary struct {
    Waiting      int  `json:"waiting"`        // live, blocking
    Deferred     int  `json:"deferred"`       // blocking, session released
    IntakePaused bool `json:"intake_paused"`  // waiting ceiling reached
}

type ApplicationInputSettings struct {
    ResponseMinutes int `json:"response_minutes"` // 2..5, default 3
    MaxWaiting      int `json:"max_waiting"`      // 1..5, default 3
}
```

Optional questions never become requests. Technical failures never become requests.

## HTTP API (authenticated, user-scoped; router.go + web/src/api/applicationInput.ts)

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/application-input/summary` | | `ApplicationInputSummary` (cheap; UI polls every 10 s, and every 3 s while Waiting > 0) |
| GET | `/api/application-input/requests` | | `{ "items": ApplicationInputRequest[] }` open requests only (waiting first, then deferred; bounded to 50) |
| POST | `/api/application-input/requests/{id}/answer` | `{ "answer": string, "revision": number, "reuse"?: AnswerMeaningConfirmation }` | updated `ApplicationInputRequest`. Saves through the existing review confirmation path (atomic, revision checked). If Live, the waiting application resumes; if deferred, state becomes `answered` and the job is ready for an explicit retry. |
| POST | `/api/application-input/requests/{id}/later` | `{ "revision": number }` | updated request (state `deferred`, Live false; browser slot released) |
| POST | `/api/application-input/requests/{id}/skip` | `{ "revision": number }` | updated request (state `skipped`; application released as skipped by the candidate) |
| POST | `/api/application-input/requests/{id}/retry` | `{ "revision": number }` | `202 {"message"}`; queues each released verified listing once only after all of that listing's questions are answered, then closes all its question cards. Different internal job IDs for the same verified listing share one queue entry. A repeated click on an already queued closed card returns 202 without queueing again. |
| GET | `/api/settings/application-input` | | `ApplicationInputSettings` |
| PUT | `/api/settings/application-input` | `ApplicationInputSettings` | `ApplicationInputSettings` (400 out of range) |

Errors: 404 not found or other user's; 409 stale revision or invalid state; 400 invalid answer (same validation as review confirmation, original options only).

`answer` uses the same rules as `POST /api/settings/application-answers/reviews/{id}/confirm`: the answer must be one of the original options for choice controls, and `reuse` follows `AnswerMeaningConfirmation` (scope `question` | `employer` | `equivalent`). Permissions default to employer scope in the UI.

## Dashboard → AI Apply

The AI Apply result includes `input_request_id` (string, optional) when the application is waiting for input instead of failing. AI Apply shows an **Action needed** status and the shared **View questions** banner. Questions are answered in the same side panel used by the Automation Bot, not inline in the AI Apply card. Closing the side panel keeps answer drafts.

The request ID is correlation, not proof that an answer is still needed. The
indicator uses the current request state and recent answer outcomes. Completed
skips show **Skipped**; a deferred application with a saved answer shows
**Ready to retry** rather than retaining **Action needed**.

## Defaults

Response window 3 minutes; at most 3 live waiting applications, further limited by browser capacity. The window starts when the questions are persisted and the tab is held, not when the bot run starts. At the ceiling, new applications are not started (intake paused) and resume automatically when an answer or timeout frees a slot.

## Retry queue and running bot

The Automation Bot reads its approved retry queue at the start of a run. Retry while that bot is already searching adds the released job to the queue for the next run; it does not interrupt the current job or immediately reopen the released tab. Dashboard AI Apply is a separate direct run. The UI must say the job is queued, not imply a submission or an immediate attempt.

The 2026-12-15 Care GP attempt exposed a mismatch: three questions shared one job, but the old Retry endpoint marked only the clicked question as retried. The first click queued the job; the remaining cards still offered Retry and a later click returned 409, which the UI incorrectly called a changed question. The retry transaction now checks all linked questions, queues the listing once (even when separate attempts assigned it different internal job IDs), closes all its cards together, and treats an already queued closed card as an idempotent success. A pending answer has a distinct 409 message.

The Commerce Terms card exposed another identity mismatch: an earlier attempt's question link used one generated job ID, while a later attempt submitted the same LinkedIn listing under a new ID. Applied history correctly blocked retry, but the old card stayed open and said it was ready. A confirmed submission, an already-applied result, or manual Mark Applied now reconciles open question links by the verified platform listing ID and user. It marks matching links submitted and closes a question only after no other linked listing still needs it. At startup, applied history repairs cards left by older builds. An uncertain submission does not close a card. Raw URL strings, job titles and employers are not used as listing identity.
