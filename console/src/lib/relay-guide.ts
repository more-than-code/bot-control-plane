/**
 * The guide that sets up an organization's own SSH relay (docs/spec-ssh-relay-setup.md). It shows text to paste and
 * takes lines back; every command is on the approval page. What was pasted stays in this browser until the guide is
 * done, so that a person can switch apps on a phone. None of it is secret, and it is read again as strictly as a paste.
 */
import { record } from './database-shape.ts';
import { RELAY_FIELDS, sshKeyOf, type Relay, type RelayField, type RelayHost } from './relay-setup.ts';
import { UUID } from './request-shape.ts';

export const GUIDE_STEPS = ['passkey', 'create', 'host', 'start', 'try'] as const;
/** A later host. */
export const ADD_STEPS: readonly (typeof GUIDE_STEPS)[number][] = ['host', 'start'];
export type GuideStep = (typeof GUIDE_STEPS)[number];

/** The name that the setup script gives every project it makes. */
export const OWN_PROJECT = 'deploybot-relay-';
/** The setup page's address for a relay that the guide made; without `part` its top. */
export const setupPage = (approveAt: string, part = ''): string => `${approveAt}/relay-setup${part && `#${part}`}`;

const RELAY_LINE = 'deploybot-relay:';
const HOST_LINE = 'deploybot-host:';
const MAX_LINE = 8192;
const IPV4 = /^(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)$/;

function unpack(code: string): Record<string, unknown> | null {
	if (!/^[A-Za-z0-9_-]+$/.test(code)) return null;
	try {
		const bytes = Uint8Array.from(atob(code.replaceAll('-', '+').replaceAll('_', '/')), (char) => char.charCodeAt(0));
		return record(JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes)));
	} catch {
		return null;
	}
}

/** The values of the last such line in what was pasted, which may be the whole output with the line broken up. */
function lastLine<T>(text: string, prefix: string, read: (value: Record<string, unknown>) => T | null): T | null {
	const start = text.lastIndexOf(prefix);
	if (start < 0) return null;
	let code = '';
	for (const piece of text.slice(start + prefix.length, start + MAX_LINE).split('\n')) {
		code += piece.trim();
		const value = unpack(code);
		const out = value && read(value);
		if (out) return out;
	}
	return null;
}

const texts = (value: Record<string, unknown>, names: readonly string[]) => Object.keys(value).length === names.length && names.every((name) => typeof value[name] === 'string' && (value[name] as string).length <= 500);

/** What the setup script printed at its end, or null. The API checks each value again. */
export function relayLine(text: string): Record<RelayField, string> | null {
	return lastLine(text, RELAY_LINE, (value) => {
		if (!texts(value, RELAY_FIELDS)) return null;
		const fields = value as Record<RelayField, string>;
		return fields.google_project.startsWith(OWN_PROJECT) && IPV4.test(fields.address) && sshKeyOf(fields.ca_key) === fields.ca_key ? fields : null;
	});
}

export type HostLine = { id: string; key: string; ca: string };

/** What a host's setup block printed at its end, or null. */
export function hostLine(text: string): HostLine | null {
	return lastLine(text, HOST_LINE, (value) => {
		if (!texts(value, ['id', 'key', 'ca'])) return null;
		const line = value as HostLine;
		return UUID.test(line.id) && sshKeyOf(line.key) === line.key && /^SHA256:[A-Za-z0-9+/]{43}$/.test(line.ca) ? line : null;
	});
}

const lineOf = (prefix: string, value: unknown) => `${prefix}${btoa(Array.from(new TextEncoder().encode(JSON.stringify(value)), (byte) => String.fromCharCode(byte)).join('')).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '')}`;

/** A host's line alone, without the rest of what was pasted with it. */
export const hostText = (line: HostLine): string => lineOf(HOST_LINE, line);

/** What the script asks for when the relay starts: its id and its hosts, and nothing else. */
export function setupText(relay: Pick<Relay, 'id' | 'hosts'>): string {
	const hosts = relay.hosts.map((host) => ({ id: host.host_id, name: host.name, address: `${host.address.includes(':') ? `[${host.address}]` : host.address}:${host.port}`, host_key: host.host_key }));
	return lineOf('deploybot-setup:', { relay_id: relay.id, hosts });
}

/** Whether the relay in Google can reach this address: `private` names the one mistake that is easy to make. */
export function hostAddress(text: string): 'ok' | 'private' | 'bad' {
	const address = text.trim().toLowerCase();
	if (IPV4.test(address)) {
		const [a, b] = address.split('.').map(Number);
		const local = a === 0 || a === 10 || a === 127 || (a === 100 && b >= 64 && b < 128) || (a === 169 && b === 254) || (a === 172 && b >= 16 && b < 32) || (a === 192 && b === 168);
		return local ? 'private' : a < 224 ? 'ok' : 'bad';
	}
	if (!/^[0-9a-f:]{2,39}$/.test(address) || !address.includes(':')) return 'bad';
	try {
		new URL(`http://[${address}]`);
	} catch {
		return 'bad';
	}
	return /^(::1?$|f[cd]|fe[89ab])/.test(address) ? 'private' : 'ok';
}

/** The relay runs with the file that this setup describes: connected, and it knows each host as Deploybot does. */
export function relayStarted(relay: Pick<Relay, 'state'> & { hosts: Pick<RelayHost, 'off_at' | 'problem'>[] }): boolean {
	return relay.state === 'awake' && relay.hosts.every((host) => host.off_at != null || host.problem === '');
}

