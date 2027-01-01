/**
 * The page that approves several new hosts (api-v1 v1.104, docs/spec-host-approval-requests.md). An agent listed the
 * enrol codes its machines printed; the person who asked sees each machine, can untick any, picks the project access and
 * adds the rest with one tap. Every sentence is written here: the agent's note, the connection's name and what a machine
 * says about itself are plain text. Anything unexpected in the page data fails closed (null).
 */
import { byAssistant, type Asked } from '$lib/asked-by';
import { t, type TextKey } from '$lib/i18n';
import { ACCESS_LEVELS, type Grant } from '$lib/project-grants';
import { agoText } from '$lib/removal-request';
import { boundedText, isRequestId, nameField, UUID } from '$lib/request-shape';
import { normalizeUserCode } from '$lib/validate';

const STATES = ['pending', 'approved', 'declined', 'withdrawn', 'expired'] as const;
export type HostApprovalState = (typeof STATES)[number];

const ITEM_STATES = ['waiting', 'already', 'approved', 'enrolled', 'skipped', 'refused'] as const;

/** Why a machine cannot be added: an item's `error_code`, or `reason_code` of what it is now. */
const BLOCKED = {
	expired: 'enrolls_blocked_expired',
	denied: 'enrolls_blocked_denied',
	approved_elsewhere: 'enrolls_blocked_elsewhere',
	already: 'enrolls_already'
} as const satisfies Record<string, TextKey>;
type BlockedCode = keyof typeof BLOCKED;

/** How a machine stands out from the others. All but `network` come with minutes. */
const UNLIKE = {
	network: 'enrolls_unlike_network',
	earlier: 'enrolls_unlike_earlier',
	later: 'enrolls_unlike_later',
	apart: 'enrolls_unlike_apart'
} as const satisfies Record<string, TextKey>;

export type Machine = {
	/** What the machine says about itself. */
	hostname: string;
	os: string;
	arch: string;
	agent_version: string;
	/** What the API saw. */
	remote_addr: string;
	created_at: string;
	/** The name the host will get. */
	new_name: string;
	name_taken: boolean;
	unlike: keyof typeof UNLIKE | null;
	unlike_minutes: number;
};

export type HostApprovalItem = {
	code: string;
	state: (typeof ITEM_STATES)[number];
	host: { id: string; name: string } | null;
	error: BlockedCode | null;
	/** Null once the machine can no longer be added. */
	machine: Machine | null;
	can_run: boolean;
	why: BlockedCode | null;
};

export type HostApprovalRequest = Asked & {
	state: HostApprovalState;
	org_id: string;
	org_name: string;
	/** What the agent proposed and, once approved, what was approved. */
	grants: Grant[];
	projects: Array<{ id: string; name: string }>;
	/** The connection that asked, by the name it gave itself. Null when the API could not name it. */
	asked_by: { name: string; host: string } | null;
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	expires_at: string;
	items: HostApprovalItem[];
};

export type HostApprovalView = 'form' | 'approved' | 'declined' | 'withdrawn' | 'expired' | 'missing' | 'invalid' | 'error';

/** The page's own sentences, as text keys: the page and the actions say them with `t()`, a load never does. */
export const HOST_APPROVAL_TEXT = {
	declined: 'remove_was_declined',
	declinedNow: 'enrolls_declined_now',
	withdrawn: 'req_withdrawn',
	expired: 'setup_expired',
	missing: 'setup_missing',
	invalid: 'req_invalid'
} as const satisfies Record<string, TextKey>;

/** These requests use the shared request id rule (an id, or a handle from the Requests page). */
export const isHostApprovalId = isRequestId;

export function hostApprovalView(state: HostApprovalState): HostApprovalView {
	return state === 'pending' ? 'form' : state;
}

/** The API takes at most this many machines in one request. */
const MAX_ITEMS = 20;

function record(value: unknown): Record<string, unknown> | null {
	return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
}

function isWhen(value: string | null): value is string {
	return !!value && !Number.isNaN(Date.parse(value));
}

