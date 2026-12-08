-- +goose Up
-- Legacy scope hashes cannot be reversed into an account ID. These records
-- are disposable structural caches, so discard them rather than guess owners.
DROP TABLE automation_recovery_methods;
CREATE TABLE automation_recovery_methods (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 scope_key TEXT NOT NULL,
 layout_signature TEXT NOT NULL,
 version INTEGER NOT NULL,
 definition_json TEXT NOT NULL,
 verification_kind TEXT NOT NULL,
 verified_at TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'active',
 failure_code TEXT NOT NULL DEFAULT '',
 updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX automation_recovery_methods_scope ON automation_recovery_methods(user_id,scope_key,layout_signature,state);

-- +goose Down
DROP TABLE automation_recovery_methods;
CREATE TABLE automation_recovery_methods (
 id TEXT PRIMARY KEY,
 scope_key TEXT NOT NULL,
 layout_signature TEXT NOT NULL,
 version INTEGER NOT NULL,
 definition_json TEXT NOT NULL,
 verification_kind TEXT NOT NULL,
 verified_at TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'active',
 failure_code TEXT NOT NULL DEFAULT '',
 updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX automation_recovery_methods_scope ON automation_recovery_methods(scope_key,layout_signature,state);
