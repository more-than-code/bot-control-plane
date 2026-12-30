/**
 * Databases, their backups, restore tests, restores and moves (api-v1 v1.93, docs/spec-database-backup.md): the shapes the Databases tab, the request
 * page and the organization's Backup storage read, checked here. No connection URL, storage secret or private key is
 * ever part of them. Anything unexpected fails closed (null).
 */
import { formatDecimalBytes } from './format';
import { i18n, t, type TextKey } from './i18n';
import { boundedText, UUID } from './request-shape';

export const SCHEDULE_KINDS = ['hourly', 'daily', 'weekly', 'off'] as const;
export type ScheduleKind = (typeof SCHEDULE_KINDS)[number];
export const WEEKDAYS = ['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday'] as const;
export type Weekday = (typeof WEEKDAYS)[number];

/** `at` (HH:MM) for daily and weekly, `day` for weekly; both are UTC and '' when they do not apply. */
export type Schedule = { every: ScheduleKind; at: string; day: Weekday | '' };
export const TEST_KINDS = ['weekly', 'off'] as const;
export type Keep = { hourly_days: number; daily_days: number };

export type DatabaseSettings = {
	host_id: string;
	/** `<env set>.<KEY>`: which env key holds the connection URL. */
	url_ref: string;
	/** The same for a login that can only read, which SQL reads through (api-v1 v1.129); '' for none. */
	read_url_ref: string;
	network: 'project' | 'host';
	networks: string[];
	schemas: string[];
	schedule: Schedule;
	keep: Keep;
	/** Restore the newest backup into a Postgres of its own once a week, and compare. */
	test: (typeof TEST_KINDS)[number];
};

/** A reason, wait or missing piece: the API's code and its sentence (English). */
export type Noted = { code: string; msg: string };

export const RUN_STATES = ['queued', 'running', 'succeeded', 'failed'] as const;

export const RUN_KINDS = ['backup', 'test', 'restore', 'check'] as const;
const HELD_STATES = ['waiting', 'stopped', 'started', 'not_started', 'left', 'idle'] as const;

/** A service that a restore or a move stops, and where it is now; `left` is stopped for good after a move. */
export type HeldService = { name: string; host_name: string; state: (typeof HELD_STATES)[number] };

export type DatabaseRun = {
	id: string;
	kind: (typeof RUN_KINDS)[number];
	trigger: 'schedule' | 'manual';
	state: (typeof RUN_STATES)[number];
	wait: Noted | null;
	reason: Noted | null;
	/** Postgres's own five-character code, when it gave one. */
	error_code: string;
	/** The roles, extensions or tables that the reason is about. */
	reason_names: string[];
	/** When the backup was made that a test or a restore reads; null for a backup. */
	source_at: string | null;
	/** The outcome of a restore was lost, and Deploybot is finding out which data the database holds. */
	checking: boolean;
	services: HeldService[];
	created_at: string;
	finished_at: string | null;
	/** The file's size; of a restore, that of the safety copy it made first (0 for none). */
	bytes: number;
	/** The file is still in the storage and can be restored. */
	stored: boolean;
	tables: number;
	rows: number;
	skipped_counts: number;
	/**
	 * What the database holds and this backup does not: other schemas (at most a few names) and large objects. Of a
	 * restore, the schemas that did not exist before it: restoring its safety copy removes them.
	 */
	other_schemas: string[];
	other_schema_total: number;
	large_objects: number;
	log_tail: string[];
};

export type Database = DatabaseSettings & {
	name: string;
	/** '' when the project may no longer see the host. */
	host_name: string;
	next_run_at: string | null;
	last_run: DatabaseRun | null;
	last_good: DatabaseRun | null;
	last_test: DatabaseRun | null;
	last_restore: DatabaseRun | null;
	missing: Noted[];
};

export type BackupStorage = { endpoint: string; region: string; bucket: string; key_id: string; recovery_key: string; created_at: string };

