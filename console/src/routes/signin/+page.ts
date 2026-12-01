import { redirect } from '@sveltejs/kit';
import { safeNext } from '$lib/safe-next';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent, url }) => {
	const next = safeNext(url.searchParams.get('next'));
	// Already signed in: go where the sign-in would have led. Another account goes through Sign out.
	if ((await parent()).user) redirect(303, next);
	return { next };
};
