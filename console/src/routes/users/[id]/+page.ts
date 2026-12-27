import { error, redirect } from '@sveltejs/kit';
import { ApiError, apiCall, failureMessage, redirectIfSignedOut } from '$lib/api';
import { signinLocation } from '$lib/safe-next';
import { parseUserActivity, type UserActivity } from '$lib/shape';
import { isUuid } from '$lib/validate';
import type { PageLoad } from './$types';

// What one user did (api-v1 v1.113, docs/spec-user-activity.md), for the server's owner. For anyone else, and for an
// id that is no account, the API answers 404 and the page is the ordinary "not found".
export const load: PageLoad = async ({ fetch, parent, params, url }) => {
	const layout = await parent();
	if (!layout.user) redirect(303, signinLocation(url));
	if (!isUuid(params.id)) error(404, 'Not Found');
	try {
		const activity = parseUserActivity(await apiCall(fetch, `/v1/users/${params.id}/activity`));
		return { activity, message: (activity ? null : 'The API returned an unexpected response.') as string | null };
	} catch (err) {
		redirectIfSignedOut(err, url);
		if (err instanceof ApiError && err.status === 404) error(404, 'Not Found');
		return { activity: null as UserActivity | null, message: failureMessage(err) as string | null };
	}
};
