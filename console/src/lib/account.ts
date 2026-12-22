import { redirect } from '@sveltejs/kit';
import { csrfFetch } from '@more-than-code/product-kit-web';
import { postAccount } from '@more-than-code/product-kit-web/sign-in';
import { apiCall, CSRF_HEADER } from './api';
import { safeNext } from './safe-next';
import { isRecord } from './shape';
import { isHttpsUrl } from './validate';

/**
 * The calls of the signed-out account pages (`/signin`, `/signup`, `/verify`, `/forgot`, `/reset`), whose cards are
 * the kit's (docs/spec-email-sign-in.md). They go through the kit's `postAccount`, not `apiCall`: on these routes a
 * 401 is a wrong password or a used link, not an ended session. A refusal rejects, and the card words it.
 */
function post<T>(path: string, body: object): Promise<T> {
	return postAccount<T>(path, body, csrfFetch(CSRF_HEADER));
}

export type Methods = { google: boolean; email: boolean };

/** `GET /auth/methods`: what the server has on, or null when it does not answer. */
async function readMethods(fetchFn: typeof fetch): Promise<Methods | null> {
	try {
		const payload = await apiCall(fetchFn, '/auth/methods');
		return isRecord(payload) ? { google: payload.google === true, email: payload.email === true } : null;
	} catch {
		return null;
	}
}

type AccountLoad = { parent: () => Promise<{ user: unknown }>; url: URL; fetch: typeof fetch };

/** The load of `/signin`, `/signup` and `/forgot`. Already signed in: go where the sign-in would have led. */
export async function loadAccountPage({ parent, url, fetch }: AccountLoad): Promise<{ next: string; methods: Methods | null }> {
	const next = safeNext(url.searchParams.get('next'));
	if ((await parent()).user) redirect(303, next);
	return { next, methods: await readMethods(fetch) };
}

/** The same for a page that is for email accounts only: with those off it goes to sign-in. */
export async function loadEmailPage(event: AccountLoad): Promise<{ next: string }> {
	const { next, methods } = await loadAccountPage(event);
	if (methods && !methods.email) redirect(303, withNext('/signin', next));
	return { next };
}

/** A link between the account pages that keeps where the person was going. */
export function withNext(path: '/signin' | '/signup' | '/forgot', next: string): string {
	return next === safeNext(null) ? path : `${path}?next=${encodeURIComponent(next)}`;
}

/** Starts Google sign-in. The API sets `bot_oauth`; the address to go on to, which must be https. */
export async function googleLocation(next: string): Promise<string> {
	const answer = await post<unknown>('/auth/signin', { next: safeNext(next) });
	if (!isRecord(answer) || !isHttpsUrl(answer.authorize_url)) throw new Error('no authorize URL');
	return new URL(answer.authorize_url).href;
}

function answeredNext(answer: unknown): string {
	return safeNext(isRecord(answer) && typeof answer.next === 'string' ? answer.next : null);
}

/** Signs in and answers the page to go to. */
export async function signIn(values: { email: string; password: string }, next: string): Promise<string> {
	return answeredNext(await post('/auth/signin/password', { ...values, next }));
}

/** Uses up a sign-up link: sets the password, signs in and answers the page to go to. */
export async function verify(values: { token: string; password: string }): Promise<string> {
	return answeredNext(await post('/auth/verify', values));
}

export const register = (values: { name: string; email: string }) => post('/auth/register', values);
export const resendVerification = (email: string) => post('/auth/verify/resend', { email });
export const inspectVerification = (token: string) => post<{ email: string }>('/auth/verify/inspect', { token });
export const forgotPassword = (email: string) => post('/auth/forgot', { email });
export const inspectReset = (token: string) => post<{ email: string }>('/auth/reset/inspect', { token });
export const resetPassword = (values: { token: string; password: string }) => post('/auth/reset', values);
