-- +goose Up
ALTER TABLE resource_usage_events
    ADD COLUMN pricing_status TEXT NOT NULL DEFAULT 'unpriced';
ALTER TABLE resource_usage_events
    ADD COLUMN work_category TEXT NOT NULL DEFAULT '';

UPDATE resource_usage_events
SET pricing_status = CASE
    WHEN raw_cost_usd_micro > 0 THEN 'priced'
    ELSE 'unpriced'
END;

-- +goose Down
ALTER TABLE resource_usage_events DROP COLUMN work_category;
ALTER TABLE resource_usage_events DROP COLUMN pricing_status;
