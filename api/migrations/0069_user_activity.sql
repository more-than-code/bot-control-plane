-- How far each user got (api-v1 v1.113, spec docs/spec-user-activity.md, DD
-- 81zt). Applied only by `bot-api-server --migrate` (SET ROLE
-- deploybot_owner). The matching rollback is 0069_user_activity.down.sql.
-- --migrate does not apply *.down.sql. (No semicolon or apostrophe in these
-- comments: splitSQL does not skip comments.)
--
-- Indexes only: what one account did, without reading the whole table. No
-- table, column or grant, and nothing new is recorded about users.

CREATE INDEX audit_log_actor_at_idx ON app.audit_log (actor_user_id, at DESC, id DESC) WHERE actor_user_id IS NOT NULL;

CREATE INDEX image_deploys_by_user_idx ON app.image_deploys (by_user, started_at DESC) WHERE by_user IS NOT NULL;
