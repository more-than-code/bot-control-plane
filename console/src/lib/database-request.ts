/**
 * The database request page (api-v1 v1.91, docs/spec-database-backup.md). An agent proposed backups for a database, or
 * other settings for one; the person who asked reviews them here. The page data names the secret with the connection
 * URL and never holds its value. Anything unexpected in it fails closed (null).
 */
import { byAssistant, type Asked } from './asked-by';
import { keepText, networkText, oneOf, parseNotes, parseSettings, record, scheduleText, testText, DATABASE_NAME, type DatabaseSettings, type Noted } from './database-shape';
import { t, type TextKey } from './i18n';
import { boundedText, nameField, UUID } from './request-shape';

const STATES = ['pending', 'approved', 'declined', 'withdrawn', 'expired'] as const;
export type DatabaseRequestState = (typeof STATES)[number];

export type DatabaseRequest = Asked & {
	state: DatabaseRequestState;
	project_id: string;
	project_name: string;
	org_name: string;
	/** '' when the host is gone or the project may not see it. */
	host_name: string;
	/** The host now, by the same rule; '' also for a new database. */
	current_host_name: string;
	name: string;
	settings: DatabaseSettings;
	/** The settings now; null for a new database. */
	current: DatabaseSettings | null;
	/** What a backup would still need after approval. */
	missing: Noted[];
	needs_passkey: boolean;
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	expires_at: string;
};

export type DatabaseRequestView = 'form' | 'approved' | 'declined' | 'withdrawn' | 'expired' | 'missing' | 'invalid' | 'error';

/** The page's own sentences, as text keys: the page and the actions say them with `t()`, a load never does. */
export const DATABASE_REQUEST_TEXT = {
	approved: 'dbreq_used',
	declined: 'dbreq_was_declined',
	withdrawn: 'req_withdrawn',
	expired: 'setup_expired',
	missing: 'dbreq_missing_request',
	invalid: 'req_invalid'
} as const satisfies Record<string, TextKey>;

/** `GET /v1/database-requests/{id}/page`, checked; null when it does not fit the contract. */
export function parseDatabaseRequest(payload: unknown): DatabaseRequest | null {
	const rec = record(payload);
	if (!rec || rec.kind !== 'setup' || typeof rec.needs_passkey !== 'boolean') return null;
	const state = oneOf(STATES, rec.state);
	const project_id = boundedText(rec, 'project_id', 36);
	const project_name = nameField(rec, 'project_name');
	const org_name = nameField(rec, 'org_name');
	const host_name = boundedText(rec, 'host_name', 200);
	const current_host_name = boundedText(rec, 'current_host_name', 200);
	const name = boundedText(rec, 'name', 24);
	const reason = boundedText(rec, 'reason', 200);
	const expires_at = boundedText(rec, 'expires_at', 64);
	const settings = parseSettings(rec.settings);
	const current = rec.current === null ? null : parseSettings(rec.current);
	const missing = parseNotes(rec.missing);
	if (!state || !project_id || !UUID.test(project_id) || !project_name || !org_name || host_name == null || current_host_name == null || !name || !DATABASE_NAME.test(name)) return null;
	if (reason == null || !expires_at || Number.isNaN(Date.parse(expires_at)) || !settings || !missing) return null;
	if (rec.current !== null && !current) return null;
	return { assistant: byAssistant(rec), state, project_id, project_name, org_name, host_name, current_host_name, name, settings, current, missing, needs_passkey: rec.needs_passkey, reason, expires_at };
}

export function databaseRequestView(state: DatabaseRequestState): DatabaseRequestView {
	return state === 'pending' ? 'form' : state;
}

export function databaseRequestTitle(request: DatabaseRequest): string {
	return t(request.current ? 'dbreq_title_change' : 'dbreq_title_new', { name: request.name, project: request.project_name });
}

/** The chosen host gets the connection URL, so one without a name still shows, with the start of its id. */
function hostText(name: string, settings: DatabaseSettings): string {
	return name || t('dbreq_host_unseen', { id: settings.host_id.slice(0, 8) });
}

/** A row of the page: what it will be, and what it is now when that differs. `said`: the rows of "What approving does" name it, so the compact view leaves it out. */
export type SettingRow = { key: string; label: string; value: string; was: string | null; said: boolean };

export function settingRows(request: DatabaseRequest): SettingRow[] {
	const list = (items: readonly string[]) => items.join(t('common_list_separator'));
	const rows = (settings: DatabaseSettings, host: string): Array<[string, string, string]> => [
		['host', t('db_host'), hostText(host, settings)],
		['url', t('db_url'), settings.url_ref],
		['read_url', t('db_read_url_short'), settings.read_url_ref || t('db_read_url_unset')],
		['schemas', t('db_schemas'), list(settings.schemas)],
		['network', t('db_network'), networkText(settings)],
		['schedule', t('db_schedule'), scheduleText(settings.schedule)],
		['keep', t('db_keep'), keepText(settings.keep)],
		['test', t('db_test'), testText(settings.test)]
	];
	const { schedule, test } = request.settings;
	const reads = request.settings.read_url_ref !== '' || (request.current?.read_url_ref ?? '') !== '';
	// `databaseEffects` names these, and only while a schedule runs.
	const named = schedule.every === 'off' ? [] : ['schedule', ...(request.host_name ? ['host'] : []), ...(test === 'weekly' ? ['test'] : [])];
	const now = request.current ? rows(request.current, request.current_host_name) : null;
	return rows(request.settings, request.host_name).map(([key, label, value], index) => {
		const before = now?.[index][2] ?? null;
		const was = before === value ? null : before;
		return { key, label, value, was, said: was === null && named.includes(key) };
	}).filter((row) => row.key !== 'read_url' || reads);
}
