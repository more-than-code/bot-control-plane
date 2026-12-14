# Changelog

## Unreleased
- Multi-line text boxes (env values, file contents, routes and the file request page) now match the other fields: the same padding, and a red border when a save fails.
- The bell's agent upgrade problem now opens the host at its Agent row. On a phone, an opened cut name or image shows Copy on the same line.
- After you Regenerate, change or delete a secret env value (or its key or set), the old value stays hidden in the entry's logs, status, deploy history and audit details until the entry is redeployed on every host it ran on (a deploy within 5 seconds of the change does not count). Before, a container that printed it showed it in full.
- When a host refuses a deploy or rollback under its runner.toml, the message, the deploy history and readiness now say which rule refused it (images off, the project not allowed, the image, a pinned digest, a shared network or host networking) and what to change, instead of one sentence that always pointed at the image allowlist. This needs bot-agent with agent-protocol v1.33; older agents get the old sentence.
- The Allow access page for an agent now shows a card: who is asking, a clear warning for an unverified app, where you go back to, and who you're signed in as, with full-width Allow and Deny on a phone. Both buttons are disabled while your answer is sent, so a second tap sends nothing. An expired request says so with a link back to your projects.
- Right after an agent upgrade, a host's edge and its routes no longer show error for up to 5 minutes: while the host is busy finishing the upgrade the edge shows pending with the reason, and the API sends the config again within seconds. The previous config kept serving the whole time.
- After a host's root allows an image and restarts bot-agent, Check readiness again no longer keeps saying the host does not allow it; Allow on host gives the exact check and restart commands.
- When two projects deploy an entry with the same name to one host, the second project's copy now keeps its row (and its display name, health checks and history) when a lower `<project>-<entry>` name frees up, instead of moving to a new row for one report.
- A host policy change that never reached the host (it went offline just before the send) is now refused as offline at once, instead of blocking that host's Policy tab for 2½ minutes and ending as rolled back. If the API restarts while a change applies, the Policy tab now says the result is unknown instead of showing "applying" until you reload.
- When a host refuses a deploy or rollback before running it, the kept plan now stays usable for 30 minutes instead of 5, so there is time to upgrade the agent, change the host's runner.toml or fill in an env value before confirming again.
- The server's own log lines that name a token, secret or credential (such as `github login refreshed` and `connect github refresh is off`) now read in full in entry logs and the deploy log tail; the agent's log redaction used to cut them and break their JSON. Update any log search on the old wording (`github token refreshed`, `secrets key not configured`, `credential lookup failed`, `token exchange failed`).
- Readiness now says when a host's allowlist does not include the project, instead of reporting ready while every deploy is refused. In the console, Allow on host opens the host's Policy tab with the project staged; over MCP, `check_readiness` and `host_policy_snippet` give the same link, staging the image too when it is also missing.
- Two projects can now deploy an entry with the same name to one host. The second project's copy shows as `<project>-<entry>` (for example `skill-forge-serve`); its entry shows as deployed and its routes go live, where before it stayed "Not deployed" with routes pending.
- The MCP server's request log line now comes from product-kit, like the API's: it adds `route=/mcp`, logs the HTTP method as sent (it was `other` for an unusual method), and a request whose handler crashed before answering logs `status=500` instead of `aborted=true` (one that crashed after it began answering logs the status it sent, with no marker). `rpc`, `tool` and `client_closed` are unchanged.
- Agents send you a link instead of written console steps: the MCP instructions point them to `request_env_value`, `request_file` and `connect_registry`, and `list_problems` gives each problem's console link as `console_url`.
- A deploy still running when `confirm` stops waiting is no longer an error, so agents stop confirming it again and read `deploy_history` instead. A second confirm of an agent upgrade says it was already started.
- `get_catalog_entry` and `set_entry_image` take `entry` like the other entry tools (`name` still works), and `check_readiness` says what to do for a closed shared network, host networking, or a host without containers.
- `request_env_value` on a plain key with a value tells the agent to use `update_env_set` instead of sending you to the console.

