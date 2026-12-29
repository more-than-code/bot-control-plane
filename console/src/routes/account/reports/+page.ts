import { redirect } from '@sveltejs/kit';
import { HELP_PAGE } from '$lib/help';
import { signinLocation } from '$lib/safe-next';
import type { PageLoad } from './$types';

// My reports (docs/spec-report-additions.md, "The page"). Where the server takes no reports, Help and feedback says where to write.
export const load: PageLoad = async ({ parent, url }) => {
	const { user, reports } = await parent();
	if (!user) redirect(303, signinLocation(url));
	if (!reports) redirect(307, HELP_PAGE);
};
