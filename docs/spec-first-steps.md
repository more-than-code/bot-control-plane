# First steps for new users

DD `DEF-20261227-first-steps-disappear-once-a-new-user-ha-m26r`. Tier 3 (user-visible flow). Console only: no API contract, no migration. Rev 2, 2026-12-27. Rev 1 was approved by the owner the same day ("Build it as shown"). Rev 2 adds what the owner asked for while it was built: Add a host as one button that opens its own screen, one step at a time with every step in sight, and commands that need no editing because the person picks from options.

## Why

The welcome page shows only while a person has no project. The moment they create one, they land on an empty Hosts tab and the guidance is gone, just before the hardest step: connecting a server. Nothing answers what a careful person asks first: what goes on my server, and can I undo it.

## What people see

One card, "First steps", in two places: the Projects page of a person with no project, and the Hosts tab of a project that has not deployed anything yet.

| Step | While it is the current step | Ticks when |
|---|---|---|
| 1 Create a project | New project button | the project exists |
| 2 Connect a server | Add a host button | the project has a connected host |
| 3 Deploy your app | Add your app, or what to ask an AI agent | an app is deployed or run, whatever came of it; then the card goes away |

- Step 2 ticks without a reload, from the hosts refresh the page already runs, every 10 seconds while the card shows.
- "Before you connect a server" holds six short answers, one open: what goes on my server, what kind of server do I need (and what if I have none yet: a link to the public demo), open ports, what Deploybot can do there, can my AI agent do harm, how do I undo it. It leaves once a server is connected. Each answer must match bot-agent `docs/install.md` at build time.
- "Stuck on a step? Get help" calls `openHelp({ topic, projectId })` from `$lib/help`, agreed with the support agent design (DD 4sx0): it opens Help and feedback.

## Add a host

The old card on a project's and an organization's Hosts tab had about 20 lines, six list items and five commands, most with parts to edit by hand, and the empty list below it offered Add a host a second time.

- **One button** beside the page title, as New project is; in First steps it stands in step 2 until a server is connected. It opens its own screen (a sheet on a phone). The empty list only says that there are no hosts.
- **Every step is in sight, one is open.** What is done is ticked, what comes later is one line. Next and Back move.

| Step | AI agent | Myself |
|---|---|---|
| Choose the project | only when there are several: name and slug, since two projects can share a name | the same |
| Choose how to add it | AI agent | Myself |
| then | Ask your AI agent (copy the instructions) | Download bot-agent |
| | Approve the host | Install it |
| | | Connect and approve it |

- **The last step ticks itself** when a host that was not there before joins. The screen stays open until the person closes it, also in First steps, where step 2 waits for that; focus then goes to the card.
- **Every command is ready to paste.** Which images may run is picked: Docker's official images (picked to begin with), everything of one GitHub or Docker Hub account, or other images typed the way they are written for `docker pull`. The install command follows. While something is missing there is no command to copy, only a line that says what, and Next is off.
- What is picked becomes `runner.toml` patterns: `docker.io/library/*`, `ghcr.io/<account>/*`, `docker.io/<account>/*`, or the typed image without tag or digest. One command takes at most 20, as `install.sh` does. Only what the pattern rule accepts goes into a command, so nothing typed can leave the quotes.
- The dry check, the ssh form and hosts that run programs are in the full guide only, one link away.

## Who sees it

- People who may add a host (owners and admins of the organization) get every step. A project admin who may not sees "Ask an admin of the organization to connect a server" in step 2. A viewer keeps the plain Hosts tab: they do not see every catalog entry, so the console cannot tell them that nothing was deployed.
- "Try the demo" joins the answer about having no server when the public demo opens (DD 0fy2).
- A host list that could not be read shows its error, never an unticked step.

## Not in it

No record of who saw or pressed what, no emails, no new API field. The support agent is its own work.

## Acceptance

1. No project: step 1 is current. After Create project, the same card is on the page they land on, with step 1 ticked.
2. A host connecting ticks step 2 with no reload; a deployed app removes the card; a project already in use never shows it.
3. Both ways to add a host, the member view and the unreadable list behave as above. No copied command holds a part to fill in.
4. English, Simplified and Traditional Chinese. At 390 px nothing scrolls sideways and tap targets are at least 44 px.
5. Unit tests for the state of each step; screenshots of each state in the pull request; `console` gate green.

Rollback: revert the pull request; nothing is stored.