/** A known code, null for none, undefined for anything else. */
function blockedCode(value: unknown): BlockedCode | null | undefined {
	if (value == null) return null;
	return typeof value === 'string' && Object.hasOwn(BLOCKED, value) ? (value as BlockedCode) : undefined;
}

function parseMachine(value: unknown): Machine | null {
	const rec = record(value);
	if (!rec) return null;
	const hostname = boundedText(rec, 'hostname', 200);
	const os = boundedText(rec, 'os', 80);
	const arch = boundedText(rec, 'arch', 80);
	const agent_version = boundedText(rec, 'agent_version', 80);
	const remote_addr = boundedText(rec, 'remote_addr', 80);
	const created_at = boundedText(rec, 'created_at', 64);
	const new_name = boundedText(rec, 'new_name', 200);
	const { name_taken, unlike, unlike_minutes } = rec;
	if (!hostname || os == null || arch == null || agent_version == null || !remote_addr || !isWhen(created_at) || !new_name || typeof name_taken !== 'boolean') return null;
	const facts = { hostname, os, arch, agent_version, remote_addr, created_at, new_name, name_taken };
	if (unlike == null) return { ...facts, unlike: null, unlike_minutes: 0 };
	if (typeof unlike !== 'string' || !Object.hasOwn(UNLIKE, unlike)) return null;
	if (unlike !== 'network' && !Number.isInteger(unlike_minutes)) return null;
	return { ...facts, unlike: unlike as keyof typeof UNLIKE, unlike_minutes: unlike === 'network' ? 0 : (unlike_minutes as number) };
}

function parseItem(value: unknown): HostApprovalItem | null {
	const rec = record(value);
	if (!rec) return null;
	const code = boundedText(rec, 'code', 9);
	const state = ITEM_STATES.find((known) => known === rec.state);
	const error = blockedCode(rec.error_code);
	const why = blockedCode(rec.reason_code);
	if (!code || normalizeUserCode(code) !== code || !state || error === undefined || why === undefined || typeof rec.can_run !== 'boolean') return null;
	let host: HostApprovalItem['host'] = null;
	if (state === 'enrolled') {
		const id = boundedText(rec, 'host_id', 36);
		const name = boundedText(rec, 'name', 200);
		if (!id || !UUID.test(id) || !name) return null;
		host = { id, name };
	}
	const machine = rec.machine == null ? null : parseMachine(rec.machine);
	if (rec.machine != null && !machine) return null;
	// A machine can be added only while it waits, nothing stands in the way, and the page can show what it is.
	if (rec.can_run && (state !== 'waiting' || why !== null || !machine)) return null;
	return { code, state, host, error, machine, can_run: rec.can_run, why };
}

function parseGrant(value: unknown): Grant | null {
	const rec = record(value);
	const project_id = rec && boundedText(rec, 'project_id', 36);
	const level = ACCESS_LEVELS.find((known) => known === rec?.level);
	return project_id && UUID.test(project_id) && level ? { project_id, level } : null;
}

/** `grants` (api-v1 v1.146), or null when one is broken or named twice. */
function parseGrants(rec: Record<string, unknown>): Grant[] | null {
	if (!Array.isArray(rec.grants)) return null;
	const grants = rec.grants.map(parseGrant);
	if (!grants.every((grant) => grant !== null)) return null;
	return new Set(grants.map((grant) => grant.project_id)).size === grants.length ? grants : null;
}

