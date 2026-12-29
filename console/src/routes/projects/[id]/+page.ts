import { browserEvent } from '$lib/browser-event';
import { DEMO_DATA } from '$lib/demo';
import { load as projectLoad } from '$lib/project-page';
import type { PageLoad } from './$types';

// Ported to the browser (spec-console-embedded §9 PR 4, §12 A7): the shared load calls /v1 through $lib/api.
export const load: PageLoad = async ({ fetch, params, parent, url, depends }) => {
	const layout = await parent();
	if (layout.demo) depends(DEMO_DATA);
	return projectLoad(browserEvent({ url, params, data: layout, fetch, depends }));
};
