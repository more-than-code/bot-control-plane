/**
 * The page where a person lets an AI agent read one database for a while (api-v1 v1.129, docs/spec-sql-runs.md). The
 * app's name and the reason are the app's own words: plain text, never a link. Anything unexpected fails closed (null).
 */
import { DATABASE_NAME, oneOf, record, time, URL_REF } from '$lib/database-shape';
import { t } from '$lib/i18n';
import { boundedText, nameField, UUID } from '$lib/request-shape';

const STATES = ['pending', 'approved', 'declined', 'expired', 'ended'] as const;

/** Which login a read uses. `privileged` is null when nobody looked yet. */
export type SqlLogin = { which: 'full' | 'read'; ref: string; privileged: boolean | null };

export type SqlRequest = {
	state: (typeof STATES)[number];
	project_id: string;
	project_name: string;
	database: string;
	login: SqlLogin;
	/** The agent shows the same code beside its link. */
	code: string;
	reason: string;
	expires_at: string;
	/** When an approved access ends. */
	until: string | null;
	/** Why it cannot be allowed any more, in the API's words; '' when it can. */
	blocked: string;
	minutes: number;
	client: { name: string; connected_at: string; last_used_at: string | null; new: boolean };
};

export type SqlRequestView = 'form' | 'approved' | 'ended' | 'declined' | 'expired' | 'missing' | 'invalid' | 'error';

const CODE = /^[A-Z2-7]{4}-[A-Z2-7]{4}$/;

export function parseSqlLogin(value: unknown): SqlLogin | null {
	const rec = record(value);
	const which = oneOf(['full', 'read'], rec?.which);
	const ref = rec && boundedText(rec, 'ref', 120);
	if (!rec || !which || !ref || !URL_REF.test(ref) || (rec.privileged !== null && typeof rec.privileged !== 'boolean')) return null;
	return { which, ref, privileged: rec.privileged };
}

/** `GET /v1/sql-requests/{id}/page`, or null when any part is missing or unknown. */
export function parseSqlRequest(payload: unknown): SqlRequest | null {
	const rec = record(payload);
	const app = record(rec?.client);
	if (!rec || !app || rec.kind !== 'access') return null;
	const state = oneOf(STATES, rec.state);
	const project_id = boundedText(rec, 'project_id', 36);
	const project_name = nameField(rec, 'project_name');
	const database = boundedText(rec, 'database', 24);
	const login = parseSqlLogin(rec.login);
	const code = boundedText(rec, 'code', 9);
	const reason = boundedText(rec, 'reason', 1000);
	const blocked = boundedText(rec, 'blocked', 1000);
	const expires_at = time(rec.expires_at);
	const until = time(rec.until);
	const { minutes } = rec;
	const name = nameField(app, 'name');
	const connected_at = time(app.connected_at);
	const last_used_at = time(app.last_used_at);
	if (!state || !project_id || !UUID.test(project_id) || !project_name || !database || !DATABASE_NAME.test(database) || !login) return null;
	if (!code || !CODE.test(code) || reason == null || blocked == null || !expires_at || until === undefined || (state === 'approved' && !until)) return null;
	if (typeof minutes !== 'number' || !Number.isInteger(minutes) || minutes < 1) return null;
	if (name == null || !connected_at || last_used_at === undefined || typeof app.new !== 'boolean') return null;
	return { state, project_id, project_name, database, login, code, reason, expires_at, until, blocked, minutes, client: { name, connected_at, last_used_at, new: app.new } };
}

export function sqlRequestTitle(request: SqlRequest): string {
	return t('sqlreq_title_name', { database: request.database, project: request.project_name, minutes: request.minutes });
}
