/**
 * The one-time import of the retired What's new cookie (spec-header-org-project-bell §4 B), run by the Node root
 * layout. The bell reads and marks `/v1` itself ($lib/notifications-bell, spec-console-embedded §9 PR 6b).
 */
import type { RequestEvent } from '@sveltejs/kit';
import { compareVersions, SEEN_VERSION_COOKIE } from '../changelog';
import { apiFetch } from './api';

export async function markRead(
	event: RequestEvent,
	body: { keys: string[] } | { all: true },
	timeoutMs?: number
): Promise<void> {
	await apiFetch(event, '/v1/me/notifications/read', { method: 'POST', body: JSON.stringify(body) }, timeoutMs);
}

/** The API shows at most this many release items (api-v1 v1.37 item 1). */
const MAX_RELEASE_ITEMS = 5;
/** The one-time import must not slow every page while the API is failing. */
export const IMPORT_TIMEOUT_MS = 2_000;

/**
 * The retired What's new cookie, imported once: every release item (the newest five releases) whose version is at or
 * below the seen version is marked read, so an upgrade does not resurface releases the user had already seen. The
 * cookie goes once the API has the marks (or when it names no such release or does not parse); a failed or slow
 * write (2 s) keeps it for the next page load. `versions` is the changelog, newest first.
 */
export async function importSeenVersion(event: RequestEvent, versions: readonly string[]): Promise<void> {
	const seen = event.cookies.get(SEEN_VERSION_COOKIE);
	if (seen === undefined) return;
	const keys = versions
		.slice(0, MAX_RELEASE_ITEMS)
		.filter((version) => {
			const order = compareVersions(version, seen);
			return order != null && order <= 0;
		})
		.map((version) => `release:${version}`);
	if (keys.length > 0) {
		try {
			await markRead(event, { keys }, IMPORT_TIMEOUT_MS);
		} catch {
			return;
		}
	}
	event.cookies.delete(SEEN_VERSION_COOKIE, { path: '/' });
}
