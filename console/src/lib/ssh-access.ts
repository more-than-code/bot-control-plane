/**
 * An AI agent's commands on a host over the organization's SSH relay (api-v1 v1.135, docs/spec-ssh-relay.md): one
 * session, and who can get in to a host. The agent's name and its reason are its own words: plain text, never a link.
 * Anything unexpected fails closed (null).
 */
import { oneOf, record, time } from '$lib/database-shape';
import { t, type TextKey } from '$lib/i18n';
import { parseOwnCommand, type OwnCommand } from '$lib/own-command-shape';
import { boundedText, nameField, UUID } from '$lib/request-shape';

const STATES = ['pending', 'opening', 'open', 'ended', 'declined', 'withdrawn', 'expired', 'failed'] as const;
export type SessionState = (typeof STATES)[number];

export type HostSession = {
	session_id: string;
	/** `terminal`: the person types on the host themselves (v1.155); an agent's session is the default. */
	kind: 'agent' | 'terminal';
	host_id: string;
	host_name: string;
	state: SessionState;
	/** Why it never opened, as the API's code. */
	failure: string;
	/** The agent shows the same code beside its link. */
	code: string;
	reason: string;
	minutes: number;
	created_at: string;
	expires_at: string;
	opened_at: string | null;
	ends_at: string | null;
	ended_at: string | null;
	end_reason: string;
};

/** `can_turn_on`: the connected relay turns a host on for a passkey (v1.154). */
export type RelayState = { state: 'none' | 'asleep' | 'awake'; last_seen_at: string | null; url: string; can_turn_on: boolean };

export type SessionPage = HostSession & {
	org_id: string;
	org_name: string;
	address: string;
	projects: Array<{ id: string; name: string; protected: boolean }>;
	relay: RelayState;
	/** Why it cannot be approved any more, in the API's words; '' when it can. */
	blocked: string;
	client: { name: string; connected_at: string; last_used_at: string | null; new: boolean } | null;
	approve_at: string;
	/** The API's time when it answered. */
	now: string;
	/** When an open terminal ends if nobody comes back to its page. */
	away_until: string | null;
};

const CODE = /^[A-Z2-7]{4}-[A-Z2-7]{4}$/;
const TOKEN = /^[a-z_]{0,40}$/;
export const APPROVE_AT = /^https:\/\/[a-z0-9.-]+$/;
export const GOOGLE = 'https://console.cloud.google.com/';
export const GOOGLE_SHELL = 'https://shell.cloud.google.com/?show=terminal';

function parseSession(rec: Record<string, unknown>): HostSession | null {
	const state = oneOf(STATES, rec.state);
	const kind = rec.kind === undefined ? 'agent' : oneOf(['agent', 'terminal'], rec.kind);
	const ids = [boundedText(rec, 'session_id', 36), boundedText(rec, 'host_id', 36)];
	const host_name = boundedText(rec, 'host_name', 80);
	const [failure, end_reason, code, reason] = [boundedText(rec, 'failure', 40), boundedText(rec, 'end_reason', 40), boundedText(rec, 'code', 9), boundedText(rec, 'reason', 1000)];
	const [created_at, expires_at] = [time(rec.created_at), time(rec.expires_at)];
	const [opened_at, ends_at, ended_at] = [time(rec.opened_at), time(rec.ends_at), time(rec.ended_at)];
	const { minutes } = rec;
	if (!state || !kind || !ids[0] || !UUID.test(ids[0]) || !ids[1] || !UUID.test(ids[1]) || !host_name || !code || !CODE.test(code) || reason == null) return null;
	if (failure == null || !TOKEN.test(failure) || end_reason == null || !TOKEN.test(end_reason) || !created_at || !expires_at) return null;
	if (opened_at === undefined || ends_at === undefined || ended_at === undefined || (state === 'open' && !ends_at)) return null;
	if (typeof minutes !== 'number' || !Number.isInteger(minutes) || minutes < 1) return null;
	return { session_id: ids[0], kind, host_id: ids[1], host_name, state, failure, code, reason, minutes, created_at, expires_at, opened_at, ends_at, ended_at, end_reason };
}

export function parseRelayState(value: unknown): RelayState | null {
	const rec = record(value);
	const state = oneOf(['none', 'asleep', 'awake'], rec?.state);
	const last_seen_at = time(rec?.last_seen_at);
	const url = rec && boundedText(rec, 'url', 300);
	if (!state || last_seen_at === undefined || url == null || (url !== '' && !url.startsWith(GOOGLE))) return null;
	return { state, last_seen_at, url, can_turn_on: rec?.can_turn_on === true };
}

