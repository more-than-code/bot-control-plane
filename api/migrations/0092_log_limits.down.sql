-- Hand-run rollback for 0092_log_limits.sql. --migrate does not apply this
-- file. Every project keeps its logs without an age limit again. The history
-- rows and problems of the limit are deleted. Saved lines that were deleted do
-- not come back. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0092 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0092_log_limits.sql';

BEGIN;

DELETE FROM app.problems WHERE kind = 'log_limit';
ALTER TABLE app.problems DROP CONSTRAINT problems_kind_chk;
ALTER TABLE app.problems
    ADD CONSTRAINT problems_kind_chk CHECK (kind IN ('host_offline', 'registry_login', 'deploy', 'host_file', 'agent_upgrade', 'host_resource', 'metrics_retention', 'backup_stale', 'backup_failed', 'backup_storage', 'restore_test'));

DELETE FROM app.image_deploys WHERE outcome IN ('auto_log_limit', 'auto_log_limit_failed');
ALTER TABLE app.image_deploys DROP CONSTRAINT IF EXISTS image_deploys_log_limit_chk;
ALTER TABLE app.image_deploys DROP CONSTRAINT image_deploys_outcome_chk;
ALTER TABLE app.image_deploys
    ADD CONSTRAINT image_deploys_outcome_chk CHECK (outcome IN (
        'in_flight', 'succeeded', 'unchanged', 'failed', 'timeout',
        'rolled_back', 'rollback_failed', 'image_unavailable', 'forbidden_spec', 'conflict',
        'auto_restarted', 'auto_rolled_back', 'auto_gave_up', 'auto_failed', 'refused'
    ));
DROP INDEX IF EXISTS app.image_deploys_log_tail_idx;
ALTER TABLE app.image_deploys DROP COLUMN IF EXISTS log_tail_since;

ALTER TABLE app.host_edges
    DROP COLUMN IF EXISTS log_limit_days,
    DROP COLUMN IF EXISTS log_limit_at,
    DROP COLUMN IF EXISTS log_limit_since,
    DROP COLUMN IF EXISTS log_limit_entry,
    DROP COLUMN IF EXISTS log_limit_reason;
ALTER TABLE app.host_access
    DROP COLUMN IF EXISTS log_limit_days,
    DROP COLUMN IF EXISTS log_limit_at,
    DROP COLUMN IF EXISTS log_limit_since,
    DROP COLUMN IF EXISTS log_limit_entry,
    DROP COLUMN IF EXISTS log_limit_reason;
ALTER TABLE app.projects DROP CONSTRAINT IF EXISTS projects_log_limit_chk;
ALTER TABLE app.projects
    DROP COLUMN IF EXISTS log_days,
    DROP COLUMN IF EXISTS log_hour,
    DROP COLUMN IF EXISTS log_tz;

COMMIT;
