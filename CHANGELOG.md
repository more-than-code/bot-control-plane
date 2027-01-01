# Changelog

## v0.2.81 — 2027-01-02
- An organization's SSH tab lists the servers that still trust an SSH relay they no longer belong to, in every browser and for the next owner too, until you say that the removal block has run there. For now only the server's owner can set up a relay.
- On the approval page you can give a new passkey the name of its relay, so you can tell two relays apart. The setup page says what to do when you already have a passkey.
- Copying a project's volume to another server no longer shows a finished copy as failed when the two servers' connection closes at the last moment.
- The assistants now answer correctly how to get back to an open terminal and which approvals need your passkey, and keep a Chinese answer in one script.
- Migration 0095: migrate, then the API, then MCP. Rolling back: MCP and the API; the earlier release ignores the new table.

## v0.2.80 — 2027-01-01
- An organization's SSH tab guides its owner through setting up an SSH relay, step by step, and adding hosts to it. For now only the server's owner can use it.
- A change your AI agent proposes for you to save, such as how long logs are kept, opens a page with only that change and one button. What a deploy needs on a server, such as access or a domain name, comes as one approval link.
- In the console, the assistant can also prepare changes to the setup: a service's settings, web addresses and health checks, a new, copied or deleted entry, or removing its container. You see each value before and after, and nothing changes until you press Confirm.
- Ask the assistant for bigger jobs too: a new project with its servers and domain, a database's backups, a restore or a move, a volume copy, approving or removing servers. Its card opens the page where you read the request and approve it.
- A server's SSH tab takes you back to your open terminal, in the same browser tab. It lists the three newest sessions first, and a button opens the rest.
- When an organization changes hands, its new owner is told if the person before set up its SSH relay.
- For whoever runs a server: Server settings says who may have an SSH relay: only you (the default), the owners of every organization, or nobody, which disconnects every relay at once. `BOT_RELAY_OWNERS` sets it from the file.
- Migrations 0093 and 0094: migrate, then the API, then MCP. Rolling back: MCP and the API, then the down script of 0093, which stops while two relays name the same server.

## v0.2.79 — 2027-01-01
- Open a terminal on your server from its SSH tab and type in it yourself, on a computer or a phone. Your passkey opens it for the time you choose, only in the browser tab that asked. What you type and see is not kept. No AI agent sees it.
- The assistants on the site, in the demo and in the console now answer questions about new features, such as the SSH relay, and explain technical words such as DNS.
- In the console, ask the assistant to deploy, roll back, restart or stop an app, run a job or change its version. It shows a card, and nothing runs until you press Confirm. On a server of your own this stays off until you turn it on in Server settings.
- Delete a project's logs after 7 to 365 days: a setting of the project, off until you turn it on. An app with lines near the limit gets a new container in the hour you choose and pauses for a few seconds. Needs bot-agent v0.2.33. New tools: `get_log_limit`, `set_log_limit`.
- The log lines saved with each deploy are now deleted after 30 days. The deploy and its result stay. For whoever runs a server: set `BOT_API_DEPLOY_LINES_KEEP_DAYS` before the upgrade if you need older lines, or change it later on Server settings.
- The SSH relay's server stays on, so you no longer start it before an agent can ask for a session. It restarts about once a day to install updates, never under an open session or a running command. This needs the relay's new start script, once.
- For whoever runs a server: a terminal needs the relay's new program and the new approval page. It goes on for `BOT_RELAY_TERMINAL_AWAY_MINUTES` when its page is gone.
- Migration 0092: migrate, then the API, then MCP. Rolling back: MCP and the API, then the down script, which forgets the limits. Lines already deleted do not come back.

## v0.2.78 — 2026-12-31
- Your AI agent can ask to run one command on Deploybot's own server. Your passkey approves its exact text, and you read the output before the agent does. It needs a one-time setup. New tools: `request_host_command`, `get_host_command`.
- For whoever runs a server: the relay's page makes the setup block for Deploybot's own server. An output you do not decide on is deleted after `BOT_RELAY_HELD_HOURS`.
- Migration 0087: migrate, then the API, then MCP. Rolling back: MCP and the API, then the down script.

