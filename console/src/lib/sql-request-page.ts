import type { RequestEvent } from '@sveltejs/kit';
import { present } from '$lib/redact';
import { ApiError, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { isRequestId } from '$lib/request-shape';
import { parseSqlRequest, type SqlRequest, type SqlRequestView } from '$lib/sql-request';

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

export function sqlRequestPath(id: string): string {
	return `/v1/sql-requests/${encodeURIComponent(id)}`;
}

type Loaded = { view: SqlRequestView; request: SqlRequest | null; message: string | null };

async function loadRequest(event: RequestEvent, id: string): Promise<Loaded> {
	if (!isRequestId(id)) return { view: 'invalid', request: null, message: null };
	try {
		const request = parseSqlRequest(await apiFetch(event, `${sqlRequestPath(id)}/page`));
		if (!request) return { view: 'error', request: null, message: UNEXPECTED };
		return { view: request.state === 'pending' ? 'form' : request.state, request, message: null };
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', request: null, message: null };
		return { view: 'error', request: null, message: loadFailure(err).message };
	}
}

/**
 * The page's load (`/sql/[id]`). The API answers only the person whose agent asked, in a console session. Its buttons
 * call the API from the page, because the answer to the passkey prompt goes with Allow.
 */
export const load = async (event: RequestEvent) => {
	requireUser(event);
	return present(event, await loadRequest(event, event.params.id ?? ''));
};
