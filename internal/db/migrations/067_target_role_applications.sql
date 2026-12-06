-- +goose Up
CREATE TABLE application_target_roles (
 user_id TEXT NOT NULL,
 job_id TEXT NOT NULL,
 role_id TEXT NOT NULL,
 role_title TEXT NOT NULL,
 PRIMARY KEY (user_id, job_id)
);
ALTER TABLE apply_url_tasks ADD COLUMN target_role_id TEXT NOT NULL DEFAULT '';
-- +goose Down
ALTER TABLE apply_url_tasks DROP COLUMN target_role_id;
DROP TABLE application_target_roles;
