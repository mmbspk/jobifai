-- +goose Up
-- A request is not a grant. Only an independent reviewer can issue the
-- existing, purpose-specific grant after an authenticated owner's opt-in.
CREATE TABLE question_training_consents (
 event_id TEXT PRIMARY KEY REFERENCES question_training_events(id) ON DELETE CASCADE,
 purpose TEXT NOT NULL CHECK(purpose='qa_metadata_v1'),
 receipt_digest TEXT NOT NULL UNIQUE,
 consented_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 withdrawn_at TEXT,
 rejected_at TEXT
);

-- +goose StatementBegin
CREATE TRIGGER training_consent_withdraw AFTER UPDATE OF withdrawn_at ON question_training_consents
WHEN NEW.withdrawn_at IS NOT NULL
BEGIN
 UPDATE question_training_grants SET withdrawn_at=NEW.withdrawn_at
 WHERE event_id=NEW.event_id AND withdrawn_at IS NULL;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER training_event_frozen BEFORE UPDATE ON question_training_events
WHEN EXISTS(SELECT 1 FROM question_training_consents WHERE event_id=OLD.id)
BEGIN
 SELECT RAISE(ABORT,'training event already reviewed by owner');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER training_event_frozen;
-- No pending or approved in-app consent survives a downgrade. Externally
-- provisioned receipts from 081 keep their existing status.
UPDATE question_training_grants SET withdrawn_at=CURRENT_TIMESTAMP
 WHERE withdrawn_at IS NULL AND event_id IN (SELECT event_id FROM question_training_consents);
DROP TRIGGER training_consent_withdraw;
DROP TABLE question_training_consents;
