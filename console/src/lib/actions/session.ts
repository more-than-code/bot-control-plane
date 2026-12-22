import { apiCall, failureMessage, failureStatus } from '$lib/api';
import { failure, redirectTo, type ClientAction } from '$lib/action-result';
import { t } from '$lib/i18n';
import { safeNext } from '$lib/safe-next';
import { isRecord } from '$lib/shape';
import { isHttpsUrl } from '$lib/validate';

/**
 * Sign-in and sign-out in the browser, through the API's browser routes on the console host (spec-console-embedded
 * §4.2): the API keeps Google's state and the session in HttpOnly cookies, so no token reaches this code.
 */

/** `POST /auth/signin {next}`: the API sets `bot_oauth` and answers Google's authorize URL, which must be https. */
export async function startSignIn(fetchFn: typeof fetch, next: string): Promise<{ location: string } | { status: number; message: string }> {
	try {
		const payload = await apiCall(fetchFn, '/auth/signin', { method: 'POST', body: { next } });
		if (!isRecord(payload) || !isHttpsUrl(payload.authorize_url)) return { status: 502, message: t('auth_not_started') };
		return { location: new URL(payload.authorize_url).href };
	} catch (err) {
		return { status: failureStatus(err), message: failureMessage(err) };
	}
}

/** `POST /auth/signout`: the API ends the session and clears the cookie. A failure still leaves for sign-in. */
export async function endSession(fetchFn: typeof fetch): Promise<void> {
	try {
		await apiCall(fetchFn, '/auth/signout', { method: 'POST' });
	} catch {
		// Nothing to show: the next page load reads /v1/me and finds out.
	}
}

const pageFetch: typeof fetch = (input, init) => fetch(input, init);

export const signinActions: Record<string, ClientAction> = {
	default: async ({ formData, url }) => {
		const raw = formData.get('next');
		const next = safeNext(typeof raw === 'string' && raw ? raw : url.searchParams.get('next'));
		const started = await startSignIn(pageFetch, next);
		if ('location' in started) return redirectTo(started.location);
		return failure(started.status, { message: started.message, next });
	}
};

export const signoutActions: Record<string, ClientAction> = {
	default: async () => {
		await endSession(pageFetch);
		return redirectTo('/signin');
	}
};
