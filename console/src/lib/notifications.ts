/**
 * The header bell (spec-header-org-project-bell §3.2): its accessible name and the `/v1` paths it reads and marks
 * through `$lib/api` (spec-console-embedded §9 PR 6b).
 */
import type { Notification, NotificationList, ProblemKind } from './api-types';
import { formatAgo, formatWhen, notAvailable } from './format';
import { i18n, t } from './i18n';

/** The bell's list (GET) and its read marks (POST), api-v1 v1.37 items 1 and 2. */
export const NOTIFICATIONS_PATH = '/v1/me/notifications';
export const NOTIFICATIONS_READ_PATH = '/v1/me/notifications/read';

/**
 * "Notifications, N unread, M need action", without the last part when nothing unread needs action, or
 * "Notifications" when nothing is unread or the list did not load.
 */
export function bellLabel(unread: number | null, needAction = 0): string {
	if (unread == null || unread <= 0) return t('bell_label');
	return needAction > 0 ? t('bell_label_urgent', { unread, urgent: needAction }) : t('bell_label_unread', { unread });
}

/** An unread open problem that needs action (api-v1 v1.41): the bell dot turns red while one exists. */
export function needsAction(item: Notification): boolean {
	// api-v1 v1.81: a pending removal of all passkeys is urgent until it is cancelled or takes effect.
	if (item.kind === 'passkey_removal_pending') return true;
	return item.kind === 'problem' && item.state === 'open' && item.level === 'needs_action' && !item.read;
}

/** How many unread open problems need action in the list (0 when it did not load). */
export function needActionCount(list: NotificationList | null): number {
	return list?.items.filter(needsAction).length ?? 0;
}

/**
 * A problem item's kind, from its link (bell items carry no problem kind, api-v1 v1.41 item 3): a host page is
 * `host_offline`, a host's Config files tab `host_file` (api-v1 v1.44), a host link ending `#agent-upgrade`
 * `agent_upgrade` (api-v1 v1.48), a host page over a range `host_resource` (api-v1 v1.49), a link ending
 * `#metrics-retention` `metrics_retention` (api-v1 v1.58), the registries section `registry_login`, a project's
 * `#log-limit` or a host's web server (`#edge`) `log_limit` (api-v1 v1.153), a link ending
 * `#backup-storage` `backup_storage`, a project's Databases tab `backup_failed` (also for `backup_stale`, api-v1 v1.91),
 * anything else (a catalog entry) `deploy`.
 */
export function problemKindOf(item: Notification): ProblemKind | null {
	if (item.kind !== 'problem') return null;
	if (item.href.startsWith('/hosts/') && /[?&]tab=files(&|#|$)/.test(item.href)) return 'host_file';
	if (item.href.startsWith('/hosts/') && item.href.endsWith('#agent-upgrade')) return 'agent_upgrade';
	if (item.href.startsWith('/hosts/') && /[?&]range=/.test(item.href)) return 'host_resource';
	if (item.href.endsWith('#log-limit') || (item.href.startsWith('/hosts/') && item.href.endsWith('#edge'))) return 'log_limit';
	if (item.href.startsWith('/hosts/')) return 'host_offline';
	if (item.href.endsWith('#metrics-retention')) return 'metrics_retention';
	if (item.href.endsWith('#backup-storage')) return 'backup_storage';
	if (/[?&]tab=databases(&|#|$)/.test(item.href)) return 'backup_failed';
	if (item.href.endsWith('#registries')) return 'registry_login';
	return 'deploy';
}

/** How often the bell reads again while the tab is visible (spec-bell-problems §3.3). */
export const BELL_POLL_MS = 2 * 60_000;

function span(ms: number): string {
	const minutes = Math.max(1, Math.floor(ms / 60_000));
	if (minutes < 60) return t('problem_minutes', { count: minutes });
	const hours = Math.floor(minutes / 60);
	if (hours < 48) return t('problem_hours', { count: hours });
	return t('problem_days', { count: Math.floor(hours / 24) });
}

/** A problem row's age: "open 25 min" or "resolved 3 h ago"; null for other kinds or a bad time. */
export function problemAge(item: Notification, now: number = Date.now()): string | null {
	if (item.kind !== 'problem') return null;
	const at = Date.parse(item.at);
	if (!Number.isFinite(at) || !Number.isFinite(now)) return null;
	const ms = Math.max(0, now - at);
	return item.state === 'resolved' ? t('problem_resolved_ago', { time: span(ms) }) : t('problem_open_for', { time: span(ms) });
}

/** A release's day, as its CHANGELOG states it: "24 Nov". UTC, so the day never shifts in the viewer's zone. */
function releaseDay(at: number): string {
	return i18n.formatDate(at, { day: 'numeric', month: 'short', timeZone: 'UTC' });
}

/** The tooltip of a release row's time: the CHANGELOG date only, with no invented clock time. */
export function releaseDateTitle(item: Notification): string | undefined {
	const at = Date.parse(item.at);
	return Number.isFinite(at)
		? t('bell_released', { date: i18n.formatDate(at, { day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' }) })
		: undefined;
}

/** A release row whose `at` is only its CHANGELOG date (api-v1 v1.57 `date_only`; missing means a date). */
export function releaseDateOnly(item: Notification): boolean {
	return item.kind === 'release' && item.date_only !== false;
}

/**
 * The time a bell row shows. A release the server dated by when it first served it (api-v1 v1.57) shows its age like
 * any row; one dated only by its CHANGELOG date (midnight UTC) shows that date ("24 Nov") rather than an age counted
 * from midnight. A problem shows "open 25 min" or "resolved 3 h ago"; anything else its age ("2 h ago").
 */
export function rowTime(item: Notification, now: number = Date.now()): string {
	if (releaseDateOnly(item)) {
		const at = Date.parse(item.at);
		return Number.isFinite(at) ? releaseDay(at) : notAvailable();
	}
	return problemAge(item, now) ?? formatAgo(item.at, now);
}

/** The hover text of a bell row's time: the release date for a date-only release, else the full time in `timeZone`. */
export function rowTitle(item: Notification, timeZone?: string): string | undefined {
	return releaseDateOnly(item) ? releaseDateTitle(item) : formatWhen(item.at, timeZone);
}

/** The read request body: one key from a row click, or every item from "Mark all read". */
export function readBody(keys: string[] | 'all'): string {
	return JSON.stringify(keys === 'all' ? { all: true } : { keys });
}