export const DATABASE_NAME = /^[a-z0-9](?:[a-z0-9-]{0,22}[a-z0-9])?$/;
export const URL_REF = /^[a-z0-9][a-z0-9-]{0,47}\.[A-Z_][A-Z0-9_]{0,63}$/;
export const TIME = /^(?:[01]\d|2[0-3]):[0-5]\d$/;
export const SCHEMAS_MAX = 16;
export const KEEP_HOURLY_MAX = 7;
export const KEEP_DAILY_MAX = 90;

export function record(value: unknown): Record<string, unknown> | null {
	return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
}

export function oneOf<T extends string>(values: readonly T[], value: unknown): T | null {
	return values.find((item) => item === value) ?? null;
}

function count(value: unknown): number | null {
	return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null;
}

function texts(value: unknown, max: number): string[] | null {
	return Array.isArray(value) && value.every((item) => typeof item === 'string' && item.length <= max) ? (value as string[]) : null;
}

/** An ISO time, null for null, and undefined for anything else. */
export function time(value: unknown): string | null | undefined {
	if (value === null) return null;
	return typeof value === 'string' && value.length <= 64 && !Number.isNaN(Date.parse(value)) ? value : undefined;
}

export function notedOf(value: unknown): Noted | null {
	const rec = record(value);
	const code = rec && boundedText(rec, 'code', 40);
	const msg = rec && boundedText(rec, 'msg', 300);
	return code && msg ? { code, msg } : null;
}

export function parseNotes(value: unknown): Noted[] | null {
	if (!Array.isArray(value)) return null;
	const notes = value.map(notedOf);
	return notes.every((note) => note != null) ? notes : null;
}

export function parseSettings(value: unknown): DatabaseSettings | null {
	const rec = record(value);
	const schedule = rec && record(rec.schedule);
	const keep = rec && record(rec.keep);
	if (!rec || !schedule || !keep) return null;
	const host_id = boundedText(rec, 'host_id', 36);
	const url_ref = boundedText(rec, 'url_ref', 120);
	const read_url_ref = boundedText(rec, 'read_url_ref', 120);
	const network = oneOf(['project', 'host'], rec.network);
	const networks = texts(rec.networks, 64);
	const schemas = texts(rec.schemas, 63);
	const every = oneOf(SCHEDULE_KINDS, schedule.every);
	const at = schedule.at === undefined ? '' : boundedText(schedule, 'at', 5);
	const day = schedule.day === undefined ? '' : oneOf(WEEKDAYS, schedule.day);
	const hourly_days = count(keep.hourly_days);
	const daily_days = count(keep.daily_days);
	const test = oneOf(TEST_KINDS, rec.test);
	if (!test || !host_id || !UUID.test(host_id) || !url_ref || !URL_REF.test(url_ref) || !network || !networks || !schemas || schemas.length === 0) return null;
	if (read_url_ref == null || (read_url_ref !== '' && !URL_REF.test(read_url_ref))) return null;
	if (!every || at == null || day == null || !hourly_days || !daily_days) return null;
	if ((every === 'daily' || every === 'weekly') !== TIME.test(at) || (every === 'weekly') !== (day !== '')) return null;
	return { host_id, url_ref, read_url_ref, network, networks, schemas, schedule: { every, at, day }, keep: { hourly_days, daily_days }, test };
}

function heldOf(value: unknown): HeldService | null {
	const rec = record(value);
	const name = rec && boundedText(rec, 'name', 200);
	const host_name = rec && boundedText(rec, 'host_name', 200);
	const state = rec && oneOf(HELD_STATES, rec.state);
	return name && host_name != null && state ? { name, host_name, state } : null;
}

