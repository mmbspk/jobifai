-- +goose Up
-- Final outcome of each application question per attempt, for measuring how
-- questions are answered. No question text, answers or facts are stored:
-- only an opaque field key, where the answer came from and why it was not.
CREATE TABLE answer_outcomes (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 attempt_id TEXT NOT NULL,
 field_key TEXT NOT NULL,
 platform TEXT NOT NULL DEFAULT '',
 outcome TEXT NOT NULL,
 reason TEXT NOT NULL DEFAULT '',
 required INTEGER NOT NULL DEFAULT 0,
 updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(attempt_id,field_key)
);
CREATE INDEX answer_outcomes_recent ON answer_outcomes(updated_at);

-- +goose Down
DROP TABLE answer_outcomes;
