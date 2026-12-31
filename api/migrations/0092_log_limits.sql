-- The age limit of logs (api-v1 v1.153, agent-protocol v1.44, spec
-- docs/spec-log-age-limit.md in bot-agent, DD waq5). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0092_log_limits.down.sql. --migrate does not apply *.down.sql.
-- (No semicolon or apostrophe in these comments: splitSQL does not skip
-- comments.)
--
-- log_days is how long a project keeps its logs, null while it has no limit.
-- log_hour and log_tz are when its apps may pause for it.
--
-- host_access and host_edges keep the last check a host reported: log_limit_days
-- is the limit it used, log_limit_at its time, log_limit_since from when the
-- limit has held (null after a failed check), log_limit_entry and
-- log_limit_reason what failed.
--
-- A deploy row gains log_tail_since, the time of its oldest saved line when the
-- agent reported it, and two outcomes for a container made new or removed to
-- keep the limit. A problem of the kind log_limit is a check that failed.

ALTER TABLE app.projects
    ADD COLUMN log_days integer NULL,
    ADD COLUMN log_hour smallint NULL,
    ADD COLUMN log_tz text NULL,
    ADD CONSTRAINT projects_log_limit_chk CHECK (
        (log_days IS NULL AND log_hour IS NULL AND log_tz IS NULL)
        OR (log_days IS NOT NULL AND log_hour IS NOT NULL AND log_tz IS NOT NULL
            AND log_days BETWEEN 7 AND 365 AND log_hour BETWEEN 0 AND 23 AND octet_length(log_tz) BETWEEN 1 AND 64)
    );
GRANT UPDATE (log_days, log_hour, log_tz) ON TABLE app.projects TO deploybot_api;

ALTER TABLE app.host_access
    ADD COLUMN log_limit_days integer NULL,
    ADD COLUMN log_limit_at timestamptz NULL,
    ADD COLUMN log_limit_since timestamptz NULL,
    ADD COLUMN log_limit_entry text NOT NULL DEFAULT '',
    ADD COLUMN log_limit_reason text NOT NULL DEFAULT '';

ALTER TABLE app.host_edges
    ADD COLUMN log_limit_days integer NULL,
    ADD COLUMN log_limit_at timestamptz NULL,
    ADD COLUMN log_limit_since timestamptz NULL,
    ADD COLUMN log_limit_entry text NOT NULL DEFAULT '',
    ADD COLUMN log_limit_reason text NOT NULL DEFAULT '';
GRANT UPDATE (log_limit_days, log_limit_at, log_limit_since, log_limit_entry, log_limit_reason) ON TABLE app.host_edges TO deploybot_api;

ALTER TABLE app.image_deploys ADD COLUMN log_tail_since timestamptz NULL;
GRANT UPDATE (log_tail_since) ON TABLE app.image_deploys TO deploybot_api;
CREATE INDEX image_deploys_log_tail_idx ON app.image_deploys (started_at) WHERE log_tail IS NOT NULL;

ALTER TABLE app.image_deploys DROP CONSTRAINT image_deploys_outcome_chk;
ALTER TABLE app.image_deploys
    ADD CONSTRAINT image_deploys_outcome_chk CHECK (outcome IN (
        'in_flight', 'succeeded', 'unchanged', 'failed', 'timeout',
        'rolled_back', 'rollback_failed', 'image_unavailable', 'forbidden_spec', 'conflict',
        'auto_restarted', 'auto_rolled_back', 'auto_gave_up', 'auto_failed', 'refused',
        'auto_log_limit', 'auto_log_limit_failed'
    ));
ALTER TABLE app.image_deploys
    ADD CONSTRAINT image_deploys_log_limit_chk CHECK (outcome NOT IN ('auto_log_limit', 'auto_log_limit_failed') OR via = 'agent');

ALTER TABLE app.problems DROP CONSTRAINT problems_kind_chk;
ALTER TABLE app.problems
    ADD CONSTRAINT problems_kind_chk CHECK (kind IN ('host_offline', 'registry_login', 'deploy', 'host_file', 'agent_upgrade', 'host_resource', 'metrics_retention', 'backup_stale', 'backup_failed', 'backup_storage', 'restore_test', 'log_limit'));
