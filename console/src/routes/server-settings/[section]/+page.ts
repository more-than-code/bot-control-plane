import { redirect } from '@sveltejs/kit';
import { movedSection, sectionOf } from '$lib/owner-settings';
import type { PageLoad } from './$types';

// The limits of one part of the server (api-v1 v1.142). The parts without limits are tables of the page `file`.
export const load: PageLoad = async ({ params, parent }) => {
	await parent();
	const section = sectionOf(params.section);
	if (!section) redirect(307, movedSection(params.section));
	return { section };
};
