# How long logs are kept

For the owner or admin of a project: what the setting "Delete old logs" deletes, what it leaves, and a sentence for your privacy policy. Since api-v1 v1.153, with agent-protocol v1.44 on the hosts. Spec: bot-agent `docs/spec-log-age-limit.md`.

## The setting

A project's Settings, "Delete old logs": the number of days and an hour of the day. It is off until an owner or admin turns it on. An AI agent can propose it (`set_log_limit`), for several projects at once if you like: its link opens a page that shows the limit, what it deletes and one Save button. The hour is in the time zone of the person who sets it.

Once a day, in that hour, the agent on each host looks at the oldest log line of the project's containers. Docker deletes a log only with its container, so when that line would pass the limit within two days:

- **A running app or database** gets a new container with the same settings, files and volumes, and an empty log. It pauses for a few seconds, up to 30 more when it is slow to stop. An app that you deploy more often than the limit never pauses for this. When a shared database gets a new container, every app that uses it pauses with it. Choose an hour in which no backup, restore or move of that database runs, because the pause would break it off.
- **An old container kept for a rollback** is deleted. A rollback still works: it downloads the image again.
- **A finished job** is deleted. Its result stays in the deploy history. A job that still runs is left alone, and so is a running service whose restart setting is "no", which looks the same on the host. The card and the bell then say that it was busy; its log goes after it ends, or with the next deploy.

All lines of that container go at once, the newest too. The last ones are saved with the deploy history first and follow the limit there.

A failure shows in the bell. The earlier container then runs again with its log, and the agent tries again the next day; the two days leave room for that.

The card says for each host since when the limit holds. A host with an older agent needs an upgrade first; until then the limit does not count there.

## What is deleted, and what is not

| | |
|---|---|
| What an app's container wrote to its log (stdout and stderr) | Deleted after the days of the project |
| The log of the host's web server, when the project has an address there | Deleted after the shortest limit among the projects it serves, because they share one log |
| The last lines saved with each deploy, in Deploybot's database | Deleted after the server's "Saved deploy lines" (Server settings, `BOT_API_DEPLOY_LINES_KEEP_DAYS`), or after the days of the project when those are fewer. This also holds for projects without the setting. The deploy itself, its result and its reason stay |
| What an app writes to its own files, volumes or database | Not touched. Delete it in the app |
| Logs outside Docker, such as those of the host's own services | Not touched |
| Backups, and copies you made of a log | Not touched |
| What a service in front of the host keeps, such as Cloudflare | Not touched. See that service's settings |

A line can become older than the limit when the host was off, or when the check failed on several days. The card then says so.

## A sentence for your privacy policy

Once the card says that the limit holds on every host, and with the days you set:

> Our servers' logs can contain technical details of your visit. We delete them automatically after about 30 days.

Leave a margin between the days you set and what you promise. Name separately whatever the table lists as not touched and your app does keep.
