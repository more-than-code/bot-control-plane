import { browserEvent } from '$lib/browser-event';
import { loadLogLimitLink } from '$lib/save-link-page';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, params, parent, url, depends, setHeaders }) => {
	const layout = await parent();
	return loadLogLimitLink(browserEvent({ url, params, data: layout, fetch, depends, setHeaders }));
};