## v0.2.77 — 2026-12-31
- Deploybot's web server, database jobs (backups, restores, moves) and file copies now show as Built-in, in Catalog & services and on a server's Services tab: their state and last run.
- Turn a Built-in service off for one project, in Catalog & services. Its settings, addresses and backups stay, and other projects go on as before. When backups go off, the organization's owners and admins get an email.
- Your AI agent can take back a link it gave you by mistake or that is no longer needed. Nothing you approved is ever undone. New tool: `withdraw_request`.
- Owners and admins can read the web server's log from its Logs button, for example to see why a site does not answer. It never lists visits. The server needs bot-agent v0.2.32.
- After you turn SSH access to a server off, turn it on again on the server's SSH tab with the passkey you made for the relay. No script is needed, once the relay runs this version. From then on a server stays off until you do, also when the relay gets a new file.
- For whoever runs a server: the pictures in My reports are kept in Cloudflare R2, not in Supabase. The old ones no longer show, and new ones are kept once you save an R2 key on Server settings and restart. The `BOT_FILES_` settings have new names; the old ones are ignored.
- For whoever runs a server with a key in AWS: the connection for reports about Deploybot is locked with it too, so `BOT_SEAL_KEY` can leave the settings file.
- Migrations 0090 and 0091: migrate, then the API, then MCP. Rolling back: turn every Built-in service on, then MCP and the API, then the down scripts. Connect Defect Drainer again if it was locked with a key in AWS, and save the old `BOT_FILES_` settings again.

## v0.2.76 — 2026-12-31
- One link now takes several values, such as an access key ID and its secret: your AI agent asks once, you fill one page, and all are saved, or none. A hidden text that is also in a readable field is refused.
- When you approve a new server, choose several projects, each with its own access level. Once it has joined, the page names the projects its own rules still lack.
- Setting up where database backups go takes one link: your AI agent fills in the bucket, you add only its key. New tool: `request_backup_storage`. A database address may take its password from a saved secret with `${KEY}`; once the database is saved, only you change its address, in the console.
- On console.deploybot.dev every account now has the assistant. Ask how something works or what is wrong with your servers. It sees only what you may see. On a server of your own, set `BOT_ASSISTANT_TRIAL=off`. In the demo and on deploybot.dev it also answers in Traditional Chinese.
- Long tabs of a host, a project and an organization list their sections in a sidebar, so you see what is there and jump to it. On a phone it is the menu "Jump to". On a host's Overview, the time range now sits right above the charts.
- When a saved secret of an app can't be opened, its log stays hidden and the message says what to do: save the app's values, files and registry login again, then deploy.
- For whoever runs a server: secrets can be locked with a key in AWS and a recovery key; nothing changes until `BOT_KMS_KEY` is set. Server settings lists what the server's own file sets. The assistant's limits count without a restart. The SSH relay's start script uses the API's own address.
- Migrations 0086, 0088 and 0089: migrate, then the API, then MCP. Rolling back: MCP and the API first; the migrations can stay. Ask again for several values that still wait. Once a recovery key is confirmed, an older version can't read new secrets. No bot-agent release is needed.

## v0.2.75 — 2026-12-30
- Copy an app's files to another of your servers: your AI agent asks, you approve with your passkey. The app stops, every file is copied and compared, and the old files stay. New tools: `request_volume_copy`, `get_volume_copy_request`.
- Your AI agent finds the best way by itself: the new tool `how_to` says which Deploybot tools reach your goal before it gives you steps to do by hand.
- When you need a password, your agent has Deploybot make a strong one and sends you the link to copy it.
- In a protected project, showing a generated password for the first time asks for your passkey. Before, it stopped with a message. An owner or admin can show it again later, and the box now says so.
- On a phone, the tabs of an organization, a project and a host sit in a bar at the bottom of the screen; More opens the rest when there are more than five. A host's tab SSH access is now called SSH, and an organization has a tab SSH with its relay, beside Hosts.
- The console's assistant takes numbers, such as how many hosts you have, from Deploybot instead of counting itself, takes a wish to see a page, and refuses in your language only. The demo page's chat stays in view.
- For whoever runs a server: Server settings is one page again. Six more limits can be changed there: backups by hand, SQL runs and requests, and what an AI agent creates. The values stay as they were. A Save that raises a limit also sends the owner an email.
- Migration 0085: migrate, then the API, then MCP. Rolling back: the API first, while no copy runs; the migration can stay. Check limits you lowered first: an older version does not know them. No bot-agent release is needed.

