/**
 * The signed-in user's open requests (api-v1 v1.33 item 8, spec-agent-usability-1 F2): value, file, connect,
 * setup (v1.76), removal (v1.101), copy (v1.90), database (v1.91), restore (v1.92) and move (v1.93) requests that still wait. The API sends a handle (the stored
 * SHA-256 of the id), never the id, and no reason, value or URL. Each row links to its fill page by `h-<handle>`.
 */
import { t, type TextKey } from '$lib/i18n';
import { boundedText, isRequestHandle, UUID } from '$lib/request-shape';

export const OPEN_REQUEST_TYPES = ['value', 'file', 'connect', 'setup', 'removal', 'copy', 'database', 'restore', 'move'] as const;
export type OpenRequestType = (typeof OPEN_REQUEST_TYPES)[number];

export type OpenRequest = {
	type: OpenRequestType;
	handle: string;
	/** Null for a removal, and for a setup request whose project is not created yet. */
	project_id: string | null;
	/** A removal's is its organization's name. */
	project_name: string;
	/** `set.KEY`, the file name, `ghcr.io`, a setup request's host name (empty without a host), a removal's host names, a copy's `<source project>.<source set>`, or the name of a database. Plain text. */
	subject: string;
	expires_at: string;
	created_at: string;
};

/** The API sends at most 60. */
export const OPEN_REQUESTS_MAX = 60;

const TYPE_LABELS: Record<OpenRequestType, TextKey> = {
	value: 'req_type_value',
	file: 'req_type_file',
	connect: 'github_connect',
	setup: 'req_type_setup',
	removal: 'remove_title',
	copy: 'req_type_copy',
	database: 'dbreq_type',
	restore: 'restore_title',
	move: 'move_title'
};

export function openRequestTypeLabel(type: OpenRequestType): string {
	return t(TYPE_LABELS[type]);
}

/** The fill page of a request, by its handle. */
export function openRequestHref(request: Pick<OpenRequest, 'type' | 'handle'>): string {
	const base = { value: '/fill', file: '/fill-file', connect: '/connect', setup: '/setup', removal: '/remove', copy: '/copy', database: '/database', restore: '/restore', move: '/move' }[request.type];
	return `${base}/h-${request.handle}`;
}

function parseItem(value: unknown): OpenRequest | null {
	if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
	const record = value as Record<string, unknown>;
	const type = record.type;
	if (typeof type !== 'string' || !(OPEN_REQUEST_TYPES as readonly string[]).includes(type)) return null;
	const handle = record.handle;
	if (!isRequestHandle(handle)) return null;
	// A removal has no project, and a setup request may have none yet.
	const noProject = record.project_id == null && (type === 'setup' || type === 'removal');
	const project_id = noProject ? null : boundedText(record, 'project_id', 36);
	// A setup request for several projects (api-v1 v1.100) lists up to 16 names here.
	const project_name = boundedText(record, 'project_name', type === 'setup' ? 1400 : 200);
	// A removal names up to 20 hosts.
	const subject = boundedText(record, 'subject', type === 'removal' ? 2000 : 200);
	const expires_at = boundedText(record, 'expires_at', 64);
	const created_at = boundedText(record, 'created_at', 64);
	if (!noProject && (!project_id || !UUID.test(project_id))) return null;
	// A setup request without a host has no subject.
	if (project_name == null || subject == null || (subject === '' && type !== 'setup') || !expires_at || !created_at) return null;
	if (Number.isNaN(Date.parse(expires_at)) || Number.isNaN(Date.parse(created_at))) return null;
	return { type: type as OpenRequestType, handle, project_id, project_name, subject, expires_at, created_at };
}

/** `GET /v1/me/requests`. A malformed answer is null; a malformed row is dropped. Newest first, at most 60. */
export function parseOpenRequests(payload: unknown): OpenRequest[] | null {
	if (!payload || typeof payload !== 'object' || Array.isArray(payload)) return null;
	const items = (payload as Record<string, unknown>).items;
	if (!Array.isArray(items)) return null;
	const out: OpenRequest[] = [];
	const seen = new Set<string>();
	for (const item of items.slice(0, OPEN_REQUESTS_MAX)) {
		const row = parseItem(item);
		if (!row || seen.has(`${row.type}:${row.handle}`)) continue;
		seen.add(`${row.type}:${row.handle}`);
		out.push(row);
	}
	return out.sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
}
