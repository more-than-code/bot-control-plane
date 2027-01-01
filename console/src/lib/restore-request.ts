/**
 * The restore page (api-v1 v1.92, docs/spec-database-backup.md, "Restoring"). A person chose a backup on the Databases
 * tab, or an agent proposed it; the person confirms it here. Anything unexpected in the page data fails closed (null).
 */
import { byAssistant, type Asked } from './asked-by';
import { oneOf, parseNotes, parseRun, parseSettings, record, DATABASE_NAME, type DatabaseRun, type DatabaseSettings, type Noted } from './database-shape';
import type { DatabaseRequestState, DatabaseRequestView } from './database-request';
import type { TextKey } from './i18n';
import { boundedText, nameField, UUID } from './request-shape';

/** A service the restore or move can stop, on every host that runs it. */
export type RestoreService = { name: string; hosts: string[]; uses: boolean; suggested: boolean };

export type RestoreRequest = Asked & {
	state: DatabaseRequestState;
	project_id: string;
	project_name: string;
	org_name: string;
	name: string;
	/** '' when the project may no longer see the host. */
	host_name: string;
	/** The database that is replaced; null when it was removed meanwhile. */
	target: DatabaseSettings | null;
	/** Null when it is no longer stored, or the caller may no longer restore it. */
	backup: DatabaseRun | null;
	/** The project of the backup, '' without one. Names are not unique, so the page compares ids and shows the slug. */
	from_project_id: string;
	from_slug: string;
	from_project: string;
	from_database: string;
	services: RestoreService[];
	/** What the restore needs and does not have. */
	missing: Noted[];
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	/** The restore itself, once approved. */
	run: DatabaseRun | null;
	expires_at: string;
};

export const RESTORE_REQUEST_TEXT = {
	approved: 'restore_used',
	declined: 'restore_was_declined',
	withdrawn: 'req_withdrawn',
	expired: 'restore_expired',
	missing: 'restore_missing_request',
	invalid: 'req_invalid'
} as const satisfies Record<Exclude<DatabaseRequestView, 'form' | 'error'>, TextKey>;

/** One row per service: the API stops it on every host, so its hosts are one choice. */
export function parseServices(value: unknown): RestoreService[] | null {
	if (!Array.isArray(value)) return null;
	const byName = new Map<string, RestoreService>();
	for (const item of value) {
		const rec = record(item);
		const name = rec && boundedText(rec, 'name', 200);
		const host = rec && boundedText(rec, 'host_name', 200);
		if (!rec || !name || !host || typeof rec.uses !== 'boolean' || typeof rec.suggested !== 'boolean') return null;
		const known = byName.get(name);
		if (known) known.hosts.push(host);
		else byName.set(name, { name, hosts: [host], uses: rec.uses, suggested: rec.suggested });
	}
	return [...byName.values()];
}

/** `GET /v1/database-requests/{id}/page` of a restore, checked. */
export function parseRestoreRequest(payload: unknown): RestoreRequest | null {
	const rec = record(payload);
	const restore = rec && record(rec.restore);
	if (!rec || !restore || rec.kind !== 'restore' || rec.needs_passkey !== true) return null;
	const state = oneOf(['pending', 'approved', 'declined', 'withdrawn', 'expired'], rec.state);
	const project_id = boundedText(rec, 'project_id', 36);
	const project_name = nameField(rec, 'project_name');
	const org_name = nameField(rec, 'org_name');
	const host_name = boundedText(rec, 'host_name', 200);
	const name = boundedText(rec, 'name', 24);
	const from_project = boundedText(rec, 'from_project', 200);
	const from_project_id = rec.from_project_id === null ? '' : boundedText(rec, 'from_project_id', 36);
	const from_slug = boundedText(rec, 'from_slug', 200);
	const from_database = boundedText(rec, 'from_database', 24);
	const reason = boundedText(rec, 'reason', 200);
	const expires_at = boundedText(rec, 'expires_at', 64);
	const target = rec.target === null ? null : parseSettings(rec.target);
	const backup = rec.backup === null ? null : parseRun(rec.backup);
	const run = restore.run === null ? null : parseRun(restore.run);
	const services = parseServices(rec.service_choices);
	const missing = parseNotes(rec.missing);
	if (!state || !project_id || !UUID.test(project_id) || !project_name || !org_name || host_name == null || !name || !DATABASE_NAME.test(name)) return null;
	if (from_project == null || from_database == null || reason == null || !expires_at || Number.isNaN(Date.parse(expires_at)) || !services || !missing) return null;
	if (from_project_id == null || from_slug == null || (backup ? !UUID.test(from_project_id) : from_project_id !== '')) return null;
	if ((rec.target !== null && !target) || (rec.backup !== null && !backup) || (restore.run !== null && !run)) return null;
	return { assistant: byAssistant(rec), state, project_id, project_name, org_name, name, host_name, target, backup, from_project_id, from_slug, from_project, from_database, services, missing, reason, run, expires_at };
}

/** The backup is of the database that it replaces. */
export function fromItself(request: RestoreRequest): boolean {
	return request.from_project_id === request.project_id && request.from_database === request.name;
}

/** The backup's project, with its slug when the target's project has the same name. */
export function fromProject(request: RestoreRequest): string {
	const { from_project: name, from_slug: slug } = request;
	return request.from_project_id !== request.project_id && name === request.project_name ? `${name} (${slug})` : name;
}

/** Everything the restore needs is there; the name and the passkey are the person's part. */
export function canRestore(request: RestoreRequest): boolean {
	return request.backup != null && request.target != null && request.missing.length === 0;
}
