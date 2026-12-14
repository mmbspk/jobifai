-- +goose Up
-- A request asks the candidate for one required answer that blocks one or
-- more applications. It links to the existing answer review, which remains
-- the only authority for the saved answer; no answer is stored here.
CREATE TABLE application_input_requests (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 review_id TEXT NOT NULL,
 kind TEXT NOT NULL,
 state TEXT NOT NULL,
 question TEXT NOT NULL,
 reason TEXT NOT NULL,
 field_json TEXT NOT NULL DEFAULT '',
 country TEXT NOT NULL DEFAULT '',
 employer_scope TEXT NOT NULL DEFAULT '',
 platform TEXT NOT NULL DEFAULT '',
 topic_id TEXT NOT NULL DEFAULT '',
 review_revision INTEGER NOT NULL DEFAULT 0,
 profile_revision TEXT NOT NULL DEFAULT '',
 revision INTEGER NOT NULL DEFAULT 1,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 closed_at TEXT
);
-- One unanswered request per review: equivalent questions (one review group)
-- link more applications instead of asking again.
CREATE UNIQUE INDEX application_input_requests_open_review ON application_input_requests(user_id,review_id) WHERE closed_at IS NULL AND state IN ('waiting','deferred');
CREATE INDEX application_input_requests_open ON application_input_requests(user_id,closed_at,state,updated_at);

-- Each application blocked by a request, with its own live browser hold.
CREATE TABLE application_input_jobs (
 request_id TEXT NOT NULL REFERENCES application_input_requests(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 job_id TEXT NOT NULL,
 attempt_id TEXT NOT NULL DEFAULT '',
 title TEXT NOT NULL DEFAULT '',
 employer TEXT NOT NULL DEFAULT '',
 link TEXT NOT NULL DEFAULT '',
 source TEXT NOT NULL,
 platform TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL,
 live INTEGER NOT NULL DEFAULT 0,
 deadline TEXT,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 PRIMARY KEY(request_id,job_id)
);
CREATE INDEX application_input_jobs_user_job ON application_input_jobs(user_id,job_id,state);
CREATE INDEX application_input_jobs_live ON application_input_jobs(live) WHERE live=1;

-- +goose Down
DROP TABLE application_input_jobs;
DROP TABLE application_input_requests;
