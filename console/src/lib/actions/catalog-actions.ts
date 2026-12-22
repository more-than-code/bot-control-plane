import { error, fail, isHttpError, isRedirect, redirect, type RequestEvent } from '@sveltejs/kit';
import { randomUuid } from '$lib/uuid';
import {
	GRANT_ACTIONS,
	IMAGE_GRANT_ACTIONS,
	byteLength,
	cleanCommand,
	cleanDir,
	cleanEnv,
	cleanPort,
	cleanRestart,
	cleanRunAs,
	duplicateEntryMessage,
	isAllowedRunAs,
	isCatalogName,
	isIdempotencyKey
} from '$lib/catalog';
import type { CatalogGrant, CatalogGrantAction, Host, Member } from '$lib/api-types';
import { t } from '$lib/i18n';
import { logLinesChoice } from '$lib/log-lines';
import type { CatalogDraft, CatalogEditorState, CatalogPermissionsState, CatalogRunKind, CatalogRunState } from '$lib/project-action';
import { ApiError, actionFailure, apiFetch, apiList } from '$lib/request-api';
import { formText } from '$lib/form';
import { requireUser } from '$lib/request-api';
import { roleAtLeast } from '$lib/roles';
import { present } from '$lib/redact';
import { cleanEnvSources, envSourcesFromForm } from '$lib/image-spec';
import { saveImageEntry } from '$lib/actions/image-actions';
import { parseCatalogGrants, parseCatalogPreview, parseHost, parseImageLogs, parseImageStatus, parseMember, parseProgramLogs, parseProgramStatus } from '$lib/shape';
import { isUuid } from '$lib/validate';
import { backTo } from '$lib/url';
import { parseCloneAnswer, type CloneResult } from '$lib/catalog-clone';

function projectIdOf(params: { id?: string }): string {
	if (!params.id || !isUuid(params.id)) error(404, 'Not found');
	return params.id;
}

function apiStatus(err: unknown): number {
	return err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
}

function apiMessage(err: unknown): string {
	if (err instanceof ApiError) return err.msg;
	console.error('bot api request failed');
	return t('api_unavailable');
}

function editorMode(form: FormData): 'create' | 'edit' {
	return formText(form, 'editor_mode') === 'edit' ? 'edit' : 'create';
}

function entryName(form: FormData): string | null {
	const name = formText(form, 'entry_name');
	return isCatalogName(name) ? name : null;
}

function readEnv(form: FormData): { rows: CatalogDraft['env']; message: string | null } {
	const keys = form.getAll('env_key');
	const values = form.getAll('env_value');
	if (keys.length !== values.length) return { rows: [], message: t('rule_env_no_key') };
	if (keys.length > 64) return { rows: [], message: t('rule_env_max') };
	const rows: CatalogDraft['env'] = [];
	for (let index = 0; index < keys.length; index += 1) {
		const key = keys[index];
		const value = values[index];
		if (typeof key !== 'string' || typeof value !== 'string') return { rows: [], message: t('rule_env_no_key') };
		if (key.length > 64 || new TextEncoder().encode(value).byteLength > 4096) {
			return { rows: [], message: t('rule_env_long') };
		}
		rows.push({ key, value });
	}
	return { rows, message: null };
}

function draftFrom(form: FormData): { draft: CatalogDraft; message: string | null } {
	const env = readEnv(form);
	const sources = envSourcesFromForm(form);
	const restartRaw = formText(form, 'restart');
	const name = formText(form, 'name');
	const command = formText(form, 'command');
	const dir = formText(form, 'dir').trim();
	const runAs = formText(form, 'run_as');
	const port = formText(form, 'port').trim();
	const draft: CatalogDraft = {
		name,
		command,
		shell: formText(form, 'shell') === '1',
		dir,
		runAs,
		port,
		restart: restartRaw === 'no' ? 'no' : 'on-failure',
		env: env.rows,
		envSets: sources.envSets,
		secrets: sources.secrets
	};
	if (name.length > 48) {
		return { draft, message: t('rule_program_name') };
	}
	if (command.length > 4096 || byteLength(command) > 4096) {
		return { draft, message: t('rule_command') };
	}
	if (dir.length > 255 || byteLength(dir) > 255) {
		return { draft, message: t('rule_dir') };
	}
	if (runAs.length > 32) {
		return { draft, message: t('rule_run_as') };
	}
	if (port.length > 5) {
		return { draft, message: t('rule_expected_port') };
	}
	if (restartRaw !== '' && restartRaw !== 'on-failure' && restartRaw !== 'no') {
		return { draft, message: t('rule_restart') };
	}
	return { draft, message: env.message ?? sources.message };
}

