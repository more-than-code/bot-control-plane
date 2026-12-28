-- Hand-run, only before a server older than api-v1 v1.126 runs again on this
-- database, with the newer server stopped (docs/spec-personal-spaces.md,
-- "Undo"). Without it the older server shows the people who joined an
-- organization the email address of every member.
--
-- It takes back the memberships the first start gave, unless somebody raised
-- them since, and lets the newer server do its first start again when it
-- returns: that needs BOT_API_ACCOUNTS_ADOPTION=approved again, joins again
-- anyone an owner removed on the older server in between, and emails nobody
-- twice. Project roles were never touched, so nobody loses a project. People
-- who joined later, by a link or by being added, stay members.
BEGIN;

DELETE FROM app.org_members m USING app.org_adoption a
WHERE a.kind = 'joined' AND a.org_id = m.org_id AND a.user_id = m.user_id AND m.role = 'member';

DELETE FROM app.org_adoption WHERE kind = 'done';

COMMIT;
