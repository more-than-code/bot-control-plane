import { redirect } from '@sveltejs/kit';
import { loadSignInMethods, readMethods, refusalOf } from '$lib/account';
import { failureMessage, redirectIfSignedOut } from '$lib/api';
import { loadPasskeys } from '$lib/passkey';
import { signinLocation } from '$lib/safe-next';
import type { PageLoad } from './$types';

// Account, Sign-in methods (api-v1 v1.97, docs/spec-github-sign-in.md). The bell and the notice emails link here, and
// adding a provider comes back here, with `?error=<code>` when it was refused.
export const load: PageLoad = async ({ fetch, parent, url, depends }) => {
	depends('app:sign-in-methods');
	const { user } = await parent();
	if (!user) redirect(303, signinLocation(url));
	const refusal = refusalOf(url);
	try {
		const [methods, offered, { passkeys }] = await Promise.all([loadSignInMethods(fetch), readMethods(fetch), loadPasskeys(fetch)]);
		return { methods, offered, passkey: passkeys.length > 0, refusal, message: null };
	} catch (err) {
		redirectIfSignedOut(err, url);
		return { methods: null, offered: null, passkey: false, refusal, message: failureMessage(err) };
	}
};