## v0.2.74 — 2026-12-30
- The owner of a Deploybot server can set up an SSH relay in the console. Through it an AI agent runs commands on a host in a session you approve with your passkey, even when Deploybot's agent there is down. You see each command and its output live, with End now.
- A host's page has a tab, SSH access: who can get in, the sessions so far, each with its log, and Turn off.
- Server settings has a page for each section. There the server's owner changes the limits of the visitors' chats, the assistant, emails and reports. A saved value counts before the variable.
- For whoever runs a server: limits on notice emails, reports and SSH sessions (`BOT_RELAY_*`) are now settings, at the same values. The key for the demo's kept chats moved to Server settings; a key in use stays valid.
- The chats for visitors take plain questions more reliably, such as "How do I start?". Some were refused by chance. The note above the box is shorter, with a small button, Don't keep. It says the same as before.
- In the dark theme, the Deploy form shows clearly which server, version or saved secret is chosen.
- Ending the public demo from its console now shows the same end message, with "Create your account", as ending it on the demo page.
- No migration and no bot-agent release is needed. A release now also holds the SSH relay's program. Before rolling back, check the limits you lowered on Server settings: an older version does not know them.

## v0.2.73 — 2026-12-30
- My reports shows the pictures you sent, once the server's owner sets up a place for them on Server settings: a private bucket in a Supabase project. Deploybot keeps a small, encrypted copy of each, only you can open it, and it goes with the report.
- On deploybot.dev, a link in the assistant's answer opens that page beside the open chat, and you can speak your question where your browser offers it. The browser's maker may process the sound; Deploybot never gets it.
- Migration 0084: migrate, then the API, then MCP. Rolling back: the API first; it can stay. No bot-agent release is needed.
- Four new MCP tools let an AI agent run commands on a host in a session you approve with your passkey: `request_host_session`, `run_host_command`, `get_host_session`, `end_host_session`. They need an SSH relay, which cannot be set up in the console yet; until then they say so.

## v0.2.72 — 2026-12-30
- The chats for visitors no longer stop after a number of messages. Only their cost has a limit, one amount a day for both. When it is used up, they say when they are back.
- The page gets its full width back when you make the window narrower with the assistant open and then close it. Until now it stayed squeezed on the left until you reloaded it.
- Logs and deploy history open faster in projects with many secrets or large secret files. When one app has more than 8,192 secret values, counting each line of a secret file, its log lines read `[REDACTED]`.
- For whoever runs a demo: the visitors' daily amount is the setting `DEMO_CHAT_DAY_USD`, in US dollars. With a key made on Visitor questions, the owner sees today's spending and changes the amount on Server settings, with a passkey.
- For whoever runs a server: what one person may use of the assistant is now a setting: cost a day and in 30 days, messages and prepared changes a day, and answers at once. The values stay as they were. Names: `api/README.md`, "The assistant".
- For whoever runs a demo: visits a day for an address, visits an hour in all, and joins of the line are settings too, with the same values as before.
- No migration. The API, MCP and the demo can go in any order, also when rolling back. No bot-agent release is needed.

## v0.2.71 — 2026-12-29
- In the public demo's console, visitors can now deploy a version, restart, roll back, stop and remove the app. It also has Settings, Hosts with charts, and the demo's assistant. The demo page follows your browser's language.
- Speak instead of typing to the assistant, in a report and in the demo's chat, where your browser offers it. The browser's maker may process the sound; Deploybot never gets it.
- The assistant answers in the language of your latest message and draws each button once. Before drafting a report, it checks those you already sent. Every AI chat is now called Assistant.
- The chats for visitors say plainly what Deploybot does, such as database backups, what it costs, how it compares, and what to do about a key pasted by mistake.
- My reports has a page of its own, beside My chats, and shows what you added to a report later, with its date. You can paste a screenshot straight into the form, or into Add more.
- A host's page and MCP `list_hosts` show its cloud provider (AWS, Google Cloud, Azure, Alibaba Cloud), city and country, once its bot-agent is updated to a release that reports them. The public demo shows the server you are using.
- For whoever runs the server: a page, Visitor questions, can show what people ask the assistant on the website and in the demo, with a weekly summary by email. It is off, and nothing is kept, until you make a key there.
- Migrations 0082 and 0083: migrate, then the API, then MCP. Rolling back: the API first; both can stay. No bot-agent release is needed.