function editorResult(
	event: RequestEvent,
	status: number,
	mode: 'create' | 'edit',
	name: string | null,
	draft: CatalogDraft,
	preview: CatalogEditorState['preview'],
	previewMessage: string | null,
	message: string | null
) {
	const catalogEditor: CatalogEditorState = { mode, name, draft, preview, previewMessage, message };
	return fail(status, present(event, { scope: 'catalog' as const, catalogEditor }));
}

async function loadHosts(event: RequestEvent, id: string): Promise<Host[] | null> {
	try {
		const list = await apiList(event, `/v1/projects/${id}/hosts`, parseHost);
		if (list.truncated) return null;
		return list.items;
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return null;
	}
}

async function loadMembers(event: RequestEvent, id: string): Promise<Member[] | null> {
	try {
		const list = await apiList(event, `/v1/projects/${id}/members`, parseMember);
		if (list.truncated) return null;
		return list.items;
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return null;
	}
}

type ProgramBody = { ok: true; body: Record<string, unknown> } | { ok: false; message: string };

/** `entryName` is the entry being edited: its own private set refs (`@<entry>.KEY`, api-v1 v1.33 item 6) are kept. */
function programBody(draft: CatalogDraft, hosts: Host[], includeName: boolean, entryName: string | null = null): ProgramBody {
	const command = cleanCommand(draft.command);
	if (!command) return { ok: false, message: t('rule_command') };
	const dir = cleanDir(draft.dir);
	if (!dir) return { ok: false, message: t('rule_dir') };
	const runAs = cleanRunAs(draft.runAs);
	if (!runAs || !isAllowedRunAs(hosts, runAs, draft.shell)) {
		return { ok: false, message: t('rule_run_as') };
	}
	const port = cleanPort(draft.port);
	if (port === undefined) return { ok: false, message: t('rule_expected_port') };
	const restart = cleanRestart(draft.restart);
	if (!restart) return { ok: false, message: t('rule_restart') };
	const env = cleanEnv(draft.env);
	if (!env.ok) return { ok: false, message: env.message };
	const sources = cleanEnvSources(draft.envSets, draft.secrets, undefined, entryName);
	if (!sources.ok) return { ok: false, message: sources.message };
	const body: Record<string, unknown> = { kind: 'program', command, shell: draft.shell, dir, run_as: runAs, restart };
	if (includeName) {
		if (!isCatalogName(draft.name)) {
			return { ok: false, message: t('rule_program_name') };
		}
		body.name = draft.name;
	}
	if (Object.keys(env.env).length > 0) body.env = env.env;
	// Left out when empty, like env. PUT replaces the whole spec, so an edit that clears them drops them.
	if (sources.envSets.length > 0) body.env_sets = sources.envSets;
	if (Object.keys(sources.secretEnv).length > 0) body.secret_env = sources.secretEnv;
	if (port != null) body.port = port;
	return { ok: true, body };
}

function permissionsState(name: string, grants: CatalogGrant[], message: string | null, loaded: boolean): CatalogPermissionsState {
	return { name, grants, message, loaded };
}

function grantActionsOf(form: FormData): readonly CatalogGrantAction[] {
	return formText(form, 'entry_kind') === 'image' ? IMAGE_GRANT_ACTIONS : GRANT_ACTIONS;
}

function roleGrant(form: FormData, role: 'admin' | 'viewer', allowed: readonly CatalogGrantAction[]): CatalogGrant | null {
	const actions = allowed.filter((action) => formText(form, `${role}_${action}`) === '1');
	if (actions.length === 0) return null;
	return { subject: `role:${role}`, actions: [...actions] };
}

