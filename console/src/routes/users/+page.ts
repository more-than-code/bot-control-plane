import { error, redirect } from '@sveltejs/kit';
import { ApiError, apiCall, failureMessage, redirectIfSignedOut } from '$lib/api';
import { signinLocation } from '$lib/safe-next';
import { parseUserListing, type UserListing } from '$lib/shape';
import type { PageLoad } from './$types';

// Users (api-v1 v1.98, docs/spec-users-page.md): everyone with an account, for the server's owner. The API answers
// anyone else 404, and the page is then the same "not found" as an address that does not exist.
export const load: PageLoad = async ({ fetch, parent, url }) => {
	const layout = await parent();
	if (!layout.user) redirect(303, signinLocation(url));
	try {
		const list = parseUserListing(await apiCall(fetch, '/v1/users'));
		return { list, message: (list ? null : 'The API returned an unexpected response.') as string | null };
	} catch (err) {
		redirectIfSignedOut(err, url);
		if (err instanceof ApiError && err.status === 404) error(404, 'Not Found');
		return { list: null as UserListing | null, message: failureMessage(err) as string | null };
	}
};
