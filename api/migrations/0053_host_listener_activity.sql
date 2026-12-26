-- Connections per listening port (api-v1 v1.88, agent-protocol v1.37, DD
-- owbr, spec docs/spec-host-check.md section 5.3). Additive: no older table
-- changes.
--
-- One row per port for each UTC day on which the host reported it as a
-- measured listener. looks counts the reports of that day, about one a
-- minute. seen_* say whether a connection from this host, a private network
-- or the internet was open at one of them. No address is stored. Rows are
-- kept 90 days.

CREATE TABLE app.host_listener_activity (
    host_id uuid NOT NULL,
    port integer NOT NULL,
    day date NOT NULL,
    looks integer NOT NULL DEFAULT 1,
    seen_local boolean NOT NULL DEFAULT false,
    seen_private boolean NOT NULL DEFAULT false,
    seen_public boolean NOT NULL DEFAULT false,
    PRIMARY KEY (host_id, port, day),
    CONSTRAINT host_listener_activity_host_fk FOREIGN KEY (host_id) REFERENCES app.hosts (id) ON DELETE CASCADE,
    CONSTRAINT host_listener_activity_port_chk CHECK (port BETWEEN 1 AND 65535)
);

-- Default privileges give the API role every right on a new table. It adds
-- looks and prunes, and never moves a row to another host, port or day.
REVOKE ALL ON TABLE app.host_listener_activity FROM deploybot_api;

GRANT SELECT, INSERT, DELETE ON TABLE app.host_listener_activity TO deploybot_api;
GRANT UPDATE (looks, seen_local, seen_private, seen_public) ON TABLE app.host_listener_activity TO deploybot_api;
