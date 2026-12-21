-- +goose Up
ALTER TABLE llm_usage_events
  ADD COLUMN pricing_status TEXT NOT NULL DEFAULT 'unpriced';

-- Older rows only have pricing_source. Preserve known catalog prices and mark
-- conservative fallback values as estimates; missing/local sources are unpriced.
UPDATE llm_usage_events
SET pricing_status = CASE
  WHEN pricing_source = 'conservative-fallback' THEN 'estimated'
  WHEN pricing_source = '' OR pricing_source = 'local/ollama' THEN 'unpriced'
  ELSE 'priced'
END;

-- +goose Down
ALTER TABLE llm_usage_events DROP COLUMN pricing_status;
