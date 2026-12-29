import { error, fail, isHttpError, isRedirect, redirect, type RequestEvent } from '@sveltejs/kit';
import { DATABASE_NAME, KEEP_DAILY_MAX, KEEP_HOURLY_MAX, oneOf, parseItems, parseRun, record, SCHEDULE_KINDS, SCHEMAS_MAX, TIME, URL_REF, WEEKDAYS, type DatabaseRun } from '$lib/database-shape';
import { formText } from '$lib/form';
import { t } from '$lib/i18n';
import { MOVE_MODES } from '$lib/move-request';
import { present } from '$lib/redact';
import { ApiError, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { isRequestId } from '$lib/request-shape';
import { isUuid } from '$lib/validate';
import { backTo } from '$lib/url';

/** The Databases tab's actions (api-v1 v1.93). They name the secret with the connection URL and never see its value. */

const RUNS_SHOWN = 50;

/** A failure of the add or edit dialog (`databaseForm` is the database's name, '' when it is new), of the remove or move dialog, or of a card. */
export type DatabaseFailure = { databaseForm: string | null; databaseRemove: string | null; databaseMove: string | null; databaseName: string | null; stepUp: boolean };

function databasePath(event: RequestEvent, name: string): string {
	const id = event.params.id;
	if (!id || !isUuid(id)) error(404, 'Not found');
	return `/v1/projects/${id}/databases/${encodeURIComponent(name)}`;
}

function refused(event: RequestEvent, status: number, message: string, where: Partial<DatabaseFailure>) {
	const failure: DatabaseFailure = { databaseForm: null, databaseRemove: null, databaseMove: null, databaseName: null, stepUp: false, ...where };
	return fail(status, present(event, { scope: 'databases' as const, message, ...failure }));
}

function apiRefused(event: RequestEvent, err: unknown, where: Partial<DatabaseFailure>) {
	if (isRedirect(err) || isHttpError(err)) throw err;
	const known = err instanceof ApiError ? err : null;
	const status = known && known.status >= 400 && known.status <= 599 ? known.status : 503;
	return refused(event, status, loadFailure(err).message, { ...where, stepUp: known?.code === 'step_up_required' });
}

function names(value: string): string[] {
	return [...new Set(value.split(/[\s,]+/).filter(Boolean))];
}

/** The PUT body from the form, or what is wrong with it. */
function settingsFrom(form: FormData): { body: Record<string, unknown> } | { message: string } {
	const host_id = formText(form, 'host_id');
	const url_ref = formText(form, 'url_ref');
	const read_url_ref = formText(form, 'read_url_ref');
	const network = formText(form, 'network') === 'host' ? 'host' : 'project';
	const schemas = names(formText(form, 'schemas'));
	const every = oneOf(SCHEDULE_KINDS, formText(form, 'every'));
	const at = formText(form, 'at').slice(0, 5);
	const day = oneOf(WEEKDAYS, formText(form, 'day'));
	const hourly_days = Number(formText(form, 'hourly_days'));
	const daily_days = Number(formText(form, 'daily_days'));
	if (!isUuid(host_id)) return { message: t('db_bad_host') };
	if (!URL_REF.test(url_ref)) return { message: t('db_bad_url') };
	if (read_url_ref !== '' && !URL_REF.test(read_url_ref)) return { message: t('db_bad_read_url') };
	if (schemas.length === 0 || schemas.length > SCHEMAS_MAX) return { message: t('db_bad_schemas') };
	const timed = every === 'daily' || every === 'weekly';
	if (!every || (timed && !TIME.test(at)) || (every === 'weekly' && !day)) return { message: t('db_bad_schedule') };
	const within = (value: number, max: number) => Number.isInteger(value) && value >= 1 && value <= max;
	if (!within(hourly_days, KEEP_HOURLY_MAX) || !within(daily_days, KEEP_DAILY_MAX)) return { message: t('db_bad_keep') };
	const schedule = { every, ...(timed ? { at } : {}), ...(every === 'weekly' ? { day } : {}) };
	const networks = network === 'project' ? names(formText(form, 'networks')) : [];
	return { body: { host_id, url_ref, read_url_ref, network, networks, schemas, schedule, keep: { hourly_days, daily_days }, test: formText(form, 'test') === 'off' ? 'off' : 'weekly' } };
}

/** PUT …/databases/{name}: add a database, or save all of its settings. */
export async function saveDatabase(event: RequestEvent) {
	requireUser(event);
	const form = await event.request.formData();
	const name = formText(form, 'name').trim();
	const isNew = formText(form, 'mode') === 'create';
	const where = { databaseForm: isNew ? '' : name };
	if (!DATABASE_NAME.test(name)) return refused(event, 400, t('db_bad_name'), where);
	const read = settingsFrom(form);
	if ('message' in read) return refused(event, 400, read.message, where);
	const path = databasePath(event, name);
	try {
		// The API's PUT adds or replaces. Add must not change a database that someone else added meanwhile, and Edit
		// must not bring back one that someone removed.
		const there = await exists(event, path);
		if (isNew && there) return refused(event, 409, t('db_name_taken', { name }), where);
		if (!isNew && !there) return refused(event, 409, t('db_removed_meanwhile', { name }), where);
		await apiFetch(event, path, { method: 'PUT', body: JSON.stringify(read.body) });
	} catch (err) {
		return apiRefused(event, err, where);
	}
	redirect(303, backTo(event.url));
}

async function exists(event: RequestEvent, path: string): Promise<boolean> {
	try {
		await apiFetch(event, path);
		return true;
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return false;
		throw err;
	}
}

/** One call for a listed database; a failure shows where it was asked. */
async function onDatabase(event: RequestEvent, method: 'POST' | 'DELETE', suffix = '') {
	requireUser(event);
	const name = formText(await event.request.formData(), 'name');
	if (!DATABASE_NAME.test(name)) return refused(event, 400, t('db_invalid'), {});
	try {
		await apiFetch(event, databasePath(event, name) + suffix, { method });
	} catch (err) {
		return apiRefused(event, err, method === 'DELETE' ? { databaseRemove: name } : { databaseName: name });
	}
	redirect(303, backTo(event.url));
}

/** DELETE …/databases/{name}: stop backing it up. The database is not touched. */
export const removeDatabase = (event: RequestEvent) => onDatabase(event, 'DELETE');

/** POST …/databases/{name}/backup. */
export const backupDatabase = (event: RequestEvent) => onDatabase(event, 'POST', '/backup');

/** POST …/databases/{name}/test: restore the newest backup into a Postgres of its own and compare. */
export const testDatabase = (event: RequestEvent) => onDatabase(event, 'POST', '/test');

/** Makes a restore or move request and opens the page where the person confirms it. */
async function openRequest(event: RequestEvent, page: '/restore' | '/move', body: object, where: Partial<DatabaseFailure>) {
	const id = event.params.id;
	if (!id || !isUuid(id)) error(404, 'Not found');
	let request: unknown;
	try {
		const made = await apiFetch(event, `/v1/projects/${id}/database-requests`, { method: 'POST', body: JSON.stringify(body) });
		request = record(made)?.request_id;
	} catch (err) {
		return apiRefused(event, err, where);
	}
	if (typeof request !== 'string' || !isRequestId(request)) return refused(event, 502, t('api_unexpected'), where);
	redirect(303, `${page}/${request}`);
}

/** Without `run` it is the newest backup. */
export async function restoreDatabase(event: RequestEvent) {
	requireUser(event);
	const form = await event.request.formData();
	const name = formText(form, 'name');
	const run_id = formText(form, 'run');
	if (!DATABASE_NAME.test(name) || (run_id !== '' && !isUuid(run_id))) return refused(event, 400, t('db_invalid'), {});
	return openRequest(event, '/restore', { kind: 'restore', name, run_id }, { databaseName: name });
}

/** Moves `from` into `name`, another database of the same project. */
export async function moveDatabase(event: RequestEvent) {
	requireUser(event);
	const form = await event.request.formData();
	const from = formText(form, 'from');
	const name = formText(form, 'name');
	const mode = oneOf(MOVE_MODES, formText(form, 'mode'));
	if (!DATABASE_NAME.test(from) || !DATABASE_NAME.test(name) || !mode) return refused(event, 400, t('db_invalid'), {});
	return openRequest(event, '/move', { kind: 'move', name, from, mode }, { databaseMove: from });
}

/** The newest runs, for the history dialog, which reads the answer itself. */
export async function databaseRuns(event: RequestEvent) {
	requireUser(event);
	const name = formText(await event.request.formData(), 'name');
	const answer = (runs: DatabaseRun[] | null, message: string | null) => present(event, { runs, message });
	if (!DATABASE_NAME.test(name)) return fail(400, answer(null, t('db_invalid')));
	try {
		const list = parseItems(await apiFetch(event, `${databasePath(event, name)}/runs?limit=${RUNS_SHOWN}`), parseRun);
		return list ? answer(list.items, null) : fail(502, answer(null, t('api_unexpected')));
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return fail(err instanceof ApiError && err.status >= 400 ? err.status : 503, answer(null, loadFailure(err).message));
	}
}
