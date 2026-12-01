import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

/** `/` is the projects list. */
export const load: PageLoad = () => {
	redirect(303, '/projects');
};
