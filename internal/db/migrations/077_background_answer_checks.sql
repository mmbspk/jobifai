-- +goose Up
-- One row per saved question checked by background answering, against the
-- profile revision it was checked with. An unchanged gap is never paid for
-- twice; any profile change makes it eligible again.
CREATE TABLE background_answer_checks (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 review_id TEXT NOT NULL,
 profile_revision TEXT NOT NULL,
 outcome TEXT NOT NULL,
 checked_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(user_id,review_id)
);

-- +goose Down
DROP TABLE background_answer_checks;
