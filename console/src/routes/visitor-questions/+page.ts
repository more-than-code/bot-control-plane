import { error, redirect } from '@sveltejs/kit';
import { failureMessage, redirectIfSignedOut } from '$lib/api';
import { signinLocation } from '$lib/safe-next';
import { loadKey, loadSummaries, searchChats } from '$lib/visitor-questions';
import type { PageLoad } from './$types';

// Visitor questions (api-v1 v1.133, docs/spec-visitor-questions.md), for the server's owner. Anyone else gets the page of
// an address that does not exist.
export const load: PageLoad = async ({ fetch, parent, url, depends }) => {
	depends('app:visitor-questions');
	const { user, owner } = await parent();
	if (!user) redirect(303, signinLocation(url));
	if (!owner) error(404, 'Not Found');
	try {
		const [key, summaries, first] = await Promise.all([
			loadKey(fetch),
			loadSummaries(fetch),
			searchChats(fetch, { chat: '', day: '', words: '' })
		]);
		return { kept: { key, summaries, first }, message: null as string | null };
	} catch (err) {
		redirectIfSignedOut(err, url);
		return { kept: null, message: failureMessage(err) as string | null };
	}
};
