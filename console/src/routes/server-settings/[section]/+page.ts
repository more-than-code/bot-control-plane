import { redirect } from '@sveltejs/kit';
import { sectionOf } from '$lib/owner-settings';
import type { PageLoad } from './$types';

// The limits of one part of the server (api-v1 v1.142). The rest of the settings is on the main page.
export const load: PageLoad = async ({ params, parent }) => {
	await parent();
	const section = sectionOf(params.section);
	if (!section) redirect(307, '/server-settings');
	return { section };
};
