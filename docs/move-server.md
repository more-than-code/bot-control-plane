# Move Deploybot to another server

`scripts/move-server.sh` moves Deploybot itself (its settings, database, web certificates and the demo's files) to an empty Debian 13 server. Deploybot's own move tool (`docs/spec-database-backup.md`) moves other databases and refuses this one.

A person runs each step as root; no agent does. It was tried on 2026-12-30 between two test machines with a real agent and the server image of v0.2.75: the move, the way back, a second move, `send` cut off in the middle, a failing load, a restart of the new server, `clean` and, after the switch, Deploybot deploying its own three entries there.

## What has to be true

- The old server is set up as `docs/containers.md` says: the entries `api`, `mcp` and `demo` in the project `deploybot`, host env files, Caddy in front, and an agent that uses the public address of the API.
- The new server is Debian 13 with nothing on it. Its firewall lets it reach the old server's SSH port, and lets the web in on TCP 80 and 443 before the switch.
- No backup, deploy or release is running or starts during the move.
- An owner of the organization is there: approving the new server and unlocking the protected project need them.
- When the saved secrets are locked with a key in AWS (`BOT_KMS_KEY`): the key's policy allows the new server's address too, before step 3 below, which opens a locked setting. Take the old address out when the way back is no longer needed.

Run one step at a time, in one terminal; the script refuses a second one on the same server.

## Before the day (nothing is offline)

1. New server, `setup`: installs PostgreSQL 18 with TimescaleDB, Docker, Caddy, age and the agent, makes an empty database whose sort order does not depend on the system, and prints a link and a line. Open the link and approve the server with the access `deploy` for the project `deploybot`.
2. Old server, `settings` and that line, with `sudo` from your own login: locks the settings files, the database logins and the web certificates to the new server's key, lets the new server read the two locked files of the move over SSH and nothing else, and prints a code.
3. New server, `settings <user@old server> <code>`: puts them in place, makes the tables, starts Caddy and tells the agent what it may run. `BOT_API_SERVER_HOST` becomes the new server.
4. Deploy `api`, `mcp` and `demo` to the new server with Deploybot, in the version that the old server runs. They run on an empty database that nobody reaches. From here until the move, a release goes to both servers, and a changed settings file means steps 2 to 4 again.

## The move

Check first that `api`, `mcp` and `demo` are the same version on both servers: `load` refuses another one, and by then nothing can deploy.

1. Old server, `send`: stops the three containers, closes the database to Deploybot's logins, copies the database, the row counts and the demo's files, and prints a code. **Deploybot is offline from here.** If a step fails or the connection is cut, it starts everything again; run it again to see the code of a finished `send`. After a power cut or a kill, run `back` (without a word).
2. New server, `load <user@old server> <code>`: loads the copy in one transaction, compares the row count of every table, opens the database to the logins, starts the three containers and asks each address through its own Caddy.
3. Switch the DNS records of the four addresses to the new server, within 5 minutes of the load: after that Deploybot counts hosts that have not come back as offline and emails their owners.
4. Check the console, a host's connection, MCP and the demo, and set up the daily backup of the database on the new server.

The history of measurements (the schema `metrics`) is not copied: charts start empty.

## The way back

1. New server, `stop <code>` with the code of the last `send`: stops the containers, closes the database to Deploybot's logins and prints a word.
2. Old server, `back <word>`: opens the database there and starts everything.
3. The DNS records, if they were switched.

Two servers must never work on the same data, which is why `back` asks for the word. Only when the new server can't be reached any more and is switched off at its provider does the word `the-new-server-is-gone` do instead. Before the switch nothing is lost by going back; after it, what was changed on the new server stays there.

Between `stop` and `back`, run no `load`: the word would still count. After them, `send` and `load` can be used again as they are, unless the new server has been live. When it has, or when a release or changed settings come in between, start again at step 2 of "Before the day": `settings` on the new server empties its database before it opens the logins, so nothing deployed there works on the real data.

## Afterwards

When the new server has run well for some days, `clean` on both servers deletes the keys and files of the move and the new server's way in. Do it last: the way back needs those of the new server. The old database stays, closed, until you delete it.

The old server still holds the settings files, the certificates and the database. When the way back is no longer needed, delete them there: the entries' containers, the database `deploybot` and its logins, the settings files, the four certificates and Caddy's blocks for them, the locked files (`clean` does that), and the project's `host_env_*` lines in `runner.toml`. Until that is done, treat that server like Deploybot's own: no other access to it, and never through the SSH relay.