function memberIndexes(form: FormData): number[] | null {
	const found = new Set<number>();
	for (const key of form.keys()) {
		const match = /^member_(\d+)_user$/.exec(key);
		if (!match) continue;
		const index = Number(match[1]);
		if (!Number.isInteger(index) || index < 0 || index >= 100) return null;
		found.add(index);
	}
	if (found.size > 100) return null;
	return [...found].sort((left, right) => left - right);
}

function readGrants(form: FormData, members: Member[]): { grants: CatalogGrant[]; message: string | null } {
	const allowed = grantActionsOf(form);
	const grants: CatalogGrant[] = [];
	const admin = roleGrant(form, 'admin', allowed);
	const viewer = roleGrant(form, 'viewer', allowed);
	if (admin) grants.push(admin);
	if (viewer) grants.push(viewer);
	const indexes = memberIndexes(form);
	if (indexes == null) return { grants, message: t('perm_max') };
	const seen = new Set<string>();
	let message: string | null = null;
	for (const index of indexes) {
		const user = formText(form, `member_${index}_user`);
		const actions = allowed.filter((action) => formText(form, `member_${index}_${action}`) === '1');
		if (user === '' && actions.length === 0) continue;
		if (!isUuid(user)) {
			message ??= user === '' ? t('perm_pick') : t('perm_bad_member');
			continue;
		}
		const member = members.find((item) => item.user_id === user);
		if (!member) message ??= t('perm_not_current');
		else if (member.role === 'owner') message ??= t('perm_owner_has');
		if (seen.has(user)) message ??= t('perm_once');
		seen.add(user);
		if (actions.length === 0) message ??= t('perm_needs_action');
		else grants.push({ subject: `user:${user}`, actions: [...actions] });
	}
	if (grants.length > 100) return { grants: grants.slice(0, 100), message: t('perm_max') };
	return { grants, message };
}

/** Where a result goes: the entry, its host, and the copy's service row (null for a not-running item). */
type RunTarget = { name: string; hostId: string; serviceId: string | null };

function runResult(
	target: RunTarget,
	kind: CatalogRunKind,
	status: CatalogRunState['status'],
	logs: CatalogRunState['logs'],
	message: string | null
): CatalogRunState {
	return { ...target, kind, resultId: randomUuid(), status, logs, message };
}

/** Run, stop, restart and logs are posted from a copy row, so the result goes back there. */
function runFailure(event: RequestEvent, status: number, target: RunTarget, kind: CatalogRunKind, message: string) {
	return fail(status, present(event, { scope: 'catalog' as const, catalogAction: runResult(target, kind, null, null, message) }));
}

async function saveEntry(event: RequestEvent, mode: 'create' | 'edit') {
	requireUser(event);
	const id = projectIdOf(event.params);
	const form = await event.request.formData();
	if (formText(form, 'entry_kind') === 'image') return saveImageEntry(event, mode, form, id);
	const built = draftFrom(form);
	const name = mode === 'edit' ? entryName(form) : null;
	if (mode === 'edit' && !name) {
		return editorResult(event, 400, mode, null, built.draft, null, null, t('catalog_bad_entry'));
	}
	if (built.message) return editorResult(event, 400, mode, name, built.draft, null, null, built.message);
	const hosts = await loadHosts(event, id);
	if (!hosts) return editorResult(event, 503, mode, name, built.draft, null, null, t('rule_hosts_unread'));
	const body = programBody(built.draft, hosts, mode === 'create', name);
	if (!body.ok) return editorResult(event, 400, mode, name, built.draft, null, null, body.message);
	const path = mode === 'create' ? `/v1/projects/${id}/catalog` : `/v1/projects/${id}/catalog/${name}`;
	try {
		await apiFetch(event, path, { method: mode === 'create' ? 'POST' : 'PUT', body: JSON.stringify(body.body) });
		redirect(303, backTo(event.url));
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		if (mode === 'create' && err instanceof ApiError && err.code === 'conflict') {
			return editorResult(event, 409, mode, name, built.draft, null, null, duplicateEntryMessage(built.draft.name));
		}
		return editorResult(event, apiStatus(err), mode, name, built.draft, null, null, apiMessage(err));
	}
}

