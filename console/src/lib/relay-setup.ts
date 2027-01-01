/**
 * The setup of an organization's SSH relay (api-v1 v1.135, docs/relay.md): what the API holds, and the relay's own file
 * and the scripts, which are put together in this browser. What goes into a script is checked here first, because it is
 * run as root.
 */
import { record, time } from './database-shape.ts';
import type { TextKey } from './i18n.ts';
import { boundedText, UUID } from './request-shape.ts';
import { parseRelayState, type RelayState } from './ssh-access.ts';

export const RELAY_FIELDS = ['google_project', 'server_id', 'service_account', 'key_version', 'ca_key', 'address'] as const;
export type RelayField = (typeof RELAY_FIELDS)[number];

export type RelayHost = { host_id: string; name: string; address: string; port: number; host_key: string; last_login_at: string | null; off_at: string | null; problem: string };
/** `owner`: still the organization's owner. Name and email are '' once the account is gone. */
export type RelaySetter = { name: string; email: string; owner: boolean };
export type Relay = RelayState & Record<RelayField, string> & { id: string; fingerprint: string; hosts: RelayHost[]; set_by: RelaySetter };
/** A host that is no longer the relay's, and trusts its key until the removal block has run there (api-v1 v1.158). `left_at` goes back as it came. */
export type LeftHost = { host_id: string; name: string; left_at: string };
/** `api` is where the relay connects: the server's own address, which can differ from this page's. */
export type RelaySetup = {
	relay: Relay | null;
	api: string;
	approve_at: string;
	scripts: { server_start: string; host_setup: string; host_remove: string; own_server_setup: string; own_server_remove: string };
	/** Whether the reader may set one up or change it (api-v1 v1.156), by the switch on Server settings. */
	may_set_up: boolean;
	/** The switch is at “Nobody”: no relay is connected. */
	off: boolean;
	/** The host that runs Deploybot itself: it takes single approved commands (api-v1 v1.145). */
	server_host_id: string | null;
	/** Oldest first. */
	left_hosts: LeftHost[];
};

/** `PUT` answers the relay alone; `GET` the whole setup. */
export function parseRelay(value: unknown): Relay | null {
	const rec = record(value);
	const state = parseRelayState(value);
	const id = rec && boundedText(rec, 'id', 36);
	const fingerprint = rec && boundedText(rec, 'fingerprint', 100);
	if (!rec || !state || !id || !UUID.test(id) || fingerprint == null || !Array.isArray(rec.hosts)) return null;
	const fields = {} as Record<RelayField, string>;
	for (const field of RELAY_FIELDS) {
		const text = boundedText(rec, field, 500);
		if (!text) return null;
		fields[field] = text;
	}
	const hosts: RelayHost[] = [];
	for (const item of rec.hosts) {
		const row = record(item);
		if (!row) return null;
		const [host_id, name, address, host_key, problem] = [boundedText(row, 'host_id', 36), boundedText(row, 'name', 80), boundedText(row, 'address', 60), boundedText(row, 'host_key', 200), boundedText(row, 'problem', 1000)];
		const [last_login_at, off_at] = [time(row.last_login_at), time(row.off_at)];
		if (!host_id || !UUID.test(host_id) || !name || !address || !host_key || problem == null || last_login_at === undefined || off_at === undefined || typeof row.port !== 'number') return null;
		hosts.push({ host_id, name, address, port: row.port, host_key, last_login_at, off_at, problem });
	}
	const setter = record(rec.set_by);
	const [setterName, email] = [setter && boundedText(setter, 'name', 200), setter && boundedText(setter, 'email', 320)];
	if (setterName == null || email == null || typeof setter?.owner !== 'boolean') return null;
	return { ...state, ...fields, id, fingerprint, hosts, set_by: { name: setterName, email, owner: setter.owner } };
}

function parseLeftHosts(value: unknown): LeftHost[] | null {
	if (!Array.isArray(value)) return null;
	const out: LeftHost[] = [];
	for (const item of value) {
		const row = record(item);
		const [host_id, name, left_at] = [row && boundedText(row, 'host_id', 36), row && boundedText(row, 'name', 80), time(row?.left_at)];
		if (!host_id || !UUID.test(host_id) || !name || !left_at) return null;
		out.push({ host_id, name, left_at });
	}
	return out;
}

/** As many hosts as one `POST …/relay/left-hosts/done` takes (api-v1 v1.158). The list can be longer. */
const DONE_HOSTS = 50;