/** `GET /v1/host-approval-requests/{id}/page`, or null when any part is missing or unknown. */
export function parseHostApproval(payload: unknown): HostApprovalRequest | null {
	const rec = record(payload);
	if (!rec) return null;
	const state = STATES.find((known) => known === rec.state);
	const org_id = boundedText(rec, 'org_id', 36);
	const org_name = nameField(rec, 'org_name');
	const reason = boundedText(rec, 'reason', 1000);
	const expires_at = boundedText(rec, 'expires_at', 64);
	const grants = parseGrants(rec);
	if (!state || !org_id || !UUID.test(org_id) || !org_name || reason == null || !isWhen(expires_at) || !grants) return null;
	const client = record(rec.asked_by);
	const name = client && nameField(client, 'name');
	const host = client && boundedText(client, 'host', 300);
	if (rec.asked_by != null && (!name || host == null)) return null;
	if (!Array.isArray(rec.projects) || !Array.isArray(rec.items) || rec.items.length === 0 || rec.items.length > MAX_ITEMS) return null;
	const projects: HostApprovalRequest['projects'] = [];
	for (const raw of rec.projects) {
		const project = record(raw);
		const id = project && boundedText(project, 'id', 36);
		const label = project && nameField(project, 'name');
		if (!id || !UUID.test(id) || !label) return null;
		projects.push({ id, name: label });
	}
	const items: HostApprovalItem[] = [];
	for (const raw of rec.items) {
		const item = parseItem(raw);
		if (!item || items.some((other) => other.code === item.code)) return null;
		items.push(item);
	}
	return { assistant: byAssistant(rec), state, org_id, org_name, grants, projects, asked_by: name ? { name, host: host ?? '' } : null, reason, expires_at, items };
}

export function hostApprovalTitle(request: HostApprovalRequest): string {
	return t('enrolls_title_org', { count: request.items.length, organization: request.org_name });
}

/** The connection that asked: "Claude (claude.ai)". */
export function askedBy(request: HostApprovalRequest): string {
	if (request.assistant) return t('asked_row');
	const client = request.asked_by;
	if (!client) return t('status_unknown');
	return client.host ? `${client.name} (${client.host})` : client.name;
}

/** The proposed access, of the projects that are still there to pick. */
export function proposedGrants(request: HostApprovalRequest): Grant[] {
	return request.projects.flatMap((project) => request.grants.find((grant) => grant.project_id === project.id) ?? []);
}

/** A machine unlike the others starts unticked: the person ticks it after a look. */
export function tickedAtLoad(item: HostApprovalItem): boolean {
	return item.can_run && item.machine?.unlike === null;
}

/** The name the host has or will get; the code once the machine is gone. */
export function itemName(item: HostApprovalItem): string {
	return item.host?.name ?? item.machine?.new_name ?? item.code;
}

/** What to look at before ticking: why it cannot be added, why it stands out, or why its name changes. */
export function itemNotes(item: HostApprovalItem): string[] {
	if (!item.can_run) return item.why ? [t(BLOCKED[item.why])] : [];
	const { machine } = item;
	if (!machine) return [];
	const notes: string[] = [];
	if (machine.unlike) notes.push(t(UNLIKE[machine.unlike], { count: machine.unlike_minutes }));
	if (machine.name_taken) notes.push(t('enrolls_name_taken', { name: machine.hostname, new: machine.new_name }));
	else if (machine.new_name !== machine.hostname) notes.push(t('enrolls_name_twice', { name: machine.hostname }));
	return notes;
}

/** The API's own two facts first, then what the machine says about itself. */
export function itemFacts(item: HostApprovalItem, now = Date.now()): string[] {
	const { machine } = item;
	if (!machine) return [];
	const system = [machine.os, machine.arch].filter(Boolean).join(' ') || t('status_unknown');
	return [
		t('enrolls_from', { address: machine.remote_addr, ago: agoText(machine.created_at, now) }),
		t('enrolls_reports', { name: machine.hostname, system, version: machine.agent_version || t('status_unknown') })
	];
}

/** What Approve did with the machine, or null while the request waits. */
export function resultText(item: HostApprovalItem): string | null {
	switch (item.state) {
		case 'approved':
			return t('enrolls_approved');
		case 'enrolled':
			return t('enrolls_enrolled');
		case 'already':
			return t('enrolls_already');
		case 'skipped':
			// Its own link is over too once it expired, was denied or was approved there.
			if (item.why === 'already') return t('enrolls_already');
			return item.why ? t('enrolls_refused', { reason: t(BLOCKED[item.why]) }) : t('enrolls_skipped');
		case 'refused':
			return t('enrolls_refused', { reason: item.error ? t(BLOCKED[item.error]) : '' });
		default:
			return null;
	}
}