async function catalogAct(event: RequestEvent, kind: CatalogRunKind) {
	requireUser(event);
	const id = projectIdOf(event.params);
	const form = await event.request.formData();
	const name = formText(form, 'name');
	const hostId = formText(form, 'host_id');
	const serviceId = formText(form, 'service_id');
	const target: RunTarget = {
		name: isCatalogName(name) ? name : '',
		hostId: isUuid(hostId) ? hostId : '',
		serviceId: isUuid(serviceId) ? serviceId : null
	};
	if (!isCatalogName(name)) return runFailure(event, 400, target, kind, t('catalog_bad_entry'));
	if (!isUuid(hostId)) return runFailure(event, 400, target, kind, t('catalog_pick_host'));
	const image = formText(form, 'entry_kind') === 'image';
	const body: { host_id: string; idempotency_key?: string; lines?: number } = { host_id: hostId };
	if (kind === 'logs' && form.has('lines')) {
		// Left out, the API default (200) applies.
		const lines = logLinesChoice(image ? 'image' : 'program', formText(form, 'lines'));
		if (lines == null) return runFailure(event, 400, target, kind, t('logs_pick_lines'));
		body.lines = lines;
	}
	if (kind !== 'logs') {
		const key = formText(form, 'idempotency_key');
		if (!isIdempotencyKey(key)) return runFailure(event, 400, target, kind, t('catalog_bad_key'));
		body.idempotency_key = key;
	}
	try {
		const payload = await apiFetch(event, `/v1/projects/${id}/catalog/${name}/${kind}`, {
			method: 'POST',
			body: JSON.stringify(body)
		});
		if (kind === 'logs') {
			const logs = image ? parseImageLogs(payload) : parseProgramLogs(payload);
			if (!logs) return runFailure(event, 502, target, kind, t('api_unexpected'));
			return present(event, { scope: 'catalog' as const, catalogAction: runResult(target, kind, null, logs, null) });
		}
		const status = image ? parseImageStatus(payload) : parseProgramStatus(payload);
		if (!status) return runFailure(event, 502, target, kind, t('api_unexpected'));
		return present(event, { scope: 'catalog' as const, catalogAction: runResult(target, kind, status, null, null) });
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return runFailure(event, apiStatus(err), target, kind, apiMessage(err));
	}
}

export async function catalogCreate(event: RequestEvent) {
	return saveEntry(event, 'create');
}

export async function catalogUpdate(event: RequestEvent) {
	return saveEntry(event, 'edit');
}

export async function catalogDelete(event: RequestEvent) {
	requireUser(event);
	const id = projectIdOf(event.params);
	const name = formText(await event.request.formData(), 'name');
	if (!isCatalogName(name)) return fail(400, present(event, { scope: 'catalog' as const, message: t('catalog_bad_entry') }));
	try {
		await apiFetch(event, `/v1/projects/${id}/catalog/${name}`, { method: 'DELETE' });
		redirect(303, backTo(event.url));
	} catch (err) {
		return actionFailure(event, err, 'catalog');
	}
}

/** Clone an entry into a new one in the same project (api-v1 v1.66). The dialog then opens the new entry's Edit. */
export async function catalogClone(event: RequestEvent) {
	requireUser(event);
	const id = projectIdOf(event.params);
	const form = await event.request.formData();
	const source = formText(form, 'source');
	const name = formText(form, 'name').trim();
	const answer = (result: CloneResult | null, message: string | null) =>
		present(event, { scope: 'catalog' as const, catalogClone: { source, result, message } });
	if (!isCatalogName(source)) return fail(400, answer(null, t('catalog_bad_entry')));
	if (!isCatalogName(name)) return fail(400, answer(null, t('clone_bad_name')));
	try {
		const payload = await apiFetch(event, `/v1/projects/${id}/catalog/${source}/clone`, {
			method: 'POST',
			body: JSON.stringify({ name })
		});
		const result = parseCloneAnswer(payload);
		if (!result) return fail(502, answer(null, t('api_unexpected')));
		return answer(result, null);
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return fail(apiStatus(err), answer(null, apiMessage(err)));
	}
}