/** What the guide keeps for one organization. `add`: a host for a relay that runs already. `line` is what `make` printed; `host` is the one being added. */
export type GuideDraft = { add: boolean; step: GuideStep; line: string; mail: boolean; host: string; address: string; port: string; pasted: string };

export const NEW_DRAFT: GuideDraft = { add: false, step: 'passkey', line: '', mail: false, host: '', address: '', port: '22', pasted: '' };

const DRAFT = 'deploybot-relay-guide:';
/** The organization whose guide was used last, for the line that the setup page brings. */
const LAST = 'deploybot-relay-guide';

type Store = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

/** Null on the server, and where a browser blocks it: the guide then works until its tab closes. */
export function guideStore(): Store | null {
	try {
		return typeof localStorage === 'undefined' ? null : localStorage;
	} catch {
		return null;
	}
}

export function readDraft(store: Store | null, orgId: string): GuideDraft | null {
	try {
		const rec = record(JSON.parse(store?.getItem(DRAFT + orgId) ?? 'null'));
		const step = GUIDE_STEPS.find((item) => item === rec?.step);
		if (!rec || !step) return null;
		const text = (name: string) => (typeof rec[name] === 'string' ? (rec[name] as string).slice(0, MAX_LINE) : '');
		return { add: rec.add === true, step, line: text('line'), mail: rec.mail === true, host: text('host'), address: text('address'), port: text('port') || '22', pasted: text('pasted') };
	} catch {
		return null;
	}
}

/** The kept draft for this relay. A line of another relay makes it a whole setup, so that the person sees whose line it is. */
export function draftFor(store: Store | null, orgId: string, relay: Pick<Relay, 'address' | 'ca_key'> | null): GuideDraft | null {
	const draft = readDraft(store, orgId);
	const made = draft?.add && relay ? relayLine(draft.line) : null;
	return draft && made && (made.ca_key !== relay?.ca_key || made.address !== relay.address) ? { ...draft, add: false } : draft;
}

export function keepDraft(store: Store | null, orgId: string, draft: GuideDraft): void {
	try {
		store?.setItem(DRAFT + orgId, JSON.stringify(draft));
		store?.setItem(LAST, orgId);
	} catch {
		// Kept for this tab only.
	}
}

export function dropDraft(store: Store | null, orgId: string): void {
	try {
		store?.removeItem(DRAFT + orgId);
		if (store?.getItem(LAST) === orgId) store.removeItem(LAST);
	} catch {
		// Nothing was kept.
	}
}

/** A host that is no longer the relay's, and trusts its key until the removal block has run there. */
export type LeftHost = Pick<RelayHost, 'host_id' | 'name'>;
const LEFT = 'deploybot-relay-left:';

/** The left hosts that this browser remembers, until the person says that the block has run there. */
export function readLeft(store: Store | null, orgId: string): LeftHost[] {
	try {
		const kept: unknown = JSON.parse(store?.getItem(LEFT + orgId) ?? '[]');
		return (Array.isArray(kept) ? kept : []).flatMap((item) => {
			const rec = record(item);
			return typeof rec?.host_id === 'string' && typeof rec.name === 'string' ? [{ host_id: rec.host_id, name: rec.name }] : [];
		});
	} catch {
		return [];
	}
}

export function keepLeft(store: Store | null, orgId: string, hosts: readonly LeftHost[]): void {
	try {
		if (hosts.length > 0) store?.setItem(LEFT + orgId, JSON.stringify(hosts));
		else store?.removeItem(LEFT + orgId);
	} catch {
		// Known to this tab only.
	}
}

/** These hosts are not the relay's any more: added to those left before, each once. */
export function addLeft(left: readonly LeftHost[], hosts: readonly LeftHost[]): LeftHost[] {
	return [...left.filter((host) => !hosts.some((other) => other.host_id === host.host_id)), ...hosts.map(({ host_id, name }) => ({ host_id, name }))];
}

/** Whether this is where another tab of this browser keeps the draft (a `storage` event's key). */
export const isDraftKey = (key: string | null, orgId: string): boolean => key === DRAFT + orgId;

/** The organization whose guide is open in this browser, if it is still one of these. */
export function openGuide(store: Store | null, orgIds: readonly string[]): string | null {
	try {
		const id = store?.getItem(LAST) ?? '';
		return orgIds.includes(id) && readDraft(store, id) ? id : null;
	} catch {
		return null;
	}
}

/** The setup page's line goes to the step that shows it. Nothing is saved with it, and a relay that is set up stays. */
export function bringLine(store: Store | null, orgId: string, line: string): void {
	keepDraft(store, orgId, { ...(readDraft(store, orgId) ?? NEW_DRAFT), step: 'create', line, mail: false });
}

/** Where the guide goes on: at the kept step, or where a relay that never connected was left. */
export function resumeAt(draft: GuideDraft | null, relay: Pick<Relay, 'last_seen_at'> | null): GuideStep | null {
	if (draft) return draft.step;
	return relay && relay.last_seen_at == null ? 'start' : null;
}

/** The hosts to save: those the relay has, with this one added or changed. */
export function withHost(hosts: readonly RelayHost[], added: { host_id: string; address: string; port: string; host_key: string }) {
	const row = (host: { host_id: string; address: string; port: string | number; host_key: string }) => ({ host_id: host.host_id, address: host.address, port: String(host.port), host_key: host.host_key, turn_on: false });
	return hosts.some((host) => host.host_id === added.host_id) ? hosts.map((host) => row(host.host_id === added.host_id ? added : host)) : [...hosts.map(row), row(added)];
}