## v0.2.70 — 2026-12-29
- Run SQL on a project's database from its Databases tab, whoever hosts it. It only reads until you allow changes: try them first, undone, then run and keep. For owners and admins, with a passkey.
- An AI agent can read one database for 30 minutes after you allow it, and propose a change that you see in full, can try, and approve with your passkey. MCP: `request_sql_access`, `run_sql`, `request_sql_change`, `get_sql_request`.
- A database can have a second login that can only read, for reads and agents. Agents never read through a superuser. MCP: `read_url_ref` in `request_database_setup`.
- Your own account is now called by the email address you signed up with, or by your username if you signed up with GitHub. Turning it into an organization is offered only where you share a project: on its Members tab.
- The header's right side is icons only. Help is now Assistant, with a robot icon. Help and feedback starts with the report form, and your chats have a page of their own. Pages below a main page show where they are above the title.
- The public demo is now in English, Simplified and Traditional Chinese, and starts in your browser's language. Its assistant and the chat for visitors answer more questions, such as "Do I need Kubernetes?" and "What does it cost?" (it is free to use).
- For whoever runs the server: Server settings lists its sections, and a form opened by its link says what the setting does. The public demo counts visits and a few presses with GoatCounter: no cookies, and never what people type. A demo you run yourself counts nothing.
- Migration 0081: migrate, then the API, then MCP. Rolling back: the API first; it can stay. No bot-agent release is needed.

## v0.2.69 — 2026-12-29
- Your account: a place for projects that are yours alone. To share one, turn the account into an organization; you get a new, empty account.
- A person in a project is now a member of its organization too. Owners and admins of the organization bring in new people and make invite links; a project admin adds people who are already members.
- A project can be opened to its whole organization, for reading only. That includes logs an entry shows to viewers, people who join later, and members' AI agents. Every project starts private.
- Email addresses in member lists are now shown to owners and admins only. Leaving an organization ends every role in its projects. MCP: `list_orgs` marks your own account; `list_projects` shows who can see a project.
- Approval pages are much shorter on a phone. Show everything opens the full page, and the device remembers it.
- A one-time link can now save a value that is not a secret, such as an OAuth client ID. The page says who can read it, and refuses one that looks like a password, a token or a key. MCP: `request_env_value` takes `plain`.
- Whoever runs a server: this version moves people at its first start and waits for `BOT_API_ACCOUNTS_ADOPTION=approved`. Read the list of who moves first. Rolling back: run the undo file before an older server starts. More: `api/README.md`, "Your account and organization members".
- Migrations 0078 and 0080: migrate, then the API, then MCP. Rolling back: the undo file above, then the API; both can stay. No bot-agent release is needed.

## v0.2.68 — 2026-12-29
- When a program prints a saved secret, its logs and deploy errors now show `[REDACTED]`, in the console and to AI agents. Until now the start of a long one showed, and a private key showed line by line.
- The page where you enter a value for an agent says if it goes to a shared env set or to one catalog entry. After you save, a link opens the key where it is kept. MCP: links to an entry's own secret open on that secret.
- No server yet? First steps links to demo.deploybot.dev: deploy a sample app to a real server, no account needed.
- For whoever runs the server: the assistant in the console's Help can read logs, and can prepare a deploy, restart, stop or rollback that you confirm on a card. Both need its Claude API key; changes stay off until you choose who may ask for them, on the Server settings page.
- For whoever runs the public demo: visitors can ask an assistant in the page's chat, which can press the demo's buttons for them. It is off until the demo has its own Claude API key (`DEMO_CHAT_API_KEY`). More: `demo/README.md`, "The chat".
- For whoever runs the public demo: visitors can open their own demo project in the console, view only. It is off until `BOT_API_PROJECT_VIEW_CLIENTS` names the demo's client on the API and the demo has `DEMO_CONSOLE=true`. More: `demo/README.md`, "The visitor's console".
- Migrations 0077 and 0079: migrate, then the API. Rolling back: the API first; both can stay. No bot-agent release is needed.

## v0.2.67 — 2026-12-28
- No passkey? You can now delete a project or an organization by typing its name. If you have a passkey, or a project is protected, Deploybot still asks for it.
- Profile, first in the account menu: change your name and picture, and see what you did in the last 30 days. Your picture shows beside your name in member lists.
- The account menu shows the email address of the account you are signed in with, under your name.
- An agent that asks for a host's numbers over a long time now gets the whole range; the newest part was missing. MCP: `query_metrics` says when a small step leaves out the older part.
- Migration 0076: migrate, then the API. Rolling back: the API first; it can stay.

