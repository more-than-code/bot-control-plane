import { browserEvent } from '$lib/browser-event';
import { load as deviceLoad } from '$lib/device-page';
import type { PageLoad } from './$types';

// Ported to the browser (spec-console-embedded §9 PR 6, §12 A7): the shared load calls /v1 through $lib/api.
export const load: PageLoad = async ({ fetch, params, parent, url, depends, setHeaders }) => {
	const layout = await parent();
	return deviceLoad(browserEvent({ url, params, data: layout, fetch, depends, setHeaders }));
};
