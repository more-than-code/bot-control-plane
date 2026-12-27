# The host's specs on its page (api-v1 v1.110, agent-protocol v1.39, migration 0067)

Rev 2, 2026-12-26. **Approved by Joe 2026-12-26** (decision card, "Approve as written"). Rev 2 only settles the review's points: what an offline host shows, what `null` means, and where an agent reads the disk size. Defect Drainer `DEF-20261226-host-page-doesn-t-show-the-host-s-specs-v65q` (requirement, P3). Tier 3: a new field in the agent's hello and in the API's host object, a migration and a changed page. One bot-control-plane PR and one bot-agent PR, after this spec.

Direction from Joe, 2026-12-26 (project chat, by voice): "why we cannot see like the size in terms of RAM … That's the percentage usage", "So we have a section saying the specs of this host", "Like the OS, like an CPU. I'm not sure frequency or what else … this kind of information could be seen from the cloud provider, but should also be seen from this host. Host page."

## Problem

The host page does not say how big a host is.

- **RAM** shows only as a percentage. The API already stores the size with every memory reading; the page shows it only after pressing the snapshot button.
- **Disk** size is stored too, and also shows only in the snapshot.
- **System** says only `linux/amd64`. The agent never sends the name and version of the operating system, the kernel, the CPU or the kind of machine.

## What the person gets

A **Specs** section on the host page's Overview tab, right under the status rows. Five rows, always in this order:

| Row | Example, cloud VM | Example, Raspberry Pi |
|---|---|---|
| Machine | Google Compute Engine | Raspberry Pi 4 Model B Rev 1.4 |
| CPU | 2 CPUs, Intel Xeon, 2.2 GHz | 4 CPUs, Cortex-A72, 1.8 GHz |
| RAM | 1.9 GB | 3.7 GB |
| Disk | 42 GB | 63 GB |
| System | Debian GNU/Linux 12 (bookworm), amd64, kernel 6.1.0 | Raspberry Pi OS name, arm64, kernel |

The Memory and Disk charts keep their percentages and get the size in the title: "Memory, 1.9 GB".

Today's **System** row (`linux/amd64`) moves into the section.

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Which facts | The five rows above. Not the serial number, the host's addresses, the cloud account or region, or the price: they are private or need the cloud provider's own API. |
| D2 | Which RAM figure | What the system can use (`MemTotal`), the figure the percentage is measured against. It is a little below the size sold: a 4 GB machine shows about 3.7 GB. |
| D3 | CPU speed | Shown when the machine reports it: the highest speed from the kernel, or on most cloud x86 machines the fixed speed the guest sees. Many ARM cloud machines report none; the row then leaves the speed out. |
| D4 | A host whose agent is older | RAM and Disk show at once, from the stored readings. Machine, CPU and the system's name say "Update the agent to see this" until the host runs the new agent. |
| D5 | Who sees it | Everyone who can open the host's page today. |
| D6 | Agents over MCP | `list_hosts` returns the same `specs`, so an agent can check that a host is big enough. The disk's size is in `host_snapshot`, as today. No new tool. |
| D7 | The list of hosts | Unchanged. Add a size column only if comparing hosts turns out to be a real need. |

## Agent (agent-protocol v1.39)

`hello` gains `specs`, sent on every connect, so a resized or reinstalled machine corrects itself when it comes back:

```json
"specs": {"machine":"Google Compute Engine","cpu_model":"Intel(R) Xeon(R) CPU @ 2.20GHz","cpus":2,
          "cpu_mhz":2200,"memory_bytes":2072449024,"os_name":"Debian GNU/Linux 12 (bookworm)","kernel":"6.1.0-28-cloud-amd64"}
```

