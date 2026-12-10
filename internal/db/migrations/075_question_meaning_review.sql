-- +goose Up
-- Review and retirement for shared question meanings. Events hold no
-- candidate answers or facts: only what happened to a meaning, by whom.
ALTER TABLE question_meanings ADD COLUMN state_reason TEXT NOT NULL DEFAULT '';
CREATE TABLE question_meaning_events (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 signature TEXT NOT NULL REFERENCES question_meanings(signature) ON DELETE CASCADE,
 user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
 kind TEXT NOT NULL,
 reason TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX question_meaning_events_recent ON question_meaning_events(created_at DESC, id DESC);
-- One row per user whose form rejected an answer rendered from the meaning.
CREATE TABLE question_meaning_rejections (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 signature TEXT NOT NULL REFERENCES question_meanings(signature) ON DELETE CASCADE,
 rejected_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(user_id,signature)
);

-- +goose Down
DROP TABLE question_meaning_rejections;
DROP TABLE question_meaning_events;
ALTER TABLE question_meanings DROP COLUMN state_reason;