- Host Policy tab: a link stages its change once and says what it staged, what the host already has and which values it left out; the change list says plainly when adding the first project limits deploys to it and when removing the last one opens the host to every project; Apply shows "Applying…" while the host answers and stays off, with a note, while the host is offline.
- A deploy refused because the host's allowlist leaves the project out now points at the host's Policy tab (with a link that stages the project) instead of runner.toml, and a refused deploy no longer shows "exit none".
- A regenerated or revealed secret stays on screen until you tap "Done, I saved it"; Escape no longer closes it and loses the value.
- Links from agents say when they cannot be used: an env-key link names a key that is gone or an action that is not offered (and no longer puts focus on Reveal once), an Assign link whose domain, project or name no longer fits says so, and a link to an admin-only tab (host Policy, project Settings, org Hosts and Settings) says who can use it. A tap outside the Assign dialog no longer drops the rows you typed.
- After a successful agent upgrade a toast says the new version is running, so the message no longer vanishes when the page reloads.
- Setup requests: Decline waits while an approval of the same request runs, each step's result is kept as soon as it runs (so a retry never tries to create the project twice), and the Done page links to the new project and the host.
- The server takes go-jose v4.1.6 (through product-kit server v0.17.0) for three published advisories in the library that checks Google sign-in tokens. Request log lines now show an HTTP method that net/http does not name as `other`.
- Approval enrol counts every address of an IPv6 /64 as one address for its limit of 5 new requests per 10 minutes, so one network can no longer fill the waiting list for everyone.

## v0.2.57 — 2026-12-14
- Agents can propose a new project's setup (the project, host access, host policy and a domain) in one link; you review it and tap Approve. The link works for 24 hours and only for you; untick any step to leave it out, and every step only adds.
- Before a project has any route, `list_routes` now links the org's Domains page, so an agent can send an org owner or admin straight there to add, verify and assign the project's first domain.
- Connect GitHub under a container's Image field opens GitHub in a new tab again instead of a "method not allowed" page, and `deploy_entry` now shows why each recent deploy failed before you confirm.
- The API's request log line now names the matched route under `route` (it was `pattern`), the same line as the other products built on product-kit. Update any log search that filters on `pattern=`.
- Resizable drawers (Logs, Deploy, Program, Container, Permissions): Home on the edge handle makes the drawer narrowest and End widest, screen readers hear its real width range, and a drag cut short keeps the width it reached.
- Upgrade bot-agent no longer looks like it runs on an offline host: the console offers it only while the host is online, shows the API's error when the upgrade cannot start, and says "The upgrade did not start" when nothing happens within 30 seconds.
- Image tag and access lookups refuse a registry whose name points at any private or reserved address, even when it also has public ones, and a few more reserved ranges are refused. Public registries such as Docker Hub and GitHub's work as before.
- Migration 0046 (setup requests): migrate, then the API. No bot-agent release is needed; hosts stay on bot-agent v0.2.23.

## v0.2.56 — 2026-12-06
- The console works on a phone: below 640 px the bell, project switcher, account menu and row menus open as bottom sheets, tables stack into rows with a Sort button, dialogs sit above the keyboard, and buttons and fields are 44 px tall.
- Add a host shows one way in: `install.sh enroll --approve` on the host, then approve it from the printed link. The console no longer makes join tokens; hosts already enrolled with one keep working.
- If someone else approved a host before you, approving or denying it now says "already approved by someone else", and with bot-agent v0.2.23 `install.sh check` on the host shows which org it joined.
- The console's buttons, fields and tables and the API's token code now come from the shared product-kit library. Nothing changes in how they look or work, and existing sign-ins and tokens keep working.
- No migration. Goes with bot-agent v0.2.23, in either order.

