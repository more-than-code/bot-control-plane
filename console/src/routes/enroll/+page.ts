import { browserEvent } from '$lib/browser-event';
import { load as enrollLoad } from '$lib/enroll-page';
import type { PageLoad } from './$types';

// api-v1 v1.70: approve a host's enrol request, in the browser like /device.
export const load: PageLoad = async ({ fetch, params, parent, url, depends, setHeaders }) => {
	const layout = await parent();
	depends('enroll:request');
	return enrollLoad(browserEvent({ url, params, data: layout, fetch, depends, setHeaders }));
};
