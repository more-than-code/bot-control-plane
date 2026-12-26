-- The language of the emails to a person (api-v1 v1.106, spec
-- docs/spec-email-language.md, DD ieoo). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0066_user_language.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- The console saves the language it shows. Null is not known yet, and the
-- emails are then in English. deploybot_api already has the table grants it
-- needs (0051).

ALTER TABLE app.users
    ADD COLUMN language text
        CONSTRAINT users_language_chk CHECK (language IN ('en', 'zh-CN', 'zh-TW'));
