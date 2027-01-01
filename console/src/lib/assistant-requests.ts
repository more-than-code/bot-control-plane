/**
 * The bigger jobs the assistant asks for (api-v1 v1.157, docs/spec-assistant-requests.md): what their card says. The person
 * answers on the request's own page, so a card's level is the one of that page, and only the API can raise it.
 */
import type { ApprovalImpact } from '@more-than-code/product-kit-web/approval';
import type { ChatActionState } from '@more-than-code/product-kit-web/chat';
import { kindsImpact, type SetupKind } from './approval-effects';
import { actImpact, type Act } from './approval-pages';
import { SCHEDULE_KINDS, scheduleText, testText, WEEKDAYS } from './database-shape';
import { accessLevelText } from './host-access';
import { t, type TextKey } from './i18n';

/** A row of the card as the API sends it. */
export type Row = { field: string; to: string };

/** Each kind's name, for the card that takes it back. */
const NAMES = {
	setup: 'req_type_setup',
	database_setup: 'dbreq_title',
	database_restore: 'appr_restore_kind',
	database_move: 'appr_move_kind',
	volume_copy: 'appr_vcopy_kind',
	host_approval: 'appr_host_kind',
	host_removal: 'appr_removal_kind'
} as const satisfies Record<string, TextKey>;
export type RequestKind = keyof typeof NAMES;

export function isRequestKind(kind: string): kind is RequestKind {
	return Object.hasOwn(NAMES, kind);
}

const valueOf = (rows: Row[], field: string) => rows.find((row) => row.field === field)?.to;

/** `entry` is the number of servers for the two kinds about hosts. */
export function requestTitle(kind: RequestKind, entry: string, rows: Row[]): string {
	const count = Number(entry);
	switch (kind) {
		case 'setup':
			return t('assist_req_setup', { entry });
		case 'database_setup':
			return t(valueOf(rows, 'new_database') ? 'assist_req_database' : 'assist_req_database_change', { entry });
		case 'database_restore':
			return t('assist_req_restore', { entry });
		case 'database_move':
			return t('assist_req_move', { entry });
		case 'volume_copy':
			return t('assist_req_copy', { entry });
		case 'host_approval':
			return t('assist_req_hosts', { count });
		case 'host_removal':
			return t('assist_req_removal', { count });
	}
}

function setupKinds(rows: Row[]): SetupKind[] {
	return rows.flatMap(({ field, to }): SetupKind[] => {
		if (field === 'new_project') return ['create_project'];
		if (field.startsWith('access:')) return [to === 'metrics' ? 'metrics_access' : 'deploy_access'];
		return field === 'domain' || field.startsWith('domain:') ? ['domain'] : [];
	});
}

function actOf(kind: Exclude<RequestKind, 'setup'>, rows: Row[]): Act {
	const final = valueOf(rows, 'mode') !== 'rehearsal';
	switch (kind) {
		case 'database_setup':
			return 'database';
		case 'database_restore':
			return 'restore';
		case 'database_move':
			return final ? 'move' : 'rehearsal';
		case 'volume_copy':
			return final ? 'volume' : 'volumetry';
		case 'host_approval':
			return 'host';
		case 'host_removal':
			return 'removal';
	}
}

/** Why the API raised the level of a kind that is not always at the highest. */
const RAISED: Partial<Record<RequestKind, TextKey>> = { database_setup: 'assist_req_why_less', database_move: 'assist_req_why_rehearsal' };

export function requestImpact(kind: RequestKind, level: 'ordinary' | 'interrupts' | 'highest', rows: Row[]): ApprovalImpact {
	const impact = kind === 'setup' ? kindsImpact(setupKinds(rows)) : actImpact(actOf(kind, rows));
	if (level === 'ordinary') return impact;
	const why = level === 'interrupts' ? RAISED[kind] : undefined;
	return { ...impact, severity: 'high', ...(why ? { reason: t(why) } : {}) };
}

/** What the card says of a request that has ended. One past its time has nothing to add. */
export function requestResult(state: ChatActionState, outcome: unknown): string | undefined {
	if (state === 'approved') return t('assist_req_approved');
	if (state === 'declined') return t('assist_req_declined');
	if (state === 'withdrawn') return t(outcome === 'unknown' ? 'assist_req_gone' : 'assist_req_withdrawn');
	return undefined;
}

const FIELDS: Record<string, TextKey> = {
	project: 'assist_act_project',
	new_project: 'assist_req_new_project',
	domain: 'assist_req_domain',
	new_database: 'assist_req_new_database',
	host: 'assist_act_host',
	address_setting: 'db_url',
	read_address_setting: 'db_read_url_short',
	network: 'db_network',
	networks: 'editor_networks',
	schemas: 'db_schemas',
	schedule: 'db_schedule',
	keep_hourly_days: 'db_keep_hourly',
	keep_daily_days: 'db_keep_daily',
	test: 'db_test',
	backup: 'restore_backup',
	from: 'move_from',
	to: 'move_to',
	mode: 'move_mode',
	volume: 'assist_req_volume',
	to_volume: 'assist_req_to_volume',
	from_host: 'assist_req_from_host',
	to_host: 'assist_req_to_host',
	servers: 'assist_req_servers',
	request: 'assist_req_request'
};

/** Fields that carry a name: `access:web-1`, `domain:Shop`. */
const NAMED_FIELDS: [prefix: string, label: TextKey][] = [
	['access:', 'assist_req_access'],
	['access_of:', 'assist_req_access_of'],
	['domain:', 'assist_req_domain_of']
];

/** The API's own words for a schedule: `daily 03:30 UTC`, `weekly monday 03:30 UTC`. */
function scheduleOf(value: string): string {
	const [every, ...rest] = value.replace(/ UTC$/, '').split(' ');
	const kind = SCHEDULE_KINDS.find((known) => known === every);
	const day = WEEKDAYS.find((known) => known === rest[0]) ?? '';
	const at = rest[day ? 1 : 0] ?? '';
	if (!kind || (kind === 'weekly' && !day) || ((kind === 'daily' || kind === 'weekly') && !at)) return value;
	return scheduleText({ every: kind, day, at });
}

/** One of the API's fixed words in the reader's language. Any other value stays as it is. */
export function requestValue(kind: RequestKind | 'take_back', field: string, value: string): string {
	if (field.startsWith('access:') || field.startsWith('access_of:')) return value === 'deploy' || value === 'metrics' ? accessLevelText(value) : value;
	switch (field) {
		case 'mode':
			if (value === 'rehearsal') return t('move_mode_rehearsal');
			return value === 'final' ? t(kind === 'volume_copy' ? 'assist_req_final_copy' : 'move_mode_final') : value;
		case 'schedule':
			return scheduleOf(value);
		case 'test':
			return value === 'weekly' || value === 'off' ? testText(value) : value;
		case 'network':
			return value === 'host' || value === 'project' ? t(value === 'host' ? 'db_network_host' : 'db_network_project') : value;
		case 'request':
			return isRequestKind(value) ? t(NAMES[value]) : value;
		default:
			return value;
	}
}

export function requestLabel(field: string): string {
	if (Object.hasOwn(FIELDS, field)) return t(FIELDS[field]);
	const named = NAMED_FIELDS.find(([prefix]) => field.startsWith(prefix));
	return named ? t(named[1], { name: field.slice(named[0].length) }) : field;
}
