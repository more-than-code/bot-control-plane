import { error, redirect } from '@sveltejs/kit';
import { failureMessage, redirectIfSignedOut } from '$lib/api';
import { loadConnection, type FeedbackConnection } from '$lib/feedback-connection';
import { signinLocation } from '$lib/safe-next';
import type { PageLoad } from './$types';

// Feedback connection (api-v1 v1.115, docs/spec-support-agent.md), for the server's owner. Anyone else gets the page of
// an address that does not exist. Defect Drainer sends the browser back here with `?result=`.
export const load: PageLoad = async ({ fetch, parent, url, depends }) => {
	depends('app:feedback-connection');
	const { user, owner } = await parent();
	if (!user) redirect(303, signinLocation(url));
	if (!owner) error(404, 'Not Found');
	const result = url.searchParams.get('result');
	try {
		return { connection: await loadConnection(fetch), message: null as string | null, result };
	} catch (err) {
		redirectIfSignedOut(err, url);
		return { connection: null as FeedbackConnection | null, message: failureMessage(err) as string | null, result };
	}
};
