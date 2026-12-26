import type { RequestEvent } from '@sveltejs/kit';
import { ApiError, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { isUnlockId, parseUnlockRequest, unlockView, type UnlockRequest, type UnlockView } from '$lib/unlock-request';

/**
 * The unlock page (api-v1 v1.103). The API answers only the person whose agent asked, in a console session, and only
 * through the link: the request is in no list. Its two buttons call the API from the page, because the answer to the
 * passkey prompt goes with Approve.
 */

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

export function unlockPath(id: string): string {
	return `/v1/unlock-requests/${encodeURIComponent(id)}`;
}

type Loaded = { view: UnlockView; request: UnlockRequest | null; message: string | null };

async function loadRequest(event: RequestEvent, id: string): Promise<Loaded> {
	if (!isUnlockId(id)) return { view: 'invalid', request: null, message: null };
	try {
		const request = parseUnlockRequest(await apiFetch(event, `${unlockPath(id)}/page`));
		if (!request) return { view: 'error', request: null, message: UNEXPECTED };
		return { view: unlockView(request), request, message: null };
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', request: null, message: null };
		return { view: 'error', request: null, message: loadFailure(err).message };
	}
}

/** `routes/unlock/[id]/+page.ts` runs this load in the browser. */
export const load = async (event: RequestEvent) => {
	requireUser(event);
	return present(event, await loadRequest(event, event.params.id ?? ''));
};