export function parseRun(value: unknown): DatabaseRun | null {
	const rec = record(value);
	if (!rec) return null;
	const id = boundedText(rec, 'id', 36);
	const kind = oneOf(RUN_KINDS, rec.kind);
	const reason_names = texts(rec.reason_names, 200);
	const source_at = time(rec.source_at);
	const services = Array.isArray(rec.services) ? rec.services.map(heldOf) : [null];
	const trigger = oneOf(['schedule', 'manual'], rec.trigger);
	const state = oneOf(RUN_STATES, rec.state);
	const created_at = time(rec.created_at);
	const finished_at = time(rec.finished_at);
	const [bytes, tables, rows, skipped_counts, other_schema_total, large_objects] = [
		rec.bytes,
		rec.tables,
		rec.rows,
		rec.skipped_counts,
		rec.other_schema_total,
		rec.large_objects
	].map(count);
	const other_schemas = texts(rec.other_schemas, 63);
	const log_tail = texts(rec.log_tail, 4096);
	if (!kind || !reason_names || source_at === undefined || typeof rec.checking !== 'boolean' || !services.every((item) => item != null)) return null;
	if (!id || !UUID.test(id) || !trigger || !state || !created_at || finished_at === undefined || !other_schemas || !log_tail) return null;
	if (bytes == null || tables == null || rows == null || skipped_counts == null || other_schema_total == null || large_objects == null) return null;
	const error_code = rec.error_code === undefined ? '' : boundedText(rec, 'error_code', 5);
	if (error_code == null || typeof rec.stored !== 'boolean') return null;
	return {
		id, kind, reason_names, source_at, checking: rec.checking, services, trigger, state, wait: notedOf(rec.wait), reason: notedOf(rec.reason), error_code, created_at, finished_at,
		bytes, stored: rec.stored, tables, rows, skipped_counts, other_schemas, other_schema_total, large_objects, log_tail
	};
}

export function parseDatabase(value: unknown): Database | null {
	const rec = record(value);
	const settings = parseSettings(value);
	if (!rec || !settings) return null;
	const name = boundedText(rec, 'name', 24);
	const host_name = boundedText(rec, 'host_name', 200);
	const next_run_at = time(rec.next_run_at);
	const [last_run, last_good, last_test, last_restore] = [rec.last_run, rec.last_good, rec.last_test, rec.last_restore].map((run) => (run === null ? null : (parseRun(run) ?? undefined)));
	const missing = parseNotes(rec.missing);
	if (!name || !DATABASE_NAME.test(name) || host_name == null || next_run_at === undefined || !missing) return null;
	if (last_run === undefined || last_good === undefined || last_test === undefined || last_restore === undefined) return null;
	return { ...settings, name, host_name, next_run_at, last_run, last_good, last_test, last_restore, missing };
}

/** `GET …/databases` and `GET …/runs`: null for a malformed answer; a malformed row counts in `omitted`. */
export function parseItems<T>(payload: unknown, parse: (value: unknown) => T | null): { items: T[]; omitted: number } | null {
	const raw = record(payload)?.items;
	if (!Array.isArray(raw)) return null;
	const items = raw.map(parse).filter((item) => item != null);
	return { items, omitted: raw.length - items.length };
}

/** `GET /v1/orgs/{id}/backup-storage`: undefined for a malformed answer, null for no storage. */
export function parseBackupStorage(payload: unknown): BackupStorage | null | undefined {
	const rec = record(payload);
	if (!rec || rec.storage === undefined) return undefined;
	if (rec.storage === null) return null;
	const raw = record(rec.storage);
	if (!raw) return undefined;
	const endpoint = boundedText(raw, 'endpoint', 200);
	const region = boundedText(raw, 'region', 64);
	const bucket = boundedText(raw, 'bucket', 64);
	const key_id = boundedText(raw, 'key_id', 128);
	const recovery_key = boundedText(raw, 'recovery_key', 100);
	const created_at = time(raw.created_at);
	if (!endpoint?.startsWith('https://') || !region || !bucket || !key_id || !recovery_key?.startsWith('age1') || !created_at) return undefined;
	return { endpoint, region, bucket, key_id, recovery_key, created_at };
}

const EVERY_TEXT = { hourly: 'db_hourly', daily: 'db_daily', weekly: 'db_weekly', off: 'db_off' } as const satisfies Record<ScheduleKind, TextKey>;

export function scheduleKindText(every: ScheduleKind): string {
	return t(EVERY_TEXT[every]);
}

export function weekdayText(day: Weekday): string {
	return t(`db_day_${day}`);
}

/** "Every hour", "Every day at 03:30 UTC", "Every Monday at 03:30 UTC", "No schedule". */
export function scheduleText(schedule: Schedule): string {
	if (schedule.every === 'daily') return t('db_daily_at', { time: schedule.at });
	if (schedule.every === 'weekly' && schedule.day !== '') return t('db_weekly_at', { day: weekdayText(schedule.day), time: schedule.at });
	return scheduleKindText(schedule.every);
}

