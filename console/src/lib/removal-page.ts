import { fail, type Action, type RequestEvent } from '@sveltejs/kit';
import { ApiError, apiFetch, loadFailure } from '$lib/request-api';
import { t } from '$lib/i18n';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { requestRefusal } from '$lib/request-refusal';
import { isRemovalRequestId, parseRemovalRequest, REMOVAL_TEXT, removalView, type RemovalRequest, type RemovalView } from '$lib/removal-request';

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

/**
 * The removal page (api-v1 v1.101). Signed out, the hook sends the browser to sign-in and back here. The API answers
 * only the person who asked, in a console session, while they are owner or admin of the organization, and checks every
 * host again at Approve.
 */

function requestPath(id: string): string {
	return `/v1/removal-requests/${encodeURIComponent(id)}`;
}

type Loaded = { view: RemovalView; request: RemovalRequest | null; message: string | null };

async function loadRequest(event: RequestEvent, id: string): Promise<Loaded> {
	if (!isRemovalRequestId(id)) return { view: 'invalid', request: null, message: null };
	try {
		const request = parseRemovalRequest(await apiFetch(event, `${requestPath(id)}/page`));
		if (!request) return { view: 'error', request: null, message: UNEXPECTED };
		return { view: removalView(request.state), request, message: null };
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', request: null, message: null };
		return { view: 'error', request: null, message: loadFailure(err).message };
	}
}

/** Page code run in the browser (spec-console-embedded §12 A7): `routes/remove/[id]/+page.ts` runs this load in the browser. */
export const load = async (event: RequestEvent) => {
	requireUser(event);
	return present(event, await loadRequest(event, event.params.id ?? ''));
};

const invalid = () => fail(400, { message: t(REMOVAL_TEXT.invalid), stale: true, stepUp: false });

export const actions: Record<string, Action> = {
	/** Approve: remove the ticked hosts now, as the signed-in person. The page then shows each host's result. */
	approve: async (event: RequestEvent) => {
		requireUser(event);
		const id = event.params.id ?? '';
		if (!isRemovalRequestId(id)) return invalid();
		const items = [...new Set((await event.request.formData()).getAll('item').filter((v): v is string => typeof v === 'string'))];
		try {
			await apiFetch(event, `${requestPath(id)}/approve`, { method: 'POST', body: JSON.stringify({ items }) });
			return { approved: true as const };
		} catch (err) {
			return requestRefusal(err, REMOVAL_TEXT.missing);
		}
	},

	/** Decline. Its form is empty. */
	decline: async (event: RequestEvent) => {
		requireUser(event);
		const id = event.params.id ?? '';
		if (!isRemovalRequestId(id)) return invalid();
		try {
			await apiFetch(event, `${requestPath(id)}/decline`, { method: 'POST', body: '{}' });
			return { declined: true as const };
		} catch (err) {
			return requestRefusal(err, REMOVAL_TEXT.missing);
		}
	}
};
