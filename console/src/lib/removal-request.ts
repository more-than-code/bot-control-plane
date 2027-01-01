/**
 * The removal page (api-v1 v1.101, docs/spec-removal-requests.md). An agent named hosts that are gone for good; the
 * person who asked sees what each host is now, can untick any, and removes the rest with one tap. Every sentence is
 * written here; the agent's note is plain text. Anything unexpected in the page data fails closed (null).
 */
import { byAssistant, type Asked } from '$lib/asked-by';
import { outcomeText } from '$lib/deploy-log';
import { formatWhen } from '$lib/format';
import { i18n, t, type TextKey } from '$lib/i18n';
import { boundedText, isRequestId, nameField, UUID } from '$lib/request-shape';

const STATES = ['pending', 'approved', 'declined', 'withdrawn', 'expired'] as const;
export type RemovalState = (typeof STATES)[number];

const ITEM_STATES = ['proposed', 'already', 'done', 'skipped', 'refused'] as const;

/** Why a host is not removed here: an item's `error_code`, or `reason_code` of what it is now. */
const BLOCKED = {
	online: 'remove_blocked_online',
	recently_connected: 'remove_blocked_recent',
	has_database: 'remove_blocked_database',
	not_found: 'remove_blocked_gone',
	already_removed: 'remove_already',
	forbidden: 'remove_blocked_forbidden',
	error: 'remove_blocked_error'
} as const satisfies Record<string, TextKey>;
type BlockedCode = keyof typeof BLOCKED;

export type RemovalItem = {
	id: string;
	name: string;
	state: (typeof ITEM_STATES)[number];
	/** Why a refused host is still there. */
	error: BlockedCode | null;
	/** What is true of the host right now. */
	now: {
		/** Empty when the host is not in the organization any more. */
		status: string;
		last_seen_at: string | null;
		agent_version: string;
		always_on: boolean;
		projects: Array<{ name: string; level: string }>;
		services: string[];
		services_total: number;
		can_run: boolean;
		why: BlockedCode | null;
	};
};

export type RemovalRequest = Asked & {
	state: RemovalState;
	org_id: string;
	org_name: string;
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	expires_at: string;
	items: RemovalItem[];
};

/** The hosts to untick and remove, the outcome, or one problem. */
export type RemovalView = 'form' | 'approved' | 'declined' | 'withdrawn' | 'expired' | 'missing' | 'invalid' | 'error';

/** The page's own sentences, as text keys: the page and the actions say them with `t()`, a load never does. */
export const REMOVAL_TEXT = {
	declined: 'remove_was_declined',
	declinedNow: 'remove_declined_now',
	withdrawn: 'req_withdrawn',
	expired: 'setup_expired',
	missing: 'setup_missing',
	invalid: 'req_invalid'
} as const satisfies Record<string, TextKey>;

/** Removal requests use the shared request id rule (an id, or a handle from the Requests page). */
export const isRemovalRequestId = isRequestId;

export function removalView(state: RemovalState): RemovalView {
	return state === 'pending' ? 'form' : state;
}

/** The API takes at most this many hosts in one request. */
const MAX_ITEMS = 20;

function record(value: unknown): Record<string, unknown> | null {
	return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
}

/** A known code, null for none, undefined for anything else. */
function blockedCode(value: unknown): BlockedCode | null | undefined {
	if (value == null) return null;
	return typeof value === 'string' && Object.hasOwn(BLOCKED, value) ? (value as BlockedCode) : undefined;
}

function parseNow(value: unknown): RemovalItem['now'] | null {
	const rec = record(value);
	if (!rec) return null;
	const status = boundedText(rec, 'status', 32);
	const agent_version = boundedText(rec, 'agent_version', 80);
	const last_seen_at = rec.last_seen_at == null ? null : boundedText(rec, 'last_seen_at', 64);
	const why = blockedCode(rec.reason_code);
	const { always_on, can_run, services_total } = rec;
	if (status == null || agent_version == null || why === undefined) return null;
	if (rec.last_seen_at != null && (!last_seen_at || Number.isNaN(Date.parse(last_seen_at)))) return null;
	if (typeof always_on !== 'boolean' || typeof can_run !== 'boolean' || can_run !== (why === null)) return null;
	if (!Array.isArray(rec.projects) || !Array.isArray(rec.services) || !Number.isInteger(services_total)) return null;
	const projects: RemovalItem['now']['projects'] = [];
	for (const raw of rec.projects) {
		const project = record(raw);
		const name = project && nameField(project, 'name');
		const level = project && boundedText(project, 'level', 32);
		if (!name || !level) return null;
		projects.push({ name, level });
	}
	const services = rec.services.filter((name): name is string => typeof name === 'string' && name.length <= 200);
	if (services.length !== rec.services.length || (services_total as number) < services.length) return null;
	return { status, last_seen_at, agent_version, always_on, projects, services, services_total: services_total as number, can_run, why };
}

