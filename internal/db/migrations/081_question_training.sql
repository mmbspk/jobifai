-- +goose Up
-- Restricted lineage. No answers, HTML, prompt text or employer identifiers.
CREATE TABLE question_training_events (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 confirmation_id TEXT REFERENCES confirmed_application_answers(id) ON DELETE CASCADE,
 confirmation_revision INTEGER NOT NULL DEFAULT 0,
 review_revision INTEGER NOT NULL DEFAULT 0,
 metadata TEXT NOT NULL,
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX question_training_owner ON question_training_events(user_id,confirmation_id);
CREATE INDEX question_training_age ON question_training_events(created_at);

-- Provisioned only by the restricted consent/review process. A grant covers
-- one immutable event and only the structural metadata export purpose.
CREATE TABLE question_training_grants (
 event_id TEXT PRIMARY KEY REFERENCES question_training_events(id) ON DELETE CASCADE,
 receipt_digest TEXT NOT NULL CHECK(length(receipt_digest)=64 AND receipt_digest NOT GLOB '*[^0-9a-f]*'),
 purpose TEXT NOT NULL CHECK(purpose='qa_metadata_v1'),
 reviewer_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 reviewed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 expires_at TEXT NOT NULL,
 withdrawn_at TEXT
);

-- +goose StatementBegin
CREATE TRIGGER question_training_revoke AFTER UPDATE OF status,revision ON confirmed_application_answers
WHEN NEW.status<>'active' OR NEW.revision<>OLD.revision
BEGIN
 DELETE FROM question_training_events WHERE confirmation_id=OLD.id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER question_training_revoke;
DROP TABLE question_training_grants;
DROP TABLE question_training_events;
