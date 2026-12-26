-- The account that owns this server (api-v1 v1.98, spec
-- docs/spec-users-page.md, DD 2bix). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0059_users_owner.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- users.is_owner is true on at most one row, set only by hand in SQL
-- (api/README.md, "The Users page"). No code writes it. The unique index
-- refuses a second owner, also from two statements at once. The check keeps
-- the owner from being disabled: clear the ownership first.
--
-- No grant: deploybot_api already reads app.users.

ALTER TABLE app.users
    ADD COLUMN is_owner boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT users_owner_not_disabled CHECK (NOT (is_owner AND disabled_at IS NOT NULL));

CREATE UNIQUE INDEX users_one_owner ON app.users (is_owner) WHERE is_owner;