## v0.2.66 — 2026-12-27
- Charts on a host's page: Network and Disk IO show in every time range, 7 days loads faster, and a tapped range always loads. OpenVZ hosts get Disk IO with the next bot-agent. MCP: `query_metrics` gives rates at short steps too.
- Add up to 4 pictures to a report in Help and feedback, or to one you sent. We remove place, time and device from them, but not what they show, so check for passwords first. Deploybot keeps no copy.
- Emails from Deploybot have a new look: the logo, a clear button, a colour for each host problem, and a dark version if your mail app supports it.
- My reports in Help and feedback is a short list now: press a report to read it, add to it or delete it. Reports show their line breaks, not two odd characters; the ones you sent arrived as you wrote them.
- On a host's page, Agent upgrades is one line that you open to see the list. It opens by itself when the last upgrade went wrong.
- If you run your own server: save the robot check's keys, the agent release webhook's secret and the assistant's Claude API key on the Server settings page, with your passkey. They are used after the server restarts.
- For whoever runs the server: an AI assistant for the console's Help is ready to try. It is off until you save a Claude API key; then only you, the server's owner, have it, until you set `BOT_ASSISTANT_TRIAL=off`. More: `api/README.md`, "The support agent".
- Migrations 0072 and 0074: migrate, then the API. Rolling back: the API first; both can stay. Their down files delete the assistant's chats and the saved keys. No bot-agent release is needed.

## v0.2.65 — 2026-12-27
- Something wrong, or an idea? Help and feedback in the account menu sends it to us without your name or email. You can see, add to or delete what you sent. Your agent can send one when you ask. MCP: `send_report`.
- First steps now follow you into your first project, and each step ticks by itself. Add a host opens its own screen, one step at a time, and every command is ready to paste.
- One setup link can cover several hosts, and can also turn on a host's edge, so a new project's web addresses go live with the same tap. MCP: `propose_setup` with `host_ids` and `edge_on`.
- Every approval page shows at a glance what approving does, how serious it is and what it touches. A double click on a button that sends a form no longer sends it twice.
- If you sign in with Google or GitHub, you can add a second email address with a password on Sign-in methods. "Forgot your password?" names how you sign in when you have no password. The bell also shows when your password was reset.
- Making someone the owner or an admin of a project or organization asks for your passkey first. Admin invite links you made earlier still work: revoke those you no longer need.
- For the person who runs the server: the Users page shows how far each user got, never secrets, files or logs. Reports and a captcha for busy sign-up days are off until you set them up: `api/README.md`, "Reports about Deploybot" and "Email sign-in".
- Migrations 0065, 0068, 0069 and 0071: migrate, then the API, at a quiet time (0069 builds two indexes). Rolling back: the API first, then the 0068 and 0065 down files. Tell your users what the Users page shows: `api/README.md`. No bot-agent release is needed.

## v0.2.64 — 2026-12-27
- New project on the Projects page works again. Until you have a project, that page shows the first steps and how to connect your AI agent.
- A project can be marked Protected in its Settings: then nobody changes it, its hosts or who is in its organization without a passkey. An agent asks you to unlock it for 30 minutes. MCP: `request_unlock`. More: `api/README.md`, "Protected projects".
- Adding several machines at once? Your agent can give you one link that lists them all, with the organization and project already chosen, and you approve them with one tap. MCP: `request_host_approval`.
- A setup link shows at a glance what approving does and how serious it is. A host's page shows its RAM and disk, and its machine, CPU and system once the next bot-agent runs there. The edge's status there updates by itself. MCP: `list_hosts` returns `specs`.
- GitHub sign-in asks which account to use. If you already have an account, signing in your usual way takes you to where you add GitHub. Adding or removing a passkey or a way to sign in asks for a passkey you already have.
- Emails come in one language, the one you use in the console. Sign up with an address that already has an account, and it gets an email saying how it signs in. Each kind of email has a daily limit, 100 in all; if your mail plan sends more, set `BOT_API_MAIL_DAILY_CAP`.
- The person who runs the server gets a Server settings page: which settings the running server uses, with keys and passwords only as Set or Not set. It asks for your passkey each time and changes nothing. Nobody else sees it. The top of the console says All organizations until you pick one.
- Migrations 0063, 0064, 0066 and 0067: migrate, then the API. An older API does not know the protection, so rolling back removes it. No bot-agent release is needed.