## v0.2.55 — 2026-12-06
- Enrol a host without a join token: run `install.sh enroll --approve` on the host (bot-agent v0.2.22 or later) and open the link it prints, on your phone or computer. An org owner or admin checks the host, picks the org, name and project access, and taps Approve host.
- See why a past deploy failed: each finished deploy in an entry's History has Show log, and a failed deploy in the bell shows the deploy's own reason and opens its log.
- When the agent restarts or rolls back an unhealthy container by itself, the container's last log lines are kept with that action (needs bot-agent v0.2.22), so Show log and MCP `deploy_history` show why.
- Agents connected over MCP get the enrol server URL from `list_orgs`, and the console's Add a host card shows a ready enrol command (also over `ssh -t`) before you make a token.
- MCP results also carry their data as JSON text, so clients that pass on only text (such as mcp-remote) see org, project and host ids.
- The console's instructions for AI agents and llms.txt point to a short enrol runbook, and llms.txt shows a plain MCP config for clients other than Claude Code.
- The server now ignores agent hello flags it does not know, so from this release on a new agent flag no longer needs the server released first.
- Migration 0044 (enrol requests). Deploy migrate before the API. Goes with bot-agent v0.2.22: deploy this server before upgrading any host to v0.2.22, and do not roll it back below v0.2.55 while hosts run v0.2.22.

## v0.2.54 — 2026-12-03
- Clone a service or job: the entry's menu has Clone, and MCP has `clone_catalog_entry`. The copy keeps the image, settings, env and secrets, starts with its own empty volumes, and does not copy routes, permissions or health checks. Over MCP you confirm the plan first.
- A deployed entry no longer shows Not deployed when a hand-run container on the host had the same name. The old row is renamed (for example `adminer-3`) and kept with its history.
- Migration 0043 (clone plans). Deploy migrate before the API. Hosts stay on bot-agent v0.2.20; v0.2.21 keeps a rolled-back container's own log.

## v0.2.53 — 2026-12-02
- The Deploybot server can now serve the console itself, from the same binary, so the console no longer needs its own Node process. It stays off until the operator turns it on (`BOT_API_CONSOLE_EMBED=on`) and points the console's hostname at the API.
- After that switch, sign-in works as before; your theme choice may show System once.
- Releases now publish one image, `deploybot-server`. The `deploybot-console` image and the console bundle are no longer built; keep running the v0.2.52 console image until the switch, and keep it as the way back.
- No migration, no agent change. Hosts stay on bot-agent v0.2.20.

## v0.2.52 — 2026-11-28
- The console's host Policy tab works again on a host whose runner.toml does not set `console_policy = true`. It showed "The API returned an unexpected response." because the API sent `images` as null instead of [].
- The project, host and organization pages have a Refresh button that reloads the page's data in place, so you no longer need a browser reload to see new entries, deploys or host state. Rename fields keep what you typed.
- No migration and no contract change. Hosts stay on bot-agent v0.2.20.

## v0.2.51 — 2026-11-26
- On unhealthy, Restart or Roll back now works with the image's own HEALTHCHECK when the entry has no health check command. If the image has none either, the deploy fails and says why. Such a deploy needs bot-agent 0.2.20 on the host.
- Deploybot finds the latest signed bot-agent release on GitHub by itself, so "Update available" follows new releases with no settings change. `BOT_API_LATEST_AGENT_VERSION` is now a floor. An optional GitHub webhook makes the check immediate; otherwise it runs every 15 minutes.
- The release workflow now checks each image as the manual build did: same server binary as the release, non-root user, console HEALTHCHECK kept, and the pushed digest is the one that was built.
- Goes with bot-agent v0.2.20. Deploy this server before upgrading any host to v0.2.20, and do not roll it back below v0.2.51 while hosts run v0.2.20.

## v0.2.50 — 2026-11-26
- Changing a host's alert settings needs your confirm in the console. MCP `set_alert_settings` no longer changes anything: it shows the proposed change and a console link that opens the host's Alerts card with the change filled in, and nothing is saved until you tap Save.
- A deploy the host refused keeps its plan again, so you can confirm it once more after fixing the cause (the database grant it needed was missing).
- Applying host settings from the Policy tab works again with two or more images or projects.
- v0.2.49 was never published; its changes are the first three above.
- Releases are now tagged, built and published by a GitHub workflow. Each release lists its server and console images on ghcr.io by digest (linux/amd64 and linux/arm64), and the build is reproducible.
- Goes with bot-agent v0.2.19, whose helper also trusts the new CI release key. Upgrade every host to v0.2.19: hosts on older versions refuse the agent releases after it.

