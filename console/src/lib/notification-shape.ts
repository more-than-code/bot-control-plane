/**
 * The bell's list from `GET /v1/me/notifications` (api-v1 v1.37 items 1 and 2), checked item by item. The browser
 * reads it ($lib/notifications-bell); an item that does not fit the contract is left out.
 */
import type { Notification, NotificationList, ProtectionNoticeKind } from './api-types';
import { isRecord } from './shape';

/**
 * The API sends at most 20 items plus every open problem (api-v1 v1.41 item 3: open problems are never cut). This
 * cap only bounds a broken answer.
 */
const MAX_ITEMS = 200;
const MAX_KEY = 200;
const CONTROL = /[\u0000-\u001F\u007F]/;
/** A console path: one leading slash, no backslash, no whitespace. */
const CONSOLE_PATH = /^\/(?!\/)[^\s\\]*$/;

const PROTECTION_KINDS = new Set<unknown>([
	'project_protected',
	'project_unprotected',
	'project_unprotected_host',
	'project_unlocked',
	'member_passkey_added',
	'member_passkey_removal'
] satisfies ProtectionNoticeKind[]);

function line(value: unknown, max: number): string | null {
	if (typeof value !== 'string' || value.length > max || CONTROL.test(value)) return null;
	return value;
}

/** The limits a save changed, on items about them only (api-v1 v1.142). */
function changes(value: unknown): Notification['changes'] {
	if (!Array.isArray(value)) return undefined;
	return value.filter(isRecord).flatMap((one) => {
		const [name, from, to] = [line(one.name, 100), line(one.from, 100), line(one.to, 100)];
		return name && from != null && to != null ? [{ name, from, to }] : [];
	});
}

/** One item, or null when it does not fit the contract (it is then left out, not the whole list). */
export function parseNotification(value: unknown): Notification | null {
	if (!isRecord(value)) return null;
	const key = line(value.key, MAX_KEY);
	const title = line(value.title, 300);
	const detail = line(value.detail, 500) ?? '';
	const href = line(value.href, 500);
	const at = line(value.at, 64);
	if (!key || !title || !href || !CONSOLE_PATH.test(href) || !at || Number.isNaN(Date.parse(at))) return null;
	if (typeof value.read !== 'boolean') return null;
	if (value.kind === 'release') {
		// api-v1 v1.57: only an explicit false means `at` is a real time; an older API sends no field.
		return { key, kind: 'release', title, detail, href, at, read: value.read, date_only: value.date_only !== false };
	}
	if (value.kind === 'host_update' || value.kind === 'password_reset' || value.kind === 'report_pictures_failing' || value.kind === 'report_pictures_full') {
		return { key, kind: value.kind, title, detail, href, at, read: value.read };
	}
	if (value.kind === 'passkey_added' || value.kind === 'passkey_removed' || value.kind === 'passkey_removal_pending') {
		// api-v1 v1.81: a pending removal is never read; the API says so too.
		return { key, kind: value.kind, title, detail, href, at, read: value.kind === 'passkey_removal_pending' ? false : value.read };
	}
	if (value.kind === 'sign_in_method_added' || value.kind === 'sign_in_method_removed') {
		// api-v1 v1.97: the console words the row from these two; without them it shows the API's English.
		const provider = line(value.provider, 40) || undefined;
		const label = line(value.label, 320) || undefined;
		return { key, kind: value.kind, title, detail, href, at, read: value.read, provider, label };
	}
	if (value.kind === 'server_setting_saved' || value.kind === 'server_setting_cleared') {
		// api-v1 v1.118: the label is the group's id; the console words the row from it.
		return { key, kind: value.kind, title, detail, href, at, read: value.read, label: line(value.label, 100) || undefined };
	}
	if (value.kind === 'server_limits_saved') {
		return { key, kind: value.kind, title, detail, href, at, read: value.read, label: line(value.label, 100) || undefined, changes: changes(value.changes) };
	}
	if (value.kind === 'project_received' || value.kind === 'project_passed') {
		return { key, kind: value.kind, title, detail, href, at, read: value.read, project: line(value.project, 200) || undefined };
	}
	if (value.kind === 'relay_left') {
		return { key, kind: value.kind, title, detail, href, at, read: false, label: line(value.label, 200) || undefined, person: line(value.person, 320) || undefined };
	}
	if (PROTECTION_KINDS.has(value.kind)) {
		// api-v1 v1.103: the console words the row from these; without them it shows the API's English.
		const until = line(value.until, 64);
		return {
			key,
			kind: value.kind as ProtectionNoticeKind,
			title,
			detail,
			href,
			at,
			read: value.read,
			project: line(value.project, 200) || undefined,
			person: line(value.person, 320) || undefined,
			until: until && !Number.isNaN(Date.parse(until)) ? until : undefined
		};
	}
	if (value.kind !== 'problem') return null;
	// api-v1 v1.41: a problem carries its level and state; a resolved one is never unread.
	if (value.level !== 'needs_action' && value.level !== 'heads_up') return null;
	if (value.state !== 'open' && value.state !== 'resolved') return null;
	const read = value.state === 'resolved' ? true : value.read;
	return { key, kind: 'problem', title, detail, href, at, read, level: value.level, state: value.state };
}

/** `unread` is recounted from the items kept, so the dot never disagrees with the rows. */
export function parseNotificationList(payload: unknown): NotificationList | null {
	if (!isRecord(payload) || !Array.isArray(payload.items)) return null;
	const items = payload.items
		.slice(0, MAX_ITEMS)
		.map(parseNotification)
		.filter((item): item is Notification => item != null);
	return { items, unread: items.filter((item) => !item.read).length };
}
