-- Hand-run rollback for 0057_database_moves.sql. --migrate does not apply this file.
-- Roll the API back to a build without 0057 first, and only when no move is
-- running (SELECT 1 FROM app.database_moves WHERE state = 'running'): an older
-- API would start the services of a running move again at once. Run this file
-- soon after that: the older console cannot show the history of a database
-- that still has a run of kind check.
--
-- The rows of moves and of their checks are deleted. The copies that moves
-- made stay as ordinary backups. A database that a rehearsal loaded has to be
-- emptied by hand before a later move into it. Open move requests are deleted.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0057 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0057_database_moves.sql';

BEGIN;

DROP TABLE app.database_moves;

DELETE FROM app.database_requests WHERE kind = 'move';
ALTER TABLE app.database_requests DROP CONSTRAINT database_requests_kind_chk;
ALTER TABLE app.database_requests
    ADD CONSTRAINT database_requests_kind_chk CHECK (kind IN ('setup', 'restore'));

DELETE FROM app.database_runs WHERE kind = 'check';
ALTER TABLE app.database_runs DROP CONSTRAINT database_runs_kind_chk;
ALTER TABLE app.database_runs
    ADD CONSTRAINT database_runs_kind_chk CHECK (kind IN ('backup', 'test', 'restore'));

COMMIT;
