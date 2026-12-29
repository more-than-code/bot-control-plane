# Where a host runs: provider and location (api-v1 v1.132, agent-protocol v1.41)

Rev 1, 2026-12-29. **Approved by Joe on 2026-12-29** (decision card, "Approve as written"). Defect Drainer `DEF-20261229-show-each-host-s-cloud-provider-and-loca-68t1` (requirement). Tier 3: new fields in the agent's hello and the API's host object, and two changed pages. No migration, no installer, root helper or `runner.toml` change. It extends `docs/spec-host-specs.md` (v1.110).

Direction from Joe, 2026-12-29: "To make the demo feel more realistic, shall we have the host information like in the host tab in the console and the host information in the demo page as well … See the location, the cloud provider, the specs, etc." And: "this kind of information should be framed from product kit first … there is no location … I mean the VM provider. Then find the gaps. Close it. First from product kit, then adopt it".

![The shared card: the demo page, a cloud server, an own machine, and a server that doesn't say what it is](images/host-card.png)

The picture is a sketch. The card itself is Product Kit's (`DEF-20261229-host-card-a-server-s-provider-location-s-tq5l`), and its final look is decided there.

## The gaps

| | Console, Specs card | Demo page |
|---|---|---|
| Provider | Only to be guessed from Machine; Azure reads "Microsoft Corporation Virtual Machine" | Missing |
| Location | Missing: nothing reads it | Missing |
| CPU, RAM, disk, system | Shown | Missing |
| How busy it is | Charts below the card | Missing |

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | How the location is found | The agent asks the cloud provider's own information address, which answers only inside that machine. v1.110 left the region out because it needs this question. It is the only reliable source: guessing from the internet address is often wrong. |
| D2 | Which providers first | AWS, Google Cloud, Azure and Alibaba Cloud: we have a host at each to test on. Another one is a small addition once we can test it. |
| D3 | A host at no known provider | The machine's name leads, with "Not at a known cloud provider". A host that hides its hardware says "Provider and location not reported". Nothing is guessed. |
| D4 | Typing them in by hand | Not now. It needs a new form and a new write route; add it if people miss it. |
| D5 | What the demo shows | Provider, place, CPU, RAM, disk and system, with how busy CPU, RAM and disk are. Never the host's name, address or kernel version, and nothing about other visitors: the load is one figure for the whole server. |
| D6 | Where on the demo page | During a visit, a card under the buttons and the panel. On a computer that column scrolls by itself, and the chat beside it stays in view with its text box (Joe, 2026-12-29). On the start page, before a visit, one line: "Runs on Microsoft Azure in Auckland, New Zealand". |
| D7 | Order | Product Kit's card first, then the server release, then the agent release and the hosts' upgrades. |

## Agent (agent-protocol v1.41)

`hello.specs` gains two keys:

| Key | Value |
|---|---|
| `provider` | `aws`, `gcp`, `azure`, `alibaba`; `other` when the machine names its hardware and it is none of these; null when it can't be told |
| `region` | The provider's own code, such as `ap-southeast-2` or `newzealandnorth`; null when unknown |

**Provider** comes from the firmware's texts the agent already reads (`sys_vendor`, `product_name`). Azure and an own Hyper-V machine have the same ones, so for Microsoft the agent also reads `chassis_asset_tag`, which Azure sets to one fixed value.

**Region** is asked once per agent start, and only of the provider just recognised:

| Provider | Question |
|---|---|
| AWS | session token first (IMDSv2), then `placement/region` |
| Google Cloud | `instance/zone` with the header `Metadata-Flavor: Google`; the zone's last part is cut off |
| Azure | `instance/compute/location` as text, with the header `Metadata: true` |
| Alibaba Cloud | session token first, then `region-id` |

- The addresses are fixed in the code. The agent asks for the region and nothing else, never through a proxy, follows no redirect, reads at most 1 KB and waits at most 2 seconds in all. It does not hold up the connection longer than that.
- Google's answer is the zone's full name, which holds the project's number. The agent cuts it off at once: it is never kept, logged or sent. The contract text of v1.41 says so beside v1.39 item 3.
- An answer must be 1 to 64 characters of `a-z`, `0-9` and `-`, or it counts as unknown. A failure gives null and is asked again at the next connect.
- The provider pages could not be opened while writing this. The addresses, headers and the asset tag's value match Ubuntu's cloud-init 26.2. The whole reading is checked on one host of each provider at the first upgrades to the release that has it, before the other hosts; a wrong path only leaves the region null. (Rev 1 had this check before the merge; Joe moved it on 2026-12-29, decision card, "Yes, check at the first upgrades".)

## API (api-v1 v1.132)

- `Host.specs` gains `provider`, `region` and `place`. `place` is `{"city": "Auckland", "country": "NZ"}` or null, from a table in the API of the four providers' published regions. A region that is not in the table has `place` null, and pages show its code.
- The column is `jsonb`, so there is no migration. An unknown provider or a bad region becomes null; the other specs stay.
- MCP `list_hosts` returns the same `specs`. No new tool.

## Console

- The Specs card becomes Product Kit's host card: provider and place on top, then CPU, RAM and disk, then machine, processor and system. No usage bars, as the charts are below.
- Machine drops what the provider already says: `Amazon EC2 t4g.medium` is `t4g.medium`, and the row goes when nothing is left.
- The country's name comes from the browser in the reader's language; the city stays in English. Texts in English, Simplified and Traditional Chinese.
- Older agent: the card says once that an update shows the provider and location.

## Demo

- The demo server calls two more MCP tools, `list_hosts` and `query_metrics`, both reads, with its own fixed project and host. Specs are read every 10 minutes; load every 30 seconds, and only while someone is visiting. Both come from what Deploybot has stored, so the host gets no extra work.
- The disk's size is in neither of these answers, so the demo also calls `host_disk_usage`, once a day. It reads stored figures only: the tool's Docker part is refused to the demo account, which leaves one refused entry in the audit log a day. (Added after rev 1; Joe, 2026-12-29, decision card, "Yes, add the disk reading".)
- `GET /demo/state` gains `host`, or null: `provider`, `region`, `place`, `cpus`, `cpu_model`, `cpu_mhz`, `memory_bytes`, `disk_bytes`, `os_name`, `online`, and `cpu_percent`, `memory_percent`, `disk_percent` during a visit. It is built from these listed fields; the name, address, kernel, id and policy never leave the demo server.
- When it can't be read, the card and the line are left out, and the demo works as before.
- The visitor's view of the console shows the same server, from the same reads (`docs/spec-public-demo.md`, Part C).
- It builds on the demo page's three languages (pull request 389).

## Alternatives not chosen

- **Write the demo's provider and location into its settings.** Quicker, but it would be a claim instead of a reading, and the console would still lack them.
- **Provider logos.** They are trademarks with rules of their own; the name says it.
- **A live snapshot for the demo's load.** It asks the host each time and also returns its processes.

## Rollout and rollback

An older API ignores the new keys, and a newer API shows an older agent's host as today. The demo's card shows size and load after the server release, and provider and place once the demo server runs the new agent. Upgrading hosts waits for Joe's yes. To roll back, deploy the older server; the stored keys do no harm.

## Tests

- Agent: each provider's answer from a local stand-in; a wrong answer, a redirect, a huge one, a silent one; own hardware, Hyper-V and a machine with no firmware texts ask nothing; the hello always goes out.
- API: good, partly bad and missing keys; every region in the table has a city and a valid country.
- Console: the four cards of the picture and an unknown region.
- Demo: marker values in every field of Deploybot's answers, none of which may reach the browser outside the list; no reads of load without a visitor.

## Acceptance

1. Hosts at AWS, Google Cloud, Azure and Alibaba Cloud show their provider and place without anyone typing them.
2. A Raspberry Pi and a host that hides its hardware show the texts of D3.
3. The demo page shows its real server, and its answers hold no name, address, kernel version or other visitor's data.
4. Both pages use Product Kit's card, with no copy of it in this repository.
