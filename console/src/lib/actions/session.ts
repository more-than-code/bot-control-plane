import { apiCall } from '$lib/api';
import { redirectTo, type ClientAction } from '$lib/action-result';
import { forgetTab } from '$lib/switch-account';

/**
 * Sign-out in the browser, through the API's browser route on the console host (spec-console-embedded §4.2): the
 * session is an HttpOnly cookie, so no token reaches this code. Sign-in is `$lib/account`.
 */

/** `POST /auth/signout`: the API ends the session and clears the cookie. A failure still leaves for sign-in. */
export async function endSession(fetchFn: typeof fetch): Promise<void> {
	try {
		await apiCall(fetchFn, '/auth/signout', { method: 'POST' });
	} catch {
		// Nothing to show: the next page load reads /v1/me and finds out.
	}
}

const pageFetch: typeof fetch = (input, init) => fetch(input, init);

export const signoutActions: Record<string, ClientAction> = {
	default: async () => {
		await endSession(pageFetch);
		forgetTab();
		return redirectTo('/signin');
	}
};
