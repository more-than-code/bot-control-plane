# Keep the hosts that a relay left on the server (api-v1 v1.158, migration 0095)

Rev 1, approved by Joe on 2027-01-01 ("yes" to "Yes, build it"). Defect Drainer `DEF-20270101-keep-the-hosts-a-replaced-ssh-relay-leav-z0xl` (P2). Tier 3: an API route and field, and a migration. bot-control-plane only. It comes before the switch of [spec-ssh-relay-setup.md](spec-ssh-relay-setup.md) goes to the owners of every organization.

## Today

When an organization's SSH relay is replaced or removed, or a host is taken out of it, that host still has the relay's setup until its owner runs the removal block there. The SSH tab lists those hosts, but only in the browser that made the change. Another browser, or the organization's next owner, does not see them.

## In short

The server keeps the list. The organization's owner sees it on the SSH tab, with the removal block, in any browser, until they say that the block has run. The page looks as it does now, and each host also shows since when it is on the list.

## Which hosts are on the list

- Every host that stops being the relay's: the relay was removed or replaced, or the host was taken out of it. Also the hosts of a draft that gives way when another organization's relay proves that the server is its own.
- The list changes in the same transaction as the relay, so a lost answer or a closed tab loses nothing.
- A host that is the organization's relay's again is not shown, because its new setup block replaced the old setup. If it leaves again, it is listed again with the new date.
- A host that was removed from Deploybot stays on the list, by its name: the machine may still exist.
- The list ends with the organization.

## API

| Route | Change |
|---|---|
| `GET /v1/orgs/{id}/relay` | also `left_hosts`: `[{host_id, name, left_at}]`, oldest first, `[]` when there is none. Not in an agent's answer |
| `POST /v1/orgs/{id}/relay/left-hosts/done` | new. Body `{"hosts": [{"host_id", "left_at"}]}`, 1 to 50 as the page showed them; `204`. Takes exactly those off the list. One that is gone, or that left again since (another `left_at`), is skipped, so an old tab never clears something newer |

- The new route is for the organization's owner in the console. Agents are refused, as on the relay's other writes. It needs no passkey: it changes no access, only a reminder. It writes an audit row with the hosts.
- It works whatever the switch on Server settings says, and when there is no relay.
- The SSH tab also shows for an owner who has hosts on the list but no relay and may not set one up. Without that, the next owner would not find it.
- Both changes add only; an older console ignores the field.

## Migration 0095

`app.relay_left_hosts`: `org_id` and `host_id` (together the primary key, both with `ON DELETE CASCADE`) and `left_at`. `deploybot_api` may read, add, change `left_at` and delete. It starts empty: nobody has replaced or removed a relay with the released guide. The down step drops the table, and the list with it.

## Console

- The SSH tab reads the list from the API. The copy in the browser, and its code, go away.
- The button "I ran it on all of them" sends the hosts that are shown. If it fails, the list stays and the message says why.
- Texts in English, Simplified and Traditional Chinese.

## Not in this version

A notice in the bell or by email, a button for each host, and a check by Deploybot itself that the block has run.

## Rollout and rollback

One pull request with its docs (`docs/relay.md`, `api/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`, `CHANGELOG.md`), its security review, then a server release. Rollback is the earlier release; it ignores the table.

## Acceptance

1. Replacing a relay, removing it, taking one host out, and a draft giving way each put exactly the hosts that left on the list. A save that fails changes nothing.
2. A second browser shows the same list. After the ownership is handed over, the new owner sees it, also with no relay and the switch at "Only me".
3. Done takes off only what was sent. A host that left again in the meantime stays.
4. An admin, a member, a viewer, an agent and another organization's owner can neither read the list nor change it.
5. A host added to the new relay disappears from the list, and comes back when it leaves.
6. The store's code runs as `deploybot_api` in a test; the migration runs up, down and up.
7. Three languages, 390 px and wide, light and dark, beside the tab's other notices.
