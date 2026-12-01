import { isRedirect } from '@sveltejs/kit';
import { browserEvent } from '$lib/browser-event';
import { githubCallback } from '$lib/github-callback-page';
import type { PageLoad } from './$types';

// The return target is in this tab's storage ($lib/github-return), so the page runs only in the browser
// (spec-console-embedded §12 A2).
export const ssr = false;

export const load: PageLoad = async ({ fetch, params, parent, url }) => {
	const layout = await parent();
	try {
		return await githubCallback(browserEvent({ url, params, data: layout, fetch }));
	} catch (err) {
		// The next page loads as a document, as after the old server route's 303: it starts the app afresh, so the
		// project page can drop `?github=` from the address once its router is up.
		if (isRedirect(err) && typeof location !== 'undefined') {
			location.replace(err.location);
			return new Promise<never>(() => {});
		}
		throw err;
	}
};
