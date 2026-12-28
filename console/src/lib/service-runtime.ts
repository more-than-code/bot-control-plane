import type { RequestEvent } from '@sveltejs/kit';
import type { ProjectService, ServiceRuntime } from '$lib/api-types';
import { STATUS_READ_LIMIT } from '$lib/catalog-copies';
import { present } from '$lib/redact';
import { apiFetch } from '$lib/request-api';
import {
	needsContainerStatus,
	runtimeFromImageStatus,
	runtimeFromRow,
	statusReader,
	UNKNOWN_RUNTIME,
	type ServiceEntryRef
} from '$lib/service-actions';
import { parseImageStatus } from '$lib/shape';
import { viewedRuntime } from '$lib/viewed-project';

/** A status read that takes longer leaves the copy's state unknown. */
const STATUS_TIMEOUT_MS = 8_000;
/** At most this many status reads at once per page load. */
const STATUS_CONCURRENCY = 4;

type RuntimeRow = Pick<ProjectService, 'id' | 'source' | 'kind' | 'gone_at' | 'catalog_entry' | 'project_id' | 'host_id' | 'host_status'> & {
	runtime?: ServiceRuntime;
};

/**
 * Each copy of an entry the caller has a grant on (`entryOf` answers it) gets its state. Programs are known from
 * the row. The services list does not say whether a container is running, so each owned container on an online
 * host is read with catalog status (not audited): once per (project, entry, host), at most four at a time, and
 * streamed so the page does not wait for slow hosts. Past `STATUS_READ_LIMIT` copies a container is not read and
 * its state is unknown.
 */
export function withRuntime<Row extends RuntimeRow>(
	event: RequestEvent,
	services: readonly Row[],
	entryOf: (row: Row) => ServiceEntryRef | null
): { rows: Row[]; states: Promise<Record<string, ServiceRuntime>>; capped: boolean } {
	const read = statusReader((projectId, entry, hostId) => containerRuntime(event, projectId, entry, hostId), STATUS_CONCURRENCY);
	const pending: Array<Promise<[string, ServiceRuntime]>> = [];
	let reads = 0;
	let capped = false;
	const rows = services.map((row) => {
		const entry = entryOf(row);
		if (entry == null || row.project_id == null) return row;
		if (!needsContainerStatus(row, entry)) return { ...row, runtime: runtimeFromRow(row) };
		if (reads >= STATUS_READ_LIMIT) {
			capped = true;
			return { ...row, runtime: UNKNOWN_RUNTIME };
		}
		reads += 1;
		pending.push(read(row.project_id, entry.name, row.host_id).then((runtime) => [row.id, runtime]));
		return row;
	});
	return { rows, states: Promise.all(pending).then((pairs) => present(event, Object.fromEntries(pairs))), capped };
}

/** Never rejects: it runs after the page is sent, where a redirect can no longer happen. */
async function containerRuntime(event: RequestEvent, projectId: string, entry: string, hostId: string): Promise<ServiceRuntime> {
	// A read still queued when the browser has gone away is not sent.
	if (event.request.signal?.aborted) return UNKNOWN_RUNTIME;
	try {
		const payload = await apiFetch(
			event,
			`/v1/projects/${projectId}/catalog/${entry}/status`,
			{ method: 'POST', body: JSON.stringify({ host_id: hostId }) },
			STATUS_TIMEOUT_MS
		);
		const status = parseImageStatus(payload);
		if (status) return runtimeFromImageStatus(status);
		// Someone who only views the project gets the state alone (api-v1 v1.126).
		return viewedRuntime(payload) ?? UNKNOWN_RUNTIME;
	} catch {
		return UNKNOWN_RUNTIME;
	}
}
