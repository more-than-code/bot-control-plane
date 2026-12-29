import type { RequestEvent } from '@sveltejs/kit';
import { present } from '$lib/redact';
import { ApiError, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { isRequestId, UUID } from '$lib/request-shape';
import { parseSessionPage, type SessionPage } from '$lib/ssh-access';

export function hostSessionPath(id: string): string {
	return `/v1/host-sessions/${encodeURIComponent(id)}`;
}

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

type Loaded = { view: 'ok' | 'missing' | 'invalid' | 'error'; session: SessionPage | null; message: string | null };

async function loadSession(event: RequestEvent, id: string): Promise<Loaded> {
	// The agent's link holds the request's id; the approval page comes back with the session's own.
	if (!isRequestId(id) && !UUID.test(id)) return { view: 'invalid', session: null, message: null };
	try {
		const session = parseSessionPage(await apiFetch(event, `${hostSessionPath(id)}/page`));
		return session ? { view: 'ok', session, message: null } : { view: 'error', session: null, message: UNEXPECTED };
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', session: null, message: null };
		return { view: 'error', session: null, message: loadFailure(err).message };
	}
}

/** The load of `/host-session/[id]`. The API answers only the person whose agent asked, in a console session. */
export const load = async (event: RequestEvent) => {
	requireUser(event);
	return present(event, await loadSession(event, event.params.id ?? ''));
};