function countTexts(run: Pick<DatabaseRun, 'tables' | 'rows'>): { tables: string; rows: string } {
	const shown = new Intl.NumberFormat(i18n.locale).format(run.rows);
	return { tables: t('db_tables', { count: run.tables }), rows: t('db_rows', { count: run.rows, shown }) };
}

/** What a good backup holds: "48.2 MB, 41 tables, 128,734 rows". */
export function sizeText(run: Pick<DatabaseRun, 'bytes' | 'tables' | 'rows'>): string {
	return t('db_size_line', { size: formatDecimalBytes(run.bytes), ...countTexts(run) });
}

/** What a good test or restore compared: "41 tables, 128,734 rows". */
export function comparedText(run: Pick<DatabaseRun, 'tables' | 'rows'>): string {
	return t('db_compared', countTexts(run));
}

/** What can be restored from this run, for a restore its safety copy: "48.2 MB, …" or "Safety copy, 48.2 MB". */
export function backupText(run: DatabaseRun): string {
	return run.kind === 'restore' ? t('db_safety_copy', { size: formatDecimalBytes(run.bytes) }) : sizeText(run);
}

export function keepText(keep: Keep): string {
	return t('db_keep_text', { hourly: t('db_days', { count: keep.hourly_days }), daily: t('db_days', { count: keep.daily_days }) });
}

export function testText(test: DatabaseSettings['test']): string {
	return test === 'weekly' ? t('db_weekly') : t('db_off');
}

export function networkText(settings: Pick<DatabaseSettings, 'network' | 'networks'>): string {
	if (settings.network === 'host') return t('db_network_host');
	if (settings.networks.length === 0) return t('db_network_project');
	return t('db_network_project_with', { networks: settings.networks.join(t('common_list_separator')) });
}

/** True when `next` deletes copies sooner than `old`: the API then asks for a passkey check. */
export function keepsLess(old: Keep, next: Keep): boolean {
	return next.hourly_days < old.hourly_days || next.daily_days < old.daily_days;
}

export function runGoing(run: DatabaseRun | null): boolean {
	return run?.state === 'queued' || run?.state === 'running';
}

/** Something of this database is queued or running: the next has to wait. */
export function databaseBusy(database: Database): boolean {
	return [database.last_run, database.last_test, database.last_restore].some(runGoing);
}

/** What a good backup leaves out, one sentence each; empty when it holds everything. A restore's schemas mean something else. */
export function leftOut(run: DatabaseRun): string[] {
	if (run.kind !== 'backup') return [];
	const out: string[] = [];
	if (run.other_schema_total > 0) {
		const names = run.other_schemas.join(t('common_list_separator'));
		const more = run.other_schema_total - run.other_schemas.length;
		out.push(more > 0 ? t('db_left_schemas_more', { names, count: more }) : t('db_left_schemas', { names }));
	}
	if (run.large_objects > 0) out.push(t('db_left_objects', { count: run.large_objects }));
	return out;
}

/** A new recovery key: the private half is shown once and never sent back; the public half is what the API keeps. */
export type RecoveryKey = { recovery_key: string; public_key: string };

const AGE_PUBLIC = /^age1[02-9ac-hj-np-z]{58}$/;

export function parseRecoveryKey(payload: unknown): RecoveryKey | null {
	const rec = record(payload);
	const recovery_key = rec && boundedText(rec, 'recovery_key', 100);
	const public_key = rec && boundedText(rec, 'public_key', 100);
	return recovery_key?.startsWith('AGE-SECRET-KEY-1') && public_key && AGE_PUBLIC.test(public_key) ? { recovery_key, public_key } : null;
}

/** The public key to save for what the person pasted: the made key's when it matches, or their own. Null refuses it. */
export function recoveryPosted(pasted: string, made: RecoveryKey | null): string | null {
	const text = pasted.trim();
	if (made && text === made.recovery_key) return made.public_key;
	return AGE_PUBLIC.test(text) ? text : null;
}
