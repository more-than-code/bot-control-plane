import { browserEvent } from '$lib/browser-event';
import { load as moveLoad } from '$lib/move-request-page';
import type { PageLoad } from './$types';

// Runs in the browser (spec-console-embedded §12 A7): the shared load calls /v1 through $lib/api.
export const load: PageLoad = async ({ fetch, params, parent, url, depends, setHeaders }) => {
	const layout = await parent();
	return moveLoad(browserEvent({ url, params, data: layout, fetch, depends, setHeaders }));
};