| Field | Read from | When it can't be read |
|---|---|---|
| `machine` | `/sys/class/dmi/id/sys_vendor` and `product_name`, else `/proc/device-tree/model`; makers' filler text ("To Be Filled By O.E.M.", "System Product Name", "Default string") is dropped | null |
| `cpu_model` | `model name` in `/proc/cpuinfo`; on ARM a short table from the `CPU implementer` and `CPU part` codes (Cortex and Neoverse cores) | null |
| `cpus` | the per-CPU lines of `/proc/stat`, which the agent already counts | null |
| `cpu_mhz` | the highest `cpufreq/cpuinfo_max_freq` of the CPUs, else `cpu MHz` in `/proc/cpuinfo` | null |
| `memory_bytes` | `MemTotal` in `/proc/meminfo`, which the agent already reads | null |
| `os_name` | `PRETTY_NAME` in `/etc/os-release`, else `/usr/lib/os-release` | null |
| `kernel` | `/proc/sys/kernel/osrelease` | null |

- The `bot-agent` user can read all of them. No root helper change, no `runner.toml` key, no installer change, no command is run and nothing is asked over the network. Serial numbers and the machine id are never read.
- Each text is one line of printable characters, at most 128, cut by the agent. A file that is missing, too large or malformed gives null for its field and never stops the hello.

## API (api-v1 v1.110, migration 0067)

- `Host` gains `"specs": {…}|null`, the same keys as above, on every read that returns a host. Null until an agent of v1.39 has connected.
- Migration 0067 adds `app.hosts.specs jsonb`, null for every existing row, with the update right on that column for `deploybot_api`. The down file drops it.
- The server checks each field again: texts printable and at most 128 characters, `cpus` 1 to 4096, `cpu_mhz` 1 to 100000, `memory_bytes` above 0. A bad field becomes null; unknown keys are ignored. A bad `specs` never refuses the hello. A hello without `specs`, or with `"specs": null` or anything but an object, leaves the stored value alone.
- The values come from the host, so the console shows them as plain text only, and MCP treats them as data.

## Console

- `OverviewTab.svelte`: the Specs section, in the page's existing list style, and the two chart titles. RAM comes from `specs.memory_bytes`, else the newest `total` of the memory reading the page already loads. Disk comes from the host's stored disks: the main disk, then any other of 1 GB or more with its path, in the decimal GB the page already uses for disks. With no stored reading to take a size from, the row says "No recent reading".
- The model text is tidied for reading: `(R)`, `(TM)` and the word `CPU` go, and a speed inside the name is not shown twice.
- A fact the host can't tell shows "Not reported". An older agent shows D4's line once, not on each row, and org owners and admins have the Update button right above it.
- Texts in English, Simplified and Traditional Chinese. Checked at 390 px in light and dark, with a 128-character CPU name.

## Alternatives not chosen

- **Ask the cloud provider.** It would need each provider's login and would not cover the Raspberry Pis.
- **Only show RAM and disk, with no agent change.** Quicker, but it leaves out the OS and CPU Joe asked for. It is what an older agent shows (D4).
- **Send the facts with every metric reading.** They change only when a machine restarts; the hello is enough.

## Rollout and rollback

No order between server and agent: an older API ignores the new hello key, and a newer API works with older agents. The server release brings RAM and Disk to every host; the rest appears as each host's agent is upgraded, on Joe's yes. pi0 is upgraded by hand (its upgrades are off).

To roll back, deploy the older server; the column can stay.

## Tests

- Agent: each parser on real samples (x86 VM, ARM VM, Raspberry Pi, SUSE, missing files, a huge file, control characters); the hello carries `specs`, and still goes out when nothing can be read.
- API: a good, a partly bad and a missing `specs`; the column written as the `deploybot_api` role; migration up, down, up; `specs` in every host read.
- Console: rows for a new agent, an older agent and a host that reports nothing; the tidied CPU name.

## Acceptance

1. A host with the new agent shows all five rows without pressing anything.
2. RAM and Disk show in the same way for a host with an older agent, with one line saying to update the agent for the rest.
3. An offline host still shows the specs it last sent: machine, CPU, RAM and system. Disk, and RAM from an older agent, come from readings, so they say "No recent reading" once the host has been silent for a day (disk) or for the chart's range (RAM).
4. After a resize and a restart, the page shows the new size.
5. `list_hosts` over MCP returns the same `specs`; disk sizes are in `host_snapshot`.
6. No serial number, address or cloud account leaves the host.
