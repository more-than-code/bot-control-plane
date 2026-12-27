-- What a host is made of: machine, CPU, memory size and system (api-v1
-- v1.110, agent-protocol v1.39, spec docs/spec-host-specs.md, DD v65q).
-- Applied only by `bot-api-server --migrate` (SET ROLE deploybot_owner). The
-- matching rollback is 0067_host_specs.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- The agent sends the specs in its hello. Null until an agent that does has
-- connected.

ALTER TABLE app.hosts ADD COLUMN specs jsonb;

GRANT UPDATE (specs) ON TABLE app.hosts TO deploybot_api;
