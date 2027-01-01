/**
 * The move page (api-v1 v1.93, docs/spec-database-backup.md, "Moving a database"). A person chose the new database on
 * the Databases tab, or an agent proposed it; the person confirms it here. Anything unexpected in the page data fails
 * closed (null).
 */
import { byAssistant, type Asked } from './asked-by';
import { DATABASE_NAME, notedOf, oneOf, parseNotes, parseRun, parseSettings, record, time, type DatabaseRun, type DatabaseSettings, type Noted } from './database-shape';
import type { DatabaseRequestState, DatabaseRequestView } from './database-request';
import type { TextKey } from './i18n';
import { boundedText, nameField, UUID } from './request-shape';
import { parseServices, type RestoreService } from './restore-request';

export const MOVE_MODES = ['rehearsal', 'final'] as const;
export type MoveMode = (typeof MOVE_MODES)[number];

/** One of the two databases, and what a run there needs and does not have. */
export type MoveSide = { database: string; project_id: string; project_name: string; project_slug: string; host_name: string; settings: DatabaseSettings; missing: Noted[] };

/** An approved move. A run is null before its turn, or once its database is gone. */
export type MoveState = {
	state: 'running' | 'succeeded' | 'failed';
	reason: Noted | null;
	created_at: string;
	finished_at: string | null;
	backup: DatabaseRun | null;
	restore: DatabaseRun | null;
	check: DatabaseRun | null;
};

export type MoveRequest = Asked & {
	state: DatabaseRequestState;
	mode: MoveMode;
	project_id: string;
	project_name: string;
	org_name: string;
	/** The new database, which takes the data. */
	name: string;
	/** The old one, whose data moves; '' when it is gone. */
	from: string;
	source: MoveSide | null;
	target: MoveSide | null;
	/** Why the two cannot be a move, '' when they can. */
	problem: string;
	/** The new database holds what an earlier move from the old one loaded. */
	reload: boolean;
	services: RestoreService[];
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	move: MoveState | null;
	expires_at: string;
};

export const MOVE_REQUEST_TEXT = {
	approved: 'restore_used',
	declined: 'move_was_declined',
	withdrawn: 'req_withdrawn',
	expired: 'move_expired',
	missing: 'restore_missing_request',
	invalid: 'req_invalid'
} as const satisfies Record<Exclude<DatabaseRequestView, 'form' | 'error'>, TextKey>;

function sideOf(value: unknown): MoveSide | null {
	const rec = record(value);
	const settings = rec && parseSettings(rec.settings);
	const missing = rec && parseNotes(rec.missing);
	if (!rec || !settings || !missing) return null;
	const database = boundedText(rec, 'database', 24);
	const project_id = boundedText(rec, 'project_id', 36);
	const project_name = nameField(rec, 'project_name');
	const project_slug = boundedText(rec, 'project_slug', 200);
	const host_name = boundedText(rec, 'host_name', 200);
	if (!database || !DATABASE_NAME.test(database) || !project_id || !UUID.test(project_id) || !project_name || !project_slug || host_name == null) return null;
	return { database, project_id, project_name, project_slug, host_name, settings, missing };
}

function stateOf(value: unknown): MoveState | null {
	const rec = record(value);
	const state = rec && oneOf(['running', 'succeeded', 'failed'], rec.state);
	const created_at = rec && time(rec.created_at);
	const finished_at = rec ? time(rec.finished_at) : undefined;
	if (!rec || !state || !created_at || finished_at === undefined) return null;
	const [backup, restore, check] = [rec.backup, rec.restore, rec.check].map((run) => (run === null ? null : (parseRun(run) ?? undefined)));
	if (backup === undefined || restore === undefined || check === undefined) return null;
	return { state, reason: notedOf(rec.reason), created_at, finished_at, backup, restore, check };
}

/** `GET /v1/database-requests/{id}/page` of a move, checked. */
export function parseMoveRequest(payload: unknown): MoveRequest | null {
	const rec = record(payload);
	const asked = rec && record(rec.move);
	if (!rec || !asked || rec.kind !== 'move' || rec.needs_passkey !== true || typeof rec.reload !== 'boolean') return null;
	const state = oneOf(['pending', 'approved', 'declined', 'withdrawn', 'expired'], rec.state);
	const mode = oneOf(MOVE_MODES, asked.mode);
	const project_id = boundedText(rec, 'project_id', 36);
	const project_name = nameField(rec, 'project_name');
	const org_name = nameField(rec, 'org_name');
	const name = boundedText(rec, 'name', 24);
	const from = boundedText(asked, 'from', 24);
	const problem = boundedText(rec, 'problem', 300);
	const reason = boundedText(rec, 'reason', 200);
	const expires_at = boundedText(rec, 'expires_at', 64);
	const source = rec.source === null ? null : sideOf(rec.source);
	const target = rec.target === null ? null : sideOf(rec.target);
	const move = asked.move === null ? null : stateOf(asked.move);
	const services = parseServices(rec.service_choices);
	if (!state || !mode || !project_id || !UUID.test(project_id) || !project_name || !org_name || !name || !DATABASE_NAME.test(name)) return null;
	if (from == null || (from !== '' && !DATABASE_NAME.test(from)) || problem == null || reason == null || !expires_at || Number.isNaN(Date.parse(expires_at)) || !services) return null;
	if ((rec.source !== null && !source) || (rec.target !== null && !target) || (asked.move !== null && !move)) return null;
	return { assistant: byAssistant(rec), state, mode, project_id, project_name, org_name, name, from, source, target, problem, reload: rec.reload, services, reason, move, expires_at };
}

/** The project of a side, with its slug when the other side's project has the same name. */
export function sideProject(side: MoveSide, other: MoveSide): string {
	return side.project_id !== other.project_id && side.project_name === other.project_name ? `${side.project_name} (${side.project_slug})` : side.project_name;
}

/** Both databases are there and could run; the name and the passkey are the person's part. */
export function canMove(request: MoveRequest): boolean {
	return request.problem === '' && [request.source, request.target].every((side) => side != null && side.missing.length === 0);
}
