import { error } from '@sveltejs/kit';
import { sectionOf } from '$lib/owner-settings';
import type { PageLoad } from './$types';

// One section of Server settings (api-v1 v1.142). The layout's load says whose it is.
export const load: PageLoad = async ({ params, parent }) => {
	await parent();
	const section = sectionOf(params.section);
	if (!section) error(404, 'Not Found');
	return { section };
};