export function parseClient(value: unknown): SessionPage['client'] | undefined {
	if (value === null) return null;
	const app = record(value);
	const name = app && nameField(app, 'name');
	const connected_at = time(app?.connected_at);
	const last_used_at = time(app?.last_used_at);
	if (!app || name == null || !connected_at || last_used_at === undefined || typeof app.new !== 'boolean') return undefined;
	return { name, connected_at, last_used_at, new: app.new };
}

/** `GET /v1/host-sessions/{id}/page`, or null when any part is missing or unknown. */
export function parseSessionPage(payload: unknown): SessionPage | null {
	const rec = record(payload);
	const session = rec && parseSession(rec);
	const relay = parseRelayState(rec?.relay);
	const client = parseClient(rec?.client);
	if (!rec || !session || !relay || client === undefined || !Array.isArray(rec.projects)) return null;
	const projects: SessionPage['projects'] = [];
	for (const item of rec.projects) {
		const project = record(item);
		const id = project && boundedText(project, 'id', 36);
		const name = project && nameField(project, 'name');
		if (!id || !UUID.test(id) || !name || typeof project.protected !== 'boolean') return null;
		projects.push({ id, name, protected: project.protected });
	}
	const org_id = boundedText(rec, 'org_id', 36);
	const org_name = nameField(rec, 'org_name');
	const address = boundedText(rec, 'address', 60);
	const blocked = boundedText(rec, 'blocked', 1000);
	const approve_at = boundedText(rec, 'approve_at', 100);
	const [now, away_until] = [time(rec.now), time(rec.away_until)];
	if (!now || away_until === undefined) return null;
	if (!org_id || !UUID.test(org_id) || !org_name || address == null || blocked == null || !approve_at || !APPROVE_AT.test(approve_at)) return null;
	return { ...session, org_id, org_name, address, projects, relay, blocked, client, approve_at, now, away_until };
}

/** What the approval page brings back after the #, as the body of `POST …/approve`; null for anything else. */
export function approvalFrom(hash: string): { terms: string; answer: object } | null {
	const code = hash.replace(/^#/, '');
	if (!/^[A-Za-z0-9_-]{1,40000}$/.test(code)) return null;
	try {
		const bytes = Uint8Array.from(atob(code.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0));
		const back = record(JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes)));
		const answer = record(back?.answer);
		return typeof back?.terms === 'string' && answer ? { terms: back.terms, answer } : null;
	} catch {
		return null;
	}
}

/** Whether the terms that came back are of this session. */
export function approvalIsFor(terms: string, sessionId: string): boolean {
	try {
		return record(JSON.parse(terms))?.session === sessionId;
	} catch {
		return false;
	}
}

/** Whether the terms that came back turn on this host. */
export function turnOnIsFor(terms: string, hostId: string): boolean {
	try {
		const read = record(JSON.parse(terms));
		return read?.act === 'turn_on' && read.host_id === hostId;
	} catch {
		return false;
	}
}

/**
 * A relay whose program is too old to turn a host on: that still takes its setup and a new file. Nothing is known of one
 * that sleeps.
 */
export function relayNeedsFile(relay: RelayState): boolean {
	return relay.state === 'awake' && !relay.can_turn_on;
}

/** The link to the approval page with the terms, from `POST …/terms`; null when it leads anywhere else. */
export function approvalLink(payload: unknown, approveAt: string): string | null {
	const url = record(payload)?.url;
	return typeof url === 'string' && url.startsWith(`${approveAt}/#`) ? url : null;
}

export type SshSession = HostSession & { user_name: string; client_name: string };

export type SshAccess = {
	state: 'not_set_up' | 'on' | 'off';
	since: string | null;
	address: string;
	fingerprint: string;
	relay_address: string;
	last_login_at: string | null;
	relay: RelayState;
	/** Why the relay would refuse this host now, in the API's words, or ''. */
	problem: string;
	/** While it is off: whether the reader may turn it on, and why it can't be done now, in the API's words, or ''. */
	turn_on: { allowed: boolean; blocked: string; approve_at: string } | null;
	/** The terminal that the reader types in (v1.155): whether this host can have one, why not now, in the API's words, or '', and the length to start with. */
	terminal: { allowed: boolean; blocked: string; minutes: number } | null;
	/** The block that ends the host's trust in the relay. */
	removal: string;
	sessions: SshSession[];
	/** Deploybot's own server, which takes one approved command at a time and no session (v1.145), with its last ones. */
	one_command: boolean;
	commands: OwnCommand[];
	omitted: number;
};

/** One session as the host's page lists it, with who asked. */
export function parseSshSession(payload: unknown): SshSession | null {
	const row = record(payload);
	const session = row && parseSession(row);
	const user_name = row && boundedText(row, 'user_name', 200);
	const client_name = row && boundedText(row, 'client_name', 200);
	return session && user_name != null && client_name != null ? { ...session, user_name, client_name } : null;
}

