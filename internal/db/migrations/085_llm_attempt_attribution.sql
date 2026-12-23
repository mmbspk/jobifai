-- +goose Up
ALTER TABLE llm_usage_events
    ADD COLUMN operation_id TEXT NOT NULL DEFAULT '';
ALTER TABLE llm_usage_events
    ADD COLUMN attempt_id TEXT NOT NULL DEFAULT '';

UPDATE llm_usage_events
SET operation_id = CASE
    WHEN idempotency_key IS NULL THEN ''
    WHEN substr(idempotency_key, -7) = ':failed' THEN substr(idempotency_key, 1, length(idempotency_key) - 7)
    ELSE idempotency_key
END;

CREATE INDEX llm_usage_events_operation
    ON llm_usage_events(user_id, operation_id)
    WHERE operation_id != '';

-- +goose Down
DROP INDEX IF EXISTS llm_usage_events_operation;
ALTER TABLE llm_usage_events DROP COLUMN attempt_id;
ALTER TABLE llm_usage_events DROP COLUMN operation_id;
