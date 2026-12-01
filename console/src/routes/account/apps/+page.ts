import { redirect } from '@sveltejs/kit';
import { apiCall, failureMessage, redirectIfSignedOut } from '$lib/api';
import type { Grant } from '$lib/api-types';
import { signinLocation } from '$lib/safe-next';
import { parseGrants } from '$lib/shape';
import type { PageLoad } from './$types';

const UNEXPECTED = 'The API returned an unexpected response.';

// Ported to the browser (spec-console-embedded §9 PR 3): actions are $lib/actions/account-apps.
export const load: PageLoad = async ({ fetch, parent, url }) => {
	const layout = await parent();
	if (!layout.user) redirect(303, signinLocation(url));
	try {
		const grants = parseGrants(await apiCall(fetch, '/v1/me/grants'));
		if (!grants) return { grants: [] as Grant[], message: UNEXPECTED as string | null };
		return { grants, message: null as string | null };
	} catch (err) {
		redirectIfSignedOut(err, url);
		return { grants: [] as Grant[], message: failureMessage(err) as string | null };
	}
};
