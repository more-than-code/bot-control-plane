import { browserEvent } from '$lib/browser-event';
import { load as storageLoad } from '$lib/storage-link-page';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, params, parent, url, depends, setHeaders }) => {
	const layout = await parent();
	return storageLoad(browserEvent({ url, params, data: layout, fetch, depends, setHeaders }));
};