function parseItem(value: unknown): RemovalItem | null {
	const rec = record(value);
	if (!rec || rec.kind !== 'host') return null;
	const id = boundedText(rec, 'id', 36);
	const name = boundedText(rec, 'name', 200);
	const state = ITEM_STATES.find((known) => known === rec.state);
	const error = blockedCode(rec.error_code);
	const now = parseNow(rec.now);
	if (!id || !UUID.test(id) || !name || !state || error === undefined || !now) return null;
	return { id, name, state, error, now };
}

/** `GET /v1/removal-requests/{id}/page`, or null when any part is missing or unknown. */
export function parseRemovalRequest(payload: unknown): RemovalRequest | null {
	const rec = record(payload);
	if (!rec) return null;
	const state = STATES.find((known) => known === rec.state);
	const org_id = boundedText(rec, 'org_id', 36);
	const org_name = nameField(rec, 'org_name');
	const reason = boundedText(rec, 'reason', 1000);
	const expires_at = boundedText(rec, 'expires_at', 64);
	if (!state || !org_id || !UUID.test(org_id) || !org_name || reason == null || !expires_at || Number.isNaN(Date.parse(expires_at))) return null;
	if (!Array.isArray(rec.items) || rec.items.length === 0 || rec.items.length > MAX_ITEMS) return null;
	const items: RemovalItem[] = [];
	for (const raw of rec.items) {
		const item = parseItem(raw);
		if (!item || items.some((other) => other.id === item.id)) return null;
		items.push(item);
	}
	return { assistant: byAssistant(rec), state, org_id, org_name, reason, expires_at, items };
}

export function removalTitle(request: RemovalRequest): string {
	return t('remove_title_org', { count: request.items.length, organization: request.org_name });
}

/** The person may tick it: it was proposed, and nothing stands in the way now. */
export function canTick(item: RemovalItem): boolean {
	return item.state === 'proposed' && item.now.can_run;
}

/** A host that is set to sleep starts unticked: being offline says nothing about it. */
export function tickedAtLoad(item: RemovalItem): boolean {
	return canTick(item) && item.now.always_on;
}

/** Why a waiting host cannot be ticked, or null. */
export function blockedText(item: RemovalItem): string | null {
	if (item.state === 'already') return t('remove_already');
	return item.now.why ? t(BLOCKED[item.now.why]) : null;
}

/** What Approve did with the host, or null while the request waits. */
export function resultText(item: RemovalItem): string | null {
	switch (item.state) {
		case 'done':
			return t('remove_done');
		case 'already':
			return t('remove_already');
		case 'skipped':
			return t('remove_skipped');
		case 'refused':
			return t('remove_refused', { reason: t(BLOCKED[item.error ?? 'error']) });
		default:
			return null;
	}
}

const UNITS = [
	['day', 86_400_000],
	['hour', 3_600_000],
	['minute', 60_000]
] as const;

/** "3 hours ago", in the person's language. */
export function agoText(iso: string, now = Date.now()): string {
	const ms = Math.max(0, now - Date.parse(iso));
	const [unit, size] = UNITS.find(([, length]) => ms >= length) ?? UNITS[2];
	return new Intl.RelativeTimeFormat(i18n.locale).format(-Math.floor(ms / size), unit);
}

/** What the person needs to know a host by: its status, its last sign of life, who uses it and what it ran. */
export function hostFacts(item: RemovalItem, timeZone?: string): string[] {
	const { now } = item;
	if (!now.status) return [];
	const seen = now.last_seen_at ? t('remove_last_seen', { ago: agoText(now.last_seen_at), when: formatWhen(now.last_seen_at, timeZone) }) : t('remove_never_seen');
	const facts = [`${outcomeText(now.status)} · ${seen}`];
	const used =
		now.projects.length > 0
			? t('remove_used_by', { projects: now.projects.map((project) => `${project.name} (${t(project.level === 'deploy' ? 'remove_level_deploy' : 'remove_level_metrics')})`).join(', ') })
			: t('remove_no_project');
	facts.push(now.agent_version ? `${t('remove_agent', { version: now.agent_version })} · ${used}` : used);
	if (now.services.length > 0) {
		const names = now.services.slice(0, 5).join(', ');
		const more = now.services_total - Math.min(5, now.services.length);
		facts.push(more > 0 ? t('remove_reported_more', { names, count: more }) : t('remove_reported', { names }));
	}
	return facts;
}
