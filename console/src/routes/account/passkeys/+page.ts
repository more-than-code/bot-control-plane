import { redirect } from '@sveltejs/kit';
import { failureMessage, redirectIfSignedOut } from '$lib/api';
import { loadPasskeys, type PasskeyStatus } from '$lib/passkey';
import { signinLocation } from '$lib/safe-next';
import type { PageLoad } from './$types';

// Account, Passkeys (api-v1 v1.81, spec-secret-reveal "Console"). Writes run from the page: a passkey prompt must
// start inside the tap, so they are not client actions.
export const load: PageLoad = async ({ fetch, parent, url, depends }) => {
	depends('app:passkeys');
	const layout = await parent();
	if (!layout.user) redirect(303, signinLocation(url));
	try {
		return { status: (await loadPasskeys(fetch)) as PasskeyStatus | null, message: null as string | null };
	} catch (err) {
		redirectIfSignedOut(err, url);
		return { status: null as PasskeyStatus | null, message: failureMessage(err) as string | null };
	}
};