export async function catalogParse(event: RequestEvent) {
	requireUser(event);
	const id = projectIdOf(event.params);
	const form = await event.request.formData();
	const built = draftFrom(form);
	const mode = editorMode(form);
	const name = mode === 'edit' ? entryName(form) : null;
	if (built.message) return editorResult(event, 400, mode, name, built.draft, null, built.message, null);
	const command = cleanCommand(built.draft.command);
	if (!command) {
		return editorResult(event, 400, mode, name, built.draft, null, t('rule_command'), null);
	}
	try {
		const payload = await apiFetch(event, `/v1/projects/${id}/catalog/parse`, {
			method: 'POST',
			body: JSON.stringify({ command, shell: built.draft.shell })
		});
		const preview = parseCatalogPreview(payload);
		if (!preview) return editorResult(event, 502, mode, name, built.draft, null, t('api_unexpected'), null);
		return present(event, {
			scope: 'catalog' as const,
			catalogEditor: { mode, name, draft: built.draft, preview, previewMessage: null, message: null }
		});
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return editorResult(event, apiStatus(err), mode, name, built.draft, null, apiMessage(err), null);
	}
}

export async function catalogRun(event: RequestEvent) {
	return catalogAct(event, 'run');
}

export async function catalogStop(event: RequestEvent) {
	return catalogAct(event, 'stop');
}

export async function catalogRestart(event: RequestEvent) {
	return catalogAct(event, 'restart');
}

export async function catalogLogs(event: RequestEvent) {
	return catalogAct(event, 'logs');
}

/**
 * One entry's grants, for the Permissions drawer. The drawer posts this with `fetch`, so the page load does not run.
 * Only the project owner reads grants: the console checks the session role first, and the API refuses anyone else too.
 */
export async function catalogPermissionsRead(event: RequestEvent) {
	requireUser(event);
	const id = projectIdOf(event.params);
	const name = formText(await event.request.formData(), 'name');
	if (!isCatalogName(name)) {
		return fail(400, present(event, { scope: 'catalog' as const, permissions: permissionsState('', [], t('catalog_bad_entry'), false) }));
	}
	const role = event.locals.projects.find((project) => project.id === id)?.role ?? null;
	if (!roleAtLeast(role, 'owner')) {
		return fail(403, present(event, { scope: 'catalog' as const, permissions: permissionsState(name, [], t('perm_owner_only'), false) }));
	}
	try {
		const grants = parseCatalogGrants(await apiFetch(event, `/v1/projects/${id}/catalog/${name}/permissions`));
		if (!grants) return fail(502, present(event, { scope: 'catalog' as const, permissions: permissionsState(name, [], t('api_unexpected'), false) }));
		return present(event, { scope: 'catalog' as const, permissions: permissionsState(name, grants, null, true) });
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return fail(apiStatus(err), present(event, { scope: 'catalog' as const, permissions: permissionsState(name, [], apiMessage(err), false) }));
	}
}

export async function catalogPermissions(event: RequestEvent) {
	requireUser(event);
	const id = projectIdOf(event.params);
	const form = await event.request.formData();
	const name = formText(form, 'name');
	// A refused save keeps the drawer's form and Save (`loaded` stays true): only the first read can leave it without them.
	if (!isCatalogName(name)) {
		return fail(400, present(event, { scope: 'catalog' as const, permissions: permissionsState(name, [], t('catalog_bad_entry'), true) }));
	}
	const members = await loadMembers(event, id);
	if (!members) {
		return fail(503, present(event, { scope: 'catalog' as const, permissions: permissionsState(name, [], t('perm_members_failed'), true) }));
	}
	const read = readGrants(form, members);
	if (read.message) {
		return fail(400, present(event, { scope: 'catalog' as const, permissions: permissionsState(name, read.grants, read.message, true) }));
	}
	try {
		await apiFetch(event, `/v1/projects/${id}/catalog/${name}/permissions`, {
			method: 'PUT',
			body: JSON.stringify({ grants: read.grants })
		});
		redirect(303, backTo(event.url));
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return fail(apiStatus(err), present(event, { scope: 'catalog' as const, permissions: permissionsState(name, read.grants, apiMessage(err), true) }));
	}
}
