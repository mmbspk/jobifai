-- +goose Up
-- +goose StatementBegin
-- A rebuildable private projection, not another editable profile. Source
-- writes only mark it dirty. This never calls paid processing or starts a bot.
CREATE TABLE candidate_fact_projections (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 generation INTEGER NOT NULL DEFAULT 1,
 dirty INTEGER NOT NULL DEFAULT 1,
 source_revision TEXT NOT NULL DEFAULT '',
 projection_version INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE candidate_facts (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 id TEXT NOT NULL,
 concept TEXT NOT NULL,
 fact_hash TEXT NOT NULL,
 definition_json TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'current',
 PRIMARY KEY(user_id,id)
);
CREATE INDEX candidate_facts_concept ON candidate_facts(user_id,concept,state);
CREATE TABLE candidate_fact_links (
 user_id TEXT NOT NULL,
 from_id TEXT NOT NULL,
 to_id TEXT NOT NULL,
 relation TEXT NOT NULL,
 PRIMARY KEY(user_id,from_id,to_id,relation),
 FOREIGN KEY(user_id,from_id) REFERENCES candidate_facts(user_id,id) ON DELETE CASCADE,
 FOREIGN KEY(user_id,to_id) REFERENCES candidate_facts(user_id,id) ON DELETE CASCADE
);
CREATE TABLE candidate_answer_dependencies (
 user_id TEXT NOT NULL,
 answer_id TEXT NOT NULL,
 fact_id TEXT NOT NULL,
 fact_hash TEXT NOT NULL,
 PRIMARY KEY(user_id,answer_id,fact_id),
 FOREIGN KEY(user_id,fact_id) REFERENCES candidate_facts(user_id,id) ON DELETE CASCADE
);
CREATE VIRTUAL TABLE candidate_fact_search USING fts5(user_id UNINDEXED, fact_id UNINDEXED, passage);
-- Backfill schedules deterministic, lazy initialization for existing users.
INSERT INTO candidate_fact_projections(user_id) SELECT id FROM users;
CREATE TRIGGER candidate_sources_insert AFTER INSERT ON settings
 WHEN NEW.key IN ('resume_profile','work_preferences') AND EXISTS(SELECT 1 FROM users WHERE id=NEW.user_id)
 BEGIN
 INSERT INTO candidate_fact_projections(user_id) VALUES(NEW.user_id)
 ON CONFLICT(user_id) DO UPDATE SET generation=generation+1,dirty=1;
 END;
CREATE TRIGGER candidate_sources_update AFTER UPDATE ON settings
 WHEN NEW.key IN ('resume_profile','work_preferences') AND NEW.value<>OLD.value AND EXISTS(SELECT 1 FROM users WHERE id=NEW.user_id)
 BEGIN
 INSERT INTO candidate_fact_projections(user_id) VALUES(NEW.user_id)
 ON CONFLICT(user_id) DO UPDATE SET generation=generation+1,dirty=1;
 END;
CREATE TRIGGER candidate_sources_delete AFTER DELETE ON settings
 WHEN OLD.key IN ('resume_profile','work_preferences')
 BEGIN
 UPDATE candidate_fact_projections SET generation=generation+1,dirty=1 WHERE user_id=OLD.user_id;
 END;
CREATE TRIGGER candidate_confirmations_insert AFTER INSERT ON confirmed_application_answers
 BEGIN
 INSERT INTO candidate_fact_projections(user_id) VALUES(NEW.user_id)
 ON CONFLICT(user_id) DO UPDATE SET generation=generation+1,dirty=1;
 END;
CREATE TRIGGER candidate_confirmations_update AFTER UPDATE ON confirmed_application_answers
 WHEN NEW.revision<>OLD.revision OR NEW.status<>OLD.status OR NEW.meaning_json<>OLD.meaning_json OR NEW.scope_json<>OLD.scope_json OR NEW.original_json<>OLD.original_json
 BEGIN
 INSERT INTO candidate_fact_projections(user_id) VALUES(NEW.user_id)
 ON CONFLICT(user_id) DO UPDATE SET generation=generation+1,dirty=1;
 END;
CREATE TRIGGER candidate_confirmations_delete AFTER DELETE ON confirmed_application_answers
 BEGIN
 UPDATE candidate_fact_projections SET generation=generation+1,dirty=1 WHERE user_id=OLD.user_id;
 END;
CREATE TRIGGER candidate_search_owner_delete AFTER DELETE ON users
 BEGIN
 DELETE FROM candidate_fact_search WHERE user_id=OLD.id;
 END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER candidate_search_owner_delete;
DROP TRIGGER candidate_confirmations_delete;
DROP TRIGGER candidate_confirmations_update;
DROP TRIGGER candidate_confirmations_insert;
DROP TRIGGER candidate_sources_delete;
DROP TRIGGER candidate_sources_update;
DROP TRIGGER candidate_sources_insert;
DROP TABLE candidate_fact_search;
DROP TABLE candidate_answer_dependencies;
DROP TABLE candidate_fact_links;
DROP TABLE candidate_facts;
DROP TABLE candidate_fact_projections;