## v0.2.48 — 2026-11-24
- See what fills a host's disk: the host page lists each mount's used and total size, and org owners and admins can check what Docker uses there and what can be reclaimed, as `docker system df` shows it. The Docker check needs bot-agent 0.2.17; MCP has a new `host_disk_usage` tool.
- Deploybot watches its own metrics retention: if the database stops deleting metrics older than 7 days, the owners and admins of the organization that owns the server's host get a problem in the bell.
- A release in the bell shows how long ago this server started running it, so two releases on the same day are told apart and sort by when they went live.
- Every notification's time stays visible, even when its text is long.

## v0.2.47 — 2026-11-24
- A deploy the host refuses as invalid names the spec field that failed (needs bot-agent 0.2.16), and a deploy the host refused keeps its plan, so you can confirm it again after fixing the cause.
- Regenerate is offered only for values Deploybot generated. A secret you entered yourself, such as a provider's API key, is changed with Edit, so it can no longer be replaced by a random value by mistake.
- The Regenerate dialog says nothing changes until you redeploy the entries that use the key, and warns that a value also set somewhere else (a database user, a first-start setting) must be changed there too.
- The notification bell loads again (it failed on v0.2.46).

## v0.2.46 — 2026-11-24
- Host resource alerts: Deploybot opens a problem when an always-on host runs low on memory or disk, or stays busy on CPU or load, and resolves it after recovery. Org owners and admins can set per-host thresholds on the host page, and the memory chart shows available memory.
- Deploybot can run its own server in containers: image entries can use the host's network when the host's owner allows it, secrets can come from root-only files on the host, and a deploy started before the server goes away is still recorded when the host reports back. This needs bot-agent 0.2.15.
- Host settings from the console: a host's owner can let org owners and admins change its edge, images and projects in the console. This needs a bot-agent that supports it.
- Assign one name of a domain (for example api.example.com) to a project, not only the whole domain or a wildcard.
- When ghcr.io refuses a GitHub connection, the console says why (for example, the GitHub organization has not approved the app).
- Regenerate a generated secret value from the console.
- MCP: request tools return their console link at once, results link to the console page they concern, a step only the person can do (such as revealing a generated value) comes with the link to send them, and an invalid image entry names the field that is wrong.

## v0.2.45 — 2026-11-23
- Delete stale image versions from the image picker: an org owner or admin can remove a ghcr.io version after allowing it in the GitHub connection. A version that is running, is a rollback target or is among the last 5 deploys is kept, and the message says why.
- The image picker lists ghcr.io tags newest first.
- New MCP tools `get_catalog_entry` and `set_entry_image`: read one entry in full, and move an image entry to a new version without rewriting the rest of its spec.
- Create an organization from the console, in the header's Org menu or on the projects page.
- The project and organization Hosts tabs keep host status and "Update available" current while open.
- New MCP tool `list_image_tags` lists an image's registry tags, newest first, so an agent can pick a version to deploy.
- A failed deploy now says why: Deploybot keeps the reason, the final container status and the end of its log, and shows them in the deploy history. This needs bot-agent 0.2.15 on the host.
- Upgrade a host's agent from the console or MCP. The host owner turns this on in `runner.toml`. The agent checks the release's signature, installs it, and goes back to the previous version if the new one does not come up. This needs bot-agent 0.2.15 on the host.

## v0.2.44 — 2026-11-22
- Edit, version and apply a host's config files from the console. The host owner chooses which files in `runner.toml`, and only organization owners and admins can change them.
- Each apply is checked by the host's own command, restarts the file's service, is confirmed healthy, and puts the previous file back if anything fails.
- Secret config files keep their values encrypted and never show them: you set or remove keys, then save and apply.
- A new "needs action" problem now shows as a notice on any open console page, and you can turn on desktop notifications for them in the bell menu.
- Reconnect after moving between pages works again.

