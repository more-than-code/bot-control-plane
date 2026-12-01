import { browserEvent } from '$lib/browser-event';
import { load as hostLoad } from '$lib/host-page';
import type { PageLoad } from './$types';

// Ported to the browser (spec-console-embedded §9 PR 5, §12 A7): the shared load calls /v1 through $lib/api.
export const load: PageLoad = async ({ fetch, params, parent, url, depends }) => {
	const layout = await parent();
	return hostLoad(browserEvent({ url, params, data: layout, fetch, depends }));
};
