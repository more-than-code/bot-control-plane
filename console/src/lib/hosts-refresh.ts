/**
 * The project and org Hosts tabs re-read their hosts while open, so status, agent version and "Update available"
 * stay as current as the bell. Only the host list is read from the API, never the whole load, so a failed read
 * leaves the page as it was. Kept out of the pages so it is tested with a stub document and timer.
 */
import { apiCall } from './api';
import type { Host } from './api-types';
import { apiList } from './request-api';
import { parseHost } from './shape';
import { browserEvery, type Every } from './live-common';
import type { VisibilityDoc } from './visibility';

/** How often an open, visible Hosts tab re-reads its hosts. */
export const HOSTS_REFRESH_MS = 30_000;

/**
 * Calls `refresh` every `ms` while the document is not hidden. Hidden stops the timer; visible again refreshes at
 * once and restarts it. One refresh at a time: a tick while one is pending is skipped. A refresh that throws or
 * rejects is ignored. The returned stop ends it for good.
 */
export function startHostsRefresh({
	doc,
	refresh,
	every = browserEvery,
	ms = HOSTS_REFRESH_MS
}: {
	doc: VisibilityDoc;
	refresh: () => unknown;
	every?: Every;
	ms?: number;
}): () => void {
	let stopTimer: (() => void) | undefined;
	let stopped = false;
	let inFlight = false;
	const run = () => {
		if (stopped || inFlight) return;
		inFlight = true;
		let pending: Promise<unknown>;
		try {
			pending = Promise.resolve(refresh());
		} catch {
			// A failed refresh leaves the timer running.
			pending = Promise.resolve();
		}
		pending
			.catch(() => {})
			.finally(() => {
				inFlight = false;
			});
	};
	const pause = () => {
		stopTimer?.();
		stopTimer = undefined;
	};
	const resume = () => {
		pause();
		stopTimer = every(run, ms);
	};
	const onVisibility = () => {
		if (stopped) return;
		if (doc.visibilityState === 'hidden') {
			pause();
			return;
		}
		run();
		resume();
	};
	if (doc.visibilityState !== 'hidden') resume();
	doc.addEventListener('visibilitychange', onVisibility);
	return () => {
		stopped = true;
		pause();
		doc.removeEventListener('visibilitychange', onVisibility);
	};
}

/**
 * One host list from the API on the page's own origin (`/v1/projects/{id}/hosts` or `/v1/orgs/{id}/hosts`, the list
 * the page load reads), parsed the same way. Throws on any failure, a signed-out answer included: a background
 * read never navigates.
 */
export async function readHosts(fetchFn: typeof fetch, path: string): Promise<Host[]> {
	const api = (target: string, init?: RequestInit, timeoutMs?: number) => apiCall(fetchFn, target, { timeoutMs, signal: init?.signal ?? undefined });
	const list = await apiList({ locals: { api } as unknown as App.Locals }, path, parseHost);
	return list.items;
}
