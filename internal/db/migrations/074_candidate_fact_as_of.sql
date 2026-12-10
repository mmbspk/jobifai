-- +goose Up
-- Durations from ongoing roles change daily. A projection built on another
-- day is stale and is rebuilt deterministically on next use.
ALTER TABLE candidate_fact_projections ADD COLUMN as_of TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE candidate_fact_projections DROP COLUMN as_of;