## v0.2.43 — 2026-11-21
- Connect GitHub logins now stay signed in: Deploybot renews GitHub's 8-hour access token before it expires, including for projects that rarely deploy.
- If GitHub ends the sign-in (the app was revoked, access was removed, or it was unused for 6 months), the bell says so and asks you to reconnect GitHub in Settings.
- A GitHub login connected before this release still expires as before: reconnect GitHub once in the project's Settings.

## v0.2.42 — 2026-11-21
- The bell now shows problems: a host that stopped reporting, a registry login that was refused, and a deploy that failed or rolled back. Each says what to do, and resolves on its own when fixed.
- New MCP tool `list_problems` lists the open and recent problems of a project or organization.
- A deploy, rollback or remove that is still running shows in the entry's history with the time it ends by, and the dialog follows it to the end.
- Trying to deploy while another operation runs now says what is running and when to try again.
- The console no longer gives up on a long deploy: it answers within 80 seconds and shows the outcome when it arrives.

## v0.2.41 — 2026-11-21
- Rename a host from the organization's Hosts table. A revoked host no longer keeps its name, so a re-enrolled machine can take it back.
- Remove a revoked host from every host list. Its history and audit records stay.
- Connecting GitHub now says why an attempt failed, in the console and over MCP.
- The page for filling in a requested value says when the value has a line break.
- Keys ending in `_FILE`, `_PATH` or `_DIR` are no longer treated as secrets because of their name, and the Secret box is no longer ticked for you; a hint says when a key looks secret.

## v0.2.40 — 2026-11-19
- The console header shows your organization and project on every page, and switches project from any page.
- A bell in the header collects new releases and, for organization owners and admins, hosts whose agent has an update. What you mark read stays read on every device.
- The "What's new" dot moved from the account menu to the bell.

## v0.2.39 — 2026-11-18
- The landing page shows the console's Catalog & services tab again, and the site and llms.txt describe public addresses and routes.
- Turning the edge on while another program holds port 80 or 443 now says what to do next.
- An expired confirmation says so and asks you to run the tool again, instead of "not found".
- Making a key secret while its value is empty is refused, in the console and over MCP, so no empty secret is created.
- Revoked hosts no longer show "Update available".
- Smaller console fixes: a neutral message when an entry name is taken, an accessible name on the env-set Delete button, clearer Edge card text, and the tag list shows how many tags match your filter and says when a long list is not complete.

## v0.2.38 — 2026-11-17
- Public addresses: verify your own domain with a DNS TXT record, assign it to projects, and give an entry an HTTPS address, served by a per-host edge with automatic certificates.
- Routes go through plan and confirm, in the console and over MCP (`set_routes`, `list_routes`), with two options: client IPs from Cloudflare, and no-store paths.
- An org admin turns the edge on per host; it is refused while another program holds port 80 or 443, and the message names it.
- Open WebSockets stay up when routes change.
- The site and llms.txt describe the current features, with a components diagram.
- Works with bot-agent v0.2.11 (needed only for the edge).

## v0.2.37 — 2026-11-17
- A "What's new" page in the console, opened from the account menu; a dot on the menu marks a release you have not seen yet.
- A new MCP tool `whats_new` lists recent changes, and the MCP server tells AI clients its version and newest changes when they connect.
- Hosts show "Update available" when a newer bot-agent release exists, in the console and in `list_hosts`.
- Works with bot-agent v0.2.10.

## v0.2.36 — 2026-11-16
- Edit or delete an env set over MCP through a confirm plan (`update_env_set`, `delete_env_set`); a plan is refused if the set changed since.
- Replace a secret through a value request; the audit log marks the value as replaced.
- Env sets list the entries that use them (`used_by`), and the readiness check flags a client ID and its secret that come from different places.
- Entry-private secrets: fill or generate a secret for one entry only, with a show-once reveal.
- Shared networks in the console: choose networks for an image entry and ask a host's administrator for one it does not offer yet.
- An Open requests page lists the values, files and GitHub connections an AI agent asked you for.
- A compact readiness panel, and secret fields no longer trigger the browser's save-password prompt.
- An expired or already used confirmation now answers `conflict` with a clear message.
