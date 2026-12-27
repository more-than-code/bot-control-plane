-- A second email address as one more way to sign in (api-v1 v1.112, spec
-- docs/spec-second-sign-in-email.md, DD k3jk).
-- Applied only by `bot-api-server --migrate` (SET ROLE deploybot_owner). The
-- matching rollback is 0068_email_identity.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- Such a row has provider email, the address in provider_subject and label,
-- and an empty email column, as any method a person adds. The password is the
-- one of the account.

ALTER TABLE app.user_identities DROP CONSTRAINT user_identities_provider_chk;

ALTER TABLE app.user_identities ADD CONSTRAINT user_identities_provider_chk
    CHECK (provider IN ('google', 'github', 'email'));
