-- +goose Up
ALTER TABLE llm_usage_events
    ADD COLUMN logical_op INTEGER NOT NULL DEFAULT 0;

UPDATE llm_usage_events
SET logical_op = CASE
    WHEN success = 1
      AND idempotency_key IS NOT NULL
      AND idempotency_key != ''
      AND substr(idempotency_key, -7) != ':failed'
    THEN 1
    ELSE 0
END;

-- +goose Down
ALTER TABLE llm_usage_events DROP COLUMN logical_op;