## v0.2.63 — 2026-12-27
- Sign in with GitHub, or add it to your account. The new page Sign-in methods in the account menu adds or removes a way in and changes your password. The bell tells you. Deploybot asks GitHub only for your email address.
- An agent can create an organization and projects for you, empty until you approve access. One setup link can now cover up to 16 projects on a host. MCP: `create_org`, `create_project`, and `propose_setup` with `projects`.
- An agent can ask to remove hosts that are gone for good: you get one link that lists them, and remove them with one tap. MCP: `request_removal`.
- An address that already has an account is joined only when Google runs that mailbox, such as Gmail. With GitHub or any other mailbox, sign in your usual way first, then add it. When a sign-in is refused, the page says why.
- Deleting a project or an organization now asks for your passkey, because it also ends the database backups. You still type the name.
- The person who runs the server gets a Users page: everyone who has an account, and when they last used it. Nobody else sees it. It appears once you set the owner with one SQL statement: `api/README.md`, "The Users page".
- A database restore or move no longer stops with "other sessions are connected" when the only other session was its own safety backup.
- Migrations 0059 to 0062: migrate, then the API. Google sign-in needs `BOT_API_CONSOLE_ORIGIN` on https. GitHub sign-in stays off until its settings are there: `api/README.md`, "Sign-in methods". Rolling back: run the 0061 down file straight after the API.

## v0.2.62 — 2026-12-26
- A project's new Databases tab backs up Postgres 17 or 18 on a schedule, encrypted, to your organization's own S3 bucket, and tests a restore every week. You can restore a backup or move a database there. MCP: `list_databases`.
- An agent can ask to back up, restore or move a database, or to copy named secrets between two projects: you approve with one link and your passkey. MCP: `request_database_setup`, `request_restore`, `request_env_copy`.
- An agent can add a domain and check its DNS record. You only approve which project may use the name, with one link. MCP: `add_domain` and `verify_domain`.
- A restore stops the services you tick, makes a safety copy first and replaces everything or nothing. After a final move, services stay stopped until you point them at the new database and deploy them. MCP: `request_database_move`, `run_restore_test`.
- A host's Check tab says which ports had connections, from where, and which had none in up to 30 days of watching. It needs bot-agent v0.2.26 and 14 days of watching. No caller's address leaves the host. MCP: `check_host`.
- On that tab, organization owners and admins can delete images no container uses. It is off until the host's root adds `image_cleanup = true` to runner.toml; upgrade to bot-agent v0.2.26 before adding the line.
- Deploybot can email owners and admins when a host goes offline or runs low on memory or disk. It is off until the server has `BOT_API_RESEND_API_KEY` and `BOT_API_MAIL_FROM`. Turn it off for yourself under Email notifications in the account menu.
- Migrations 0053 to 0058: migrate, then the API. Set `BOT_API_SERVER_HOST` before using restores or moves. Deploybot's own database is restored by hand: `docs/database-recovery.md`. Works with bot-agent v0.2.24 to v0.2.26, in either order.