function parseTurnOn(value: unknown): SshAccess['turn_on'] {
	const rec = record(value);
	const blocked = rec && boundedText(rec, 'blocked', 1000);
	const approve_at = rec && boundedText(rec, 'approve_at', 100);
	if (!rec || typeof rec.allowed !== 'boolean' || blocked == null || !approve_at || !APPROVE_AT.test(approve_at)) return null;
	return { allowed: rec.allowed, blocked, approve_at };
}

function parseTerminal(value: unknown): SshAccess['terminal'] {
	const rec = record(value);
	const blocked = rec && boundedText(rec, 'blocked', 1000);
	if (!rec || typeof rec.allowed !== 'boolean' || blocked == null || typeof rec.minutes !== 'number' || !Number.isInteger(rec.minutes) || rec.minutes < 1) return null;
	return { allowed: rec.allowed, blocked, minutes: rec.minutes };
}

/** `GET /v1/hosts/{id}/ssh-access`. A session that does not fit is counted, not shown. */
export function parseSshAccess(payload: unknown): SshAccess | null {
	const rec = record(payload);
	const state = oneOf(['not_set_up', 'on', 'off'], rec?.state);
	const relay = parseRelayState(rec?.relay);
	const [since, last_login_at] = [time(rec?.since), time(rec?.last_login_at)];
	if (!rec || !state || !relay || since === undefined || last_login_at === undefined || !Array.isArray(rec.sessions)) return null;
	const [address, fingerprint, relay_address, problem, removal] = [boundedText(rec, 'address', 60), boundedText(rec, 'fingerprint', 100), boundedText(rec, 'relay_address', 60), boundedText(rec, 'problem', 1000), rec.removal];
	if (address == null || fingerprint == null || relay_address == null || problem == null || typeof removal !== 'string') return null;
	const sessions = rec.sessions.map(parseSshSession).filter((session) => session != null);
	const listed = Array.isArray(rec.commands) ? rec.commands : [];
	const commands = listed.map(parseOwnCommand).filter((command) => command != null);
	const omitted = rec.sessions.length - sessions.length + listed.length - commands.length;
	return { state, since, address, fingerprint, relay_address, last_login_at, relay, problem, turn_on: parseTurnOn(rec.turn_on), terminal: parseTerminal(rec.terminal), removal, sessions, one_command: rec.one_command === true, commands, omitted };
}

/** A session that somebody can end now. */
export function sessionActive(session: Pick<HostSession, 'state'>): boolean {
	return session.state === 'opening' || session.state === 'open';
}

const WHY: Record<string, TextKey> = {
	relay_asleep: 'ssh_why_asleep',
	approval_refused: 'ssh_why_refused',
	unreachable: 'ssh_why_unreachable',
	host_key_mismatch: 'ssh_why_host_key',
	login_refused: 'ssh_why_login',
	key_service: 'ssh_why_key_service',
	host_off: 'ssh_why_host_off',
	busy: 'ssh_why_busy',
	time: 'ssh_why_time',
	asked: 'ssh_why_asked',
	lost: 'ssh_why_lost',
	signout_all: 'ssh_why_signout',
	connection_removed: 'ssh_why_connection',
	role: 'ssh_why_role',
	relay_changed: 'ssh_why_relay_changed',
	relays_off: 'ssh_why_relays_off',
	exit: 'ssh_why_exit',
	away: 'ssh_why_away',
	signout: 'ssh_why_left',
	no_terminal: 'ssh_why_no_terminal'
};

/** Why it ended or never opened, or '' for a reason this console does not know. */
export function sessionWhy(session: Pick<HostSession, 'state' | 'failure' | 'end_reason'>): string {
	const code = session.state === 'failed' ? session.failure : session.state === 'ended' ? session.end_reason : '';
	return whyText(code);
}

/** What the relay's word for a failure means, or '' for one this console does not know. */
export function whyText(code: string): string {
	return Object.hasOwn(WHY, code) ? t(WHY[code]) : '';
}

export function sessionStateText(state: SessionState): string {
	return t(`ssh_state_${state}`);
}

/** The same as one word, for a badge. */
export function sessionBadgeText(state: SessionState): string {
	return t(`ssh_badge_${state}`);
}

/** The session's colour, by the status words of `StatusBadge`. */
export const SESSION_TONE: Record<SessionState, string> = { pending: 'in_flight', opening: 'in_flight', open: 'up', ended: 'stopped', declined: 'stopped', withdrawn: 'stopped', expired: 'stopped', failed: 'failed' };