/** The bodies that take these hosts off the list. */
export function leftDoneBodies(hosts: readonly LeftHost[]): Array<{ hosts: Array<Omit<LeftHost, 'name'>> }> {
	const rows = hosts.map(({ host_id, left_at }) => ({ host_id, left_at }));
	return Array.from({ length: Math.ceil(rows.length / DONE_HOSTS) }, (_, index) => ({ hosts: rows.slice(index * DONE_HOSTS, (index + 1) * DONE_HOSTS) }));
}

export function parseRelaySetup(payload: unknown): RelaySetup | null {
	const rec = record(payload);
	const scripts = record(rec?.scripts);
	const approve_at = rec && boundedText(rec, 'approve_at', 100);
	const api = rec && boundedText(rec, 'api', 300);
	if (!rec || !scripts || !api || !/^https?:\/\/[A-Za-z0-9.:[\]-]+$/.test(api) || !approve_at || !/^https:\/\/[a-z0-9.-]+$/.test(approve_at)) return null;
	const { server_start, host_setup, host_remove, own_server_setup = '', own_server_remove = '' } = scripts;
	if (typeof server_start !== 'string' || typeof host_setup !== 'string' || typeof host_remove !== 'string' || typeof own_server_setup !== 'string' || typeof own_server_remove !== 'string') return null;
	const own = rec.server_host_id;
	const server_host_id = typeof own === 'string' && UUID.test(own) && own_server_setup && own_server_remove ? own : null;
	const relay = rec.relay === null ? null : parseRelay(rec.relay);
	const left_hosts = parseLeftHosts(rec.left_hosts ?? []);
	return (rec.relay !== null && !relay) || !left_hosts ? null : { relay, api, approve_at, scripts: { server_start, host_setup, host_remove, own_server_setup, own_server_remove }, may_set_up: rec.may_set_up === true, off: rec.off === true, server_host_id, left_hosts };
}

export type RelayChange = { kind: 'added' | 'changed' | 'out'; name: string; field?: RelayField };

/** What a save changed, for the person who now has to put a new file on the relay. */
export function relayChanges(before: Relay | null, after: Relay): RelayChange[] {
	if (!before) return [];
	const out: RelayChange[] = RELAY_FIELDS.filter((field) => before[field] !== after[field]).map((field) => ({ kind: 'changed', name: '', field }));
	const [had, has] = [before, after].map((relay) => new Map(relay.hosts.map((host) => [host.host_id, host])));
	for (const [id, host] of has) {
		const old = had.get(id);
		if (!old) out.push({ kind: 'added', name: host.name });
		else if (old.name !== host.name || old.address !== host.address || old.port !== host.port || old.host_key !== host.host_key) out.push({ kind: 'changed', name: host.name });
	}
	for (const [id, host] of had) if (!has.has(id)) out.push({ kind: 'out', name: host.name });
	return out;
}

/** What each value is called on the page. */
export const RELAY_LABEL: Record<RelayField, TextKey> = { google_project: 'relay_project', server_id: 'relay_server_id', service_account: 'relay_service_account', key_version: 'relay_key_version', ca_key: 'relay_ca_key', address: 'relay_address' };

const SSH_KEY = /^ssh-ed25519 [A-Za-z0-9+/]{40,100}={0,2}$/;
const IPV4 = /^(?:\d{1,3}\.){3}\d{1,3}$/;

/** An ssh-ed25519 key without its comment, or ''. */
export function sshKeyOf(text: string): string {
	const key = text.trim().split(/\s+/).slice(0, 2).join(' ');
	return SSH_KEY.test(key) ? key : '';
}

/** Fills the `@NAME@` places in one pass, so that a value is never read as a place itself. */
function fill(script: string, values: Record<string, string>): string {
	return script.replace(/@([A-Z0-9_]+)@/g, (place, name: string) => values[name] ?? place);
}

/** The block that lets the relay log in to a host, or null while something is missing. */
export function hostBlock(script: string, relay: { address: string; ca_key: string }, hostId: string): string | null {
	const key = sshKeyOf(relay.ca_key);
	const address = relay.address.trim();
	return key && IPV4.test(address) && UUID.test(hostId) ? fill(script, { RELAY_ADDRESS: address, HOST_ID: hostId, CA_KEY: key }) : null;
}

export type Passkey = { id: string; key: string };

