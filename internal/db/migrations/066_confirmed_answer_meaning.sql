-- +goose Up
ALTER TABLE application_answer_encounters ADD COLUMN confirmed_revision TEXT NOT NULL DEFAULT '';
CREATE TABLE confirmed_application_answers (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 review_id TEXT NOT NULL REFERENCES application_answer_reviews(id) ON DELETE CASCADE,
 revision INTEGER NOT NULL DEFAULT 1,
 status TEXT NOT NULL DEFAULT 'active',
 original_json TEXT NOT NULL,
 meaning_json TEXT NOT NULL,
 scope_json TEXT NOT NULL,
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 UNIQUE(user_id,review_id)
);
CREATE INDEX idx_confirmed_answers_owner ON confirmed_application_answers(user_id,status,id);
CREATE TABLE confirmed_application_answer_history (
 answer_id TEXT NOT NULL REFERENCES confirmed_application_answers(id) ON DELETE CASCADE,
 revision INTEGER NOT NULL,
 status TEXT NOT NULL,
 original_json TEXT NOT NULL,
 meaning_json TEXT NOT NULL,
 scope_json TEXT NOT NULL,
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(answer_id,revision)
);
-- +goose Down
DROP TABLE confirmed_application_answer_history;
DROP TABLE confirmed_application_answers;
ALTER TABLE application_answer_encounters DROP COLUMN confirmed_revision;
