-- +goose Up
-- Shared question meanings. Rows hold sanitized employer question wording,
-- normalized option labels and interpreted requirements only: never candidate
-- answers, facts, permissions, employer/job scope or browser identifiers.
-- A meaning is 'candidate' until enough distinct users' verified readings
-- agree; only 'verified' meanings answer questions. Any differing verified
-- reading marks the meaning 'disputed', and nobody reuses it.
CREATE TABLE question_meanings (
 signature TEXT PRIMARY KEY,
 shape_json TEXT NOT NULL,
 requirement_json TEXT NOT NULL,
 options_json TEXT NOT NULL DEFAULT '[]',
 state TEXT NOT NULL DEFAULT 'candidate',
 version INTEGER NOT NULL DEFAULT 1,
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
-- One row per user whose independently verified reading matched the meaning.
CREATE TABLE question_meaning_confirmations (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 signature TEXT NOT NULL REFERENCES question_meanings(signature) ON DELETE CASCADE,
 confirmed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(user_id,signature)
);
-- Owned sightings support "seen 2+ times" decisions and deletion cascades.
CREATE TABLE question_meaning_sightings (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 signature TEXT NOT NULL REFERENCES question_meanings(signature) ON DELETE CASCADE,
 seen_count INTEGER NOT NULL DEFAULT 1,
 last_seen_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(user_id,signature)
);

-- +goose Down
DROP TABLE question_meaning_sightings;
DROP TABLE question_meaning_confirmations;
DROP TABLE question_meanings;