/** The entries of the approval page, one on each line; null when a line is not one. */
export function passkeysOf(text: string): Passkey[] | null {
	const out: Passkey[] = [];
	for (const line of text.split('\n').map((item) => item.trim().replace(/,$/, ''))) {
		if (!line) continue;
		let entry;
		try {
			entry = record(JSON.parse(line));
		} catch {
			return null;
		}
		const [id, key] = [entry?.id, entry?.key];
		if (typeof id !== 'string' || typeof key !== 'string' || !/^[\w-]{1,1400}$/.test(id) || !/^[\w-]{40,1400}$/.test(key)) return null;
		out.push({ id, key });
	}
	return out;
}

/** The relay's own file (docs/relay.md). It has the hosts that are off too: they stay off with a new
 * file, and only a host in the file can be turned on with the passkey (docs/spec-ssh-turn-on.md). Deploybot's own server
 * takes single commands and no session. */
export function relayFile(relay: Relay, passkeys: Passkey[], { api, approve_at, server_host_id }: Pick<RelaySetup, 'api' | 'approve_at' | 'server_host_id'>): string {
	return JSON.stringify(
		{
			api,
			relay_id: relay.id,
			rp_id: new URL(approve_at).hostname,
			origin: approve_at,
			passkeys,
			ca_key: relay.key_version,
			address: relay.address,
			hosts: relay.hosts.map((host) => ({ id: host.host_id, name: host.name, address: host.address.includes(':') ? `[${host.address}]:${host.port}` : `${host.address}:${host.port}`, host_key: host.host_key, ...(host.host_id === server_host_id ? { only: 'command' } : {}) }))
		},
		null,
		2
	);
}

const RELEASE = /^v\d+\.\d+\.\d+$/;

/** Where a release's scripts can be read on GitHub, because the ones here come from the API; null without a release. */
export function scriptSource(version: string): string | null {
	const release = version.trim();
	return RELEASE.test(release) ? `https://github.com/more-than-code/bot-control-plane/tree/${release}/relay/scripts` : null;
}

/** The start script of the relay's server, or null while the release's version or SHA-256 is missing. */
export function startScript(script: string, version: string, sha256: string, file: string): string | null {
	const [release, sum] = [version.trim(), sha256.trim().toLowerCase()];
	return RELEASE.test(release) && /^[0-9a-f]{64}$/.test(sum) ? fill(script, { VERSION: release, SHA256: sum, RELAY_FILE: file }) : null;
}

const FULL_PATH = /^(?:\/(?!\.{1,2}(?:\/|$))[A-Za-z0-9._@+-]+)+$/;

/** The settings files of Deploybot's own server, one on each line; null when a line is no full path. */
export function settingsFilesOf(text: string): string[] | null {
	const lines = text.split('\n').map((line) => line.trim()).filter(Boolean);
	return lines.every((line) => FULL_PATH.test(line)) ? lines : null;
}

/** The block that sets Deploybot's own server up for single approved commands, or null while something is missing. */
export function ownServerBlock(setup: RelaySetup, passkeys: Passkey[] | null, files: string[] | null, version: string, sha256: string): string | null {
	const { relay, server_host_id, approve_at, scripts } = setup;
	const [release, sum] = [version.trim(), sha256.trim().toLowerCase()];
	if (!relay || !server_host_id || !passkeys?.length || !files?.length || !RELEASE.test(release) || !/^[0-9a-f]{64}$/.test(sum)) return null;
	const block = hostBlock(scripts.own_server_setup, relay, server_host_id);
	const own = JSON.stringify({ host_id: server_host_id, rp_id: new URL(approve_at).hostname, origin: approve_at, passkeys, settings_files: files }, null, 2);
	return block && fill(block, { VERSION: release, SHA256: sum, OWN_FILE: own });
}

/** The short name of a key, as the relay, `ssh-keygen -l` and the approval page show it. */
export async function fingerprintOf(base64: string): Promise<string> {
	const bytes = Uint8Array.from(atob(base64.replaceAll('-', '+').replaceAll('_', '/')), (char) => char.charCodeAt(0));
	const sum = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
	return `SHA256:${btoa(String.fromCharCode(...sum)).replaceAll('=', '')}`;
}

export type HostDraft = { host_id: string; address: string; port: string; host_key: string; turn_on: boolean };

/** What `PUT /v1/orgs/{id}/relay` takes; the API checks each value and says which one is wrong. */
export function relayBody(fields: Record<RelayField, string>, hosts: HostDraft[]): object {
	return {
		...Object.fromEntries(RELAY_FIELDS.map((field) => [field, fields[field].trim()])),
		hosts: hosts.map((host) => ({ host_id: host.host_id, address: host.address.trim(), port: Number(host.port) || 0, host_key: host.host_key.trim(), turn_on: host.turn_on }))
	};
}