## v0.2.61 — 2026-12-25
- A host's Check tab, for organization owners and admins, lists what no catalog entry made, what Docker holds that no container uses, and what is worth a look. It only reports and never deletes. MCP: `check_host`.
- Removing a container also removes the previous copy kept for rollback, and `remove_entry` clears one a deleted entry left behind (pass the entry's name). Needs bot-agent v0.2.25 on that host.
- Give your organization a unique name, such as `acme-tools`, in its Settings: first come, first served, one change every 30 days. A new organization picks one. `list_orgs` shows it as `handle`.
- Pages where you approve something stand alone, without the menus: they say who it is for, who it affects and in which role you approve, and let you switch to another account.
- A host's Services tab lists only what you deployed there from a catalog. Every other program on the host is on Processes, which now shows ports.
- Every MCP tool has a short title, such as "Deploy an entry". `request_env_value`, `request_file`, `connect_registry` and `propose_setup` now say that they change something (asking again replaces your earlier link), so a client can ask you first.
- Deploybot has a new logo: a white robot on a blue tile, the same in the browser tab, the header and on your phone's home screen. "Are you sure" dialogs have full-width buttons on a phone, and long ones scroll with the buttons in view.
- Migration 0052 (unique organization names): migrate, then the API. Works with bot-agent v0.2.24 and v0.2.25, in either order.

## v0.2.60 — 2026-12-23
- The whole console speaks Simplified and Traditional Chinese (简体中文, 繁體中文). A first visit follows the browser's language; the account menu and the sign-in page change it. Release notes and the API's own messages stay in English.
- The host page has a Services tab: everything on that host across your projects, with start, stop, restart, logs and remove.
- A link to a secret value opens at its key: the row is in the middle of the screen, highlighted, and says which button to use.
- Add and Grant buttons sit above their lists: members, invites, passkeys, host access and host policy.
- An entry can publish a port on its host's private network (Tailscale, NetBird, a cloud VPC), so services on your other hosts reach it while the internet does not. Pick Private network on the port, or `private` over MCP. The host's root first adds `private_interface` to runner.toml.
- Private ports need the next bot-agent release (agent-protocol v1.34), in either order; the host page and `list_hosts` then show the address. Before going back to an older server, make every private port not private: it can't read those entries.
- Sign up and sign in with an email address and a password, or reset it, with or without Google. It stays off until the server has its mail settings.
- Migration 0051 (email accounts): migrate, then the API. No bot-agent release is needed; hosts stay on bot-agent v0.2.24.

## v0.2.59 — 2026-12-17
- Project owners and admins can show a saved secret value again after a passkey check (Face ID, fingerprint or screen lock). Add passkeys in Account, Passkeys; a check lasts 5 minutes and each value shown is audited. MCP `list_env_sets` links each such key.
- Lost every passkey? Ask in Account, Passkeys to remove them all: they go after 24 hours, and the bell shows the request with Cancel. The same page has Sign out everywhere.
- Deleting an entry no longer has to leave its containers behind: `remove_entry` removes an entry's container on a host, even after the entry is gone, and `delete_catalog_entry` takes `remove_containers`. You confirm each; volumes are kept.
- Agents can read an org's domains with `list_domains`: each domain's state, the exact DNS TXT record to add, its project assignments and the next step. Adding, verifying and assigning a domain stay yours, in the console.
- `request_env_value` can ask for a value Deploybot generates, such as a webhook or signing secret: the fill page opens on Generate with the agent's kind (hex by default), so you only save, then copy the value once if another system needs it.
- `check_readiness` now catches a host whose bot-agent is too old for an entry that restarts on unhealthy without its own health check, and offers `upgrade_agent`. Host policy steps name only the one that works on that host: the Policy tab when the console manages it, else the runner.toml lines.
- The host page shows each section once (Alerts on Overview, Edge and Access on the Policy tab). Approval enrol counts every address of an IPv6 /64 as one address for its limit of 5 new requests per 10 minutes.
- Migrations 0047, 0049 and 0050: migrate, then the API. Goes with bot-agent v0.2.24, in either order: with it, a deploy refused by a host's runner.toml says which rule refused it.

## v0.2.58 — 2026-12-15
- The console now uses the shared product-kit parts, including a new Allow access card for agents that shows who is asking and warns about an unverified app. The MCP request log line now uses product-kit's format, with `route=/mcp`.
- After you Regenerate, change or delete a secret env value, the old value stays hidden in logs, status, deploy history and audit details until the entry is redeployed on every host it ran on.
- A host's refusal of a deploy or rollback under its runner.toml now says which rule refused it and what to change. This needs bot-agent with agent-protocol v1.33 (the next agent release); older agents get the old sentence.
- Readiness now says when a host's allowlist leaves out the project, and forgets a policy refusal once the host's runner.toml changes. Allow on host opens the Policy tab with the change staged; `check_readiness` and `host_policy_snippet` give the same link.
- Two projects can deploy an entry with the same name to one host: the second shows as `<project>-<entry>`, counts as deployed, its routes go live, and it keeps its row when a lower name frees up.
- Agents send you links instead of written console steps, a deploy still running when `confirm` stops waiting is no longer an error, `get_catalog_entry` and `set_entry_image` take `entry`, and a refused deploy's plan stays usable for 30 minutes.
- Console fixes: the Policy tab says what a link staged and waits while the host is offline, a revealed secret stays until you tap Done, agent links say when they can't be used, and a host's edge shows pending instead of error right after an agent upgrade.
- Server log lines that name a token or secret now read in full in entry logs; update log searches on the old wording (such as `github token refreshed`). go-jose v4.1.6 for three advisories. Migration 0048: migrate, then the API. No bot-agent release is needed.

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
