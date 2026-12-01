import { type RequestEvent, type Action } from '@sveltejs/kit';
import { apiFetch, loadFailure } from '$lib/request-api';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { OPEN_REQUEST_TEXT, parseOpenRequests, type OpenRequest } from '$lib/open-requests';

/** The load's event: in the browser `$lib/browser-event`, on the Node console SvelteKit's (spec §12 A7). */
type LoadEvent = RequestEvent & { depends(...deps: `${string}:${string}`[]): void };

/**
 * Open requests (api-v1 v1.33 item 8): the signed-in user's pending value, file and connect requests, each linking to
 * its fill page by handle. Names only: no reason, value or URL comes from the API.
 */
/** Shared by the browser and the Node console (spec-console-embedded §12 A7): `routes/requests/+page.ts` runs this load in the browser. */
export const load = async (event: LoadEvent) => {
	requireUser(event);
	try {
		const items = parseOpenRequests(await apiFetch(event, '/v1/me/requests'));
		if (!items) return present(event, { requests: [] as OpenRequest[], message: OPEN_REQUEST_TEXT.unexpected as string | null });
		return present(event, { requests: items, message: null as string | null });
	} catch (err) {
		return present(event, { requests: [] as OpenRequest[], message: loadFailure(err).message as string | null });
	}
};
