/**
 * What someone sees of a project that is only open to their organization (`via: 'visibility'`, api-v1 v1.126). The API
 * builds these answers from listed fields (`api/internal/api/standing.go`), so they have parsers of their own.
 */
import { apiCall } from './api';
import type { Health, HostStatus, ImageOutcome, ProjectService, ServiceRuntime } from './api-types';
import { runtimeFromImageState, type ServiceEntryRef } from './service-actions';
import { isCatalogName } from './catalog';
import { imageDigestOf, isHostStatus, isImageOutcome, isRecord, optionalText, text, timestamp } from './shape';
import { isUuid } from './validate';

export type ViewedHost = { id: string; name: string; status: HostStatus };
export type ViewedEntry = { id: string; name: string; kind: 'program' | 'image'; image: string | null; logs: boolean; last_deployed_at: string | null };
/** One place where an entry runs. The API leaves out its name there, its ports and its checks. */
export type ViewedCopy = Pick<ProjectService, 'id' | 'project_id' | 'catalog_entry' | 'kind' | 'host_id' | 'host_name' | 'host_status' | 'gone_at'> & {
	/** The API lists only what the project's entries run. */
	source: 'owned';
	health: Pick<Health, 'status'>;
	runtime?: ServiceRuntime;
};
export type ViewedRoute = { entry: string; hostname: string; path_prefix: string };
export type ViewedDeploy = { id: string; host_id: string; digest: string | null; outcome: ImageOutcome; started_at: string; finished_at: string | null };

export function parseViewedHost(value: unknown): ViewedHost | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const name = text(value.name, 200);
	if (!id || !isUuid(id) || !name || !isHostStatus(value.status)) return null;
	return { id, name, status: value.status };
}

export function parseViewedEntry(value: unknown): ViewedEntry | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const name = text(value.name, 64);
	const last_deployed_at = optionalText(value.last_deployed_at, 64);
	if (!id || !isUuid(id) || !name || !isCatalogName(name) || last_deployed_at === undefined) return null;
	if (value.kind !== 'program' && value.kind !== 'image') return null;
	if (!Array.isArray(value.my_actions)) return null;
	return { id, name, kind: value.kind, image: text(value.image, 512) || null, logs: value.my_actions.includes('logs'), last_deployed_at };
}

export function parseViewedCopy(value: unknown): ViewedCopy | null {
	if (!isRecord(value) || value.limited !== true || !isRecord(value.health)) return null;
	const id = text(value.id, 36);
	const project_id = text(value.project_id, 36);
	const host_id = text(value.host_id, 36);
	const catalog_entry = text(value.catalog_entry, 64);
	const kind = value.kind === 'container' || value.kind === 'systemd' || value.kind === 'process' ? value.kind : null;
	const host_name = text(value.host_name, 200);
	const gone_at = optionalText(value.gone_at, 64);
	if (!id || !isUuid(id) || !project_id || !isUuid(project_id) || !host_id || !isUuid(host_id)) return null;
	if (!catalog_entry || !kind || !host_name || gone_at === undefined || !isHostStatus(value.host_status)) return null;
	const status = value.health.status === 'up' || value.health.status === 'down' ? value.health.status : 'unknown';
	return { id, project_id, catalog_entry, kind, host_id, host_name, host_status: value.host_status, gone_at, source: 'owned', health: { status } };
}

export function parseViewedRoute(value: unknown): ViewedRoute | null {
	if (!isRecord(value)) return null;
	const entry = text(value.entry, 64);
	const hostname = text(value.hostname, 253);
	const path_prefix = value.path_prefix === '' ? '' : text(value.path_prefix, 1024);
	if (!entry || !hostname || path_prefix == null) return null;
	return { entry, hostname, path_prefix };
}

export function parseViewedDeploy(value: unknown): ViewedDeploy | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const host_id = text(value.host_id, 36);
	const digest = imageDigestOf(value.digest);
	const started_at = timestamp(value.started_at);
	const finished_at = optionalText(value.finished_at, 64);
	if (!id || !isUuid(id) || !host_id || !isUuid(host_id) || digest === undefined || !started_at || finished_at === undefined) return null;
	if (!isImageOutcome(value.outcome)) return null;
	return { id, host_id, digest, outcome: value.outcome, started_at, finished_at };
}

/** The entry as the status reader wants it (`$lib/service-runtime`). */
export function viewedEntryRef(entry: ViewedEntry): ServiceEntryRef {
	return { name: entry.name, kind: entry.kind, my_actions: entry.logs ? ['status', 'logs'] : ['status'], runAs: '', shell: false, secrets: false };
}

/** A container's state from the short status answer; null when it is another shape. */
export function viewedRuntime(value: unknown): ServiceRuntime | null {
	if (!isRecord(value) || value.limited !== true || typeof value.state !== 'string') return null;
	// An unknown word is an unknown state (the function's default).
	return { state: runtimeFromImageState(value.state as Parameters<typeof runtimeFromImageState>[0], 0).state, restarts: null };
}

/** An entry's deployments on these hosts, newest first. Rejects when one cannot be read. */
export async function viewedHistory(fetchFn: typeof fetch, projectId: string, entry: string, hostIds: readonly string[]): Promise<ViewedDeploy[]> {
	const path = `/v1/projects/${encodeURIComponent(projectId)}/catalog/${encodeURIComponent(entry)}/deploys`;
	const lists = await Promise.all(
		hostIds.map(async (hostId) => {
			const answer = await apiCall(fetchFn, `${path}?host_id=${encodeURIComponent(hostId)}`);
			if (!isRecord(answer) || !Array.isArray(answer.items)) throw new Error('unexpected deploy list');
			return answer.items.map(parseViewedDeploy).filter((item) => item !== null);
		})
	);
	return lists.flat().sort((a, b) => b.started_at.localeCompare(a.started_at));
}
