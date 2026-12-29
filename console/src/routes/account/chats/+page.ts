import { redirect } from '@sveltejs/kit';
import { HELP_PAGE } from '$lib/help';
import { signinLocation } from '$lib/safe-next';
import type { PageLoad } from './$types';

// My chats (docs/spec-header-icons.md). Somebody without an assistant has none, and gets Help and feedback.
export const load: PageLoad = async ({ parent, url }) => {
	const { user, assistant } = await parent();
	if (!user) redirect(303, signinLocation(url));
	if (!assistant) redirect(307, HELP_PAGE);
};
