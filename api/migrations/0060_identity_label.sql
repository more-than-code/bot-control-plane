-- Sign-in methods (api-v1 v1.97, spec docs/spec-github-sign-in.md, DD vcmt).
-- Applied only by `bot-api-server --migrate` (SET ROLE deploybot_owner). The
-- matching rollback is 0060_identity_label.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- label is what the Sign-in methods page shows for an identity: the Google
-- address or the GitHub login, as the provider gave it at the last sign-in.
-- Null is an identity an older API added, which shows its address.
--
-- email stays the address by which an identity belongs to its account. One
-- that a person added on the page holds an empty one: it says nothing about
-- the mailbox of the account.

ALTER TABLE app.user_identities
    ADD COLUMN label text;

UPDATE app.user_identities SET label = email WHERE provider = 'google';

-- Removing a sign-in method deletes its row.
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE app.user_identities TO deploybot_api;
