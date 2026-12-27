import { redirect } from '@sveltejs/kit';
import { csrfFetch } from '@more-than-code/product-kit-web';
import { AccountRefusal, postAccount } from '@more-than-code/product-kit-web/sign-in';
import type { SignInMethodsCard } from '@more-than-code/product-kit-web/sign-in-methods';
import type { ComponentProps } from 'svelte';
import { ApiError, apiCall, CSRF_HEADER } from './api';
import { i18n } from './i18n';
import type { CredentialJson } from './passkey';
import { safeNext } from './safe-next';
import { isRecord } from './shape';
import { isHttpsUrl } from './validate';

type AccountMethods = ComponentProps<typeof SignInMethodsCard>['methods'];

const SIGN_IN_METHODS_PATH = '/v1/me/sign-in-methods';
/** The kit's name for the second address among the ways to sign in (api-v1 v1.112). */
export const EMAIL_METHOD = 'email';
/** The page that lists them, where a provider refused with `sign_in_first` can be added. */
export const SIGN_IN_METHODS_PAGE = '/account/sign-in';

/**
 * The calls of the signed-out account pages (`/signin`, `/signup`, `/verify`, `/forgot`, `/reset`), whose cards are
 * the kit's (docs/spec-email-sign-in.md). They go through the kit's `postAccount`, not `apiCall`: on these routes a
 * 401 is a wrong password or a used link, not an ended session. A refusal rejects, and the card words it.
 */
function post<T>(path: string, body: object): Promise<T> {
	return postAccount<T>(path, body, csrfFetch(CSRF_HEADER));
}

export type Provider = 'github' | 'google';
/** `humanCheck` is the Turnstile widget the cards show when a busy day asks for a person (api-v1 v1.107). */
export type Methods = Record<Provider | 'email', boolean> & { humanCheck?: { siteKey: string } };

/** `GET /auth/methods`: what the server has on, or null when it does not answer. */
export async function readMethods(fetchFn: typeof fetch): Promise<Methods | null> {
	try {
		const payload = await apiCall(fetchFn, '/auth/methods');
		if (!isRecord(payload)) return null;
		const check = isRecord(payload.human_check) ? payload.human_check.site_key : undefined;
		return {
			github: payload.github === true,
			google: payload.google === true,
			email: payload.email === true,
			...(typeof check === 'string' && check ? { humanCheck: { siteKey: check } } : {})
		};
	} catch {
		return null;
	}
}

/** Why a provider's sign-in was refused: the callback comes back with `?error=<code>`, and the kit's cards word it. */
export function refusalOf(url: URL): string | undefined {
	return url.searchParams.get('error') ?? undefined;
}

/** What `/signin` and `/signup` open with. `refused` is the provider a `sign_in_first` refusal names. */
type AccountPage = { next: string; methods: Methods | null; refusal?: string; refused?: string | null };
type AccountLoad = { parent: () => Promise<{ user: unknown }>; url: URL; fetch: typeof fetch };

/**
 * The load of `/signin`, `/signup` and `/forgot`. Already signed in: go where the sign-in would have led. A provider
 * refused with `sign_in_first` can be added once signed in the usual way, so that sign-in leads to Sign-in methods.
 */
export async function loadAccountPage({ parent, url, fetch }: AccountLoad): Promise<AccountPage> {
	const refusal = refusalOf(url);
	const next = safeNext(url.searchParams.get('next'), refusal === 'sign_in_first' ? SIGN_IN_METHODS_PAGE : undefined);
	if ((await parent()).user) redirect(303, next);
	return { next, methods: await readMethods(fetch), refusal, refused: url.searchParams.get('provider') };
}

/** The load of `/signup`, which is for email accounts: with those off it goes to sign-in. */
export async function loadSignUpPage(event: AccountLoad): Promise<AccountPage> {
	const data = await loadAccountPage(event);
	if (data.methods && !data.methods.email) redirect(303, withNext('/signin', data.next));
	return data;
}

/** The load of `/forgot`. Someone signed in may ask too: Sign-in methods links here to set or change the password. */
export async function loadForgotPage({ url, fetch }: AccountLoad): Promise<{ next: string; humanCheck: Methods['humanCheck'] }> {
	const next = safeNext(url.searchParams.get('next'));
	const methods = await readMethods(fetch);
	if (methods && !methods.email) redirect(303, withNext('/signin', next));
	return { next, humanCheck: methods?.humanCheck };
}

/** The load of `/help/sign-in`, whose text says that email and a password work: with email off it goes to Sign-in methods. */
export async function loadSignInHelp({ fetch }: { fetch: typeof globalThis.fetch }): Promise<{ methods: Methods | null }> {
	const methods = await readMethods(fetch);
	if (methods && !methods.email) redirect(303, SIGN_IN_METHODS_PAGE);
	return { methods };
}

/** The outside sign-ins the server has on, as the kit's cards take them. */
export function offeredProviders(methods: Methods | null | undefined): Provider[] {
	return (['google', 'github'] as const).filter((provider) => methods?.[provider]);
}

/** A link between the account pages that keeps where the person was going. */
export function withNext(path: '/signin' | '/signup' | '/forgot', next: string): string {
	return next === safeNext(null) ? path : `${path}?next=${encodeURIComponent(next)}`;
}

/** The provider's address the API answered with, which must be https. */
function httpsLocation(value: unknown): string {
	if (!isHttpsUrl(value)) throw new Error('no authorize URL');
	return new URL(value).href;
}

/** Starts signing in with a provider. The API sets its state cookie; answers the address to go on to. */
export async function providerLocation(provider: Provider, next: string): Promise<string> {
	const answer = await post<unknown>('/auth/signin', { next: safeNext(next), provider });
	return httpsLocation(isRecord(answer) ? answer.authorize_url : null);
}

/** The ways to sign in to the caller's account (api-v1 v1.97), as the kit's `SignInMethodsCard` takes them. */
export async function loadSignInMethods(fetchFn: typeof fetch): Promise<AccountMethods> {
	const answer = await apiCall(fetchFn, SIGN_IN_METHODS_PATH);
	const identities = isRecord(answer) && Array.isArray(answer.identities) ? answer.identities : null;
	if (!isRecord(answer) || !identities) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	return {
		password: answer.password === true,
		fresh: answer.fresh === true,
		...(typeof answer.added_email === 'string' && answer.added_email ? { added_email: answer.added_email } : {}),
		identities: identities.flatMap((item) =>
			isRecord(item) && typeof item.provider === 'string' ? [{ provider: item.provider, label: typeof item.label === 'string' ? item.label : '' }] : []
		)
	};
}

const methodPath = (provider: string) => `${SIGN_IN_METHODS_PATH}/${encodeURIComponent(provider)}`;
/** With a passkey the API takes only the answer to its prompt; else a password, or a sign-in of the last ten minutes. */
const proof = (password: string, credential?: CredentialJson) => (credential ? { credential } : password ? { password } : {});

/** Starts adding a provider to the account; answers the address to go on to. */
export async function addSignInMethod(provider: string, password: string, credential?: CredentialJson): Promise<string> {
	const answer = await post<unknown>(methodPath(provider), proof(password, credential));
	return httpsLocation(isRecord(answer) ? answer.url : null);
}

/** Removes a provider from the account. Every other session ends. */
export async function removeSignInMethod(provider: string, password: string, credential?: CredentialJson): Promise<void> {
	const send = csrfFetch(CSRF_HEADER);
	await postAccount(methodPath(provider), proof(password, credential), (url, init) => send(url, { ...init, method: 'DELETE' }));
}

/** Asks for a link to a second address, to sign in with it and a password. The answer is the same for every address. */
export async function addEmailMethod(email: string, credential?: CredentialJson): Promise<void> {
	await post(methodPath(EMAIL_METHOD), { email, ...proof('', credential) });
}

/** The link's page, `/add-email`: whose link it is, and the password that finishes it. Every other session ends. */
export const inspectEmailMethod = (token: string) => post<{ email: string }>(`${methodPath(EMAIL_METHOD)}/inspect`, { token });
export const confirmEmailMethod = (values: { token: string; password: string }) => post(`${methodPath(EMAIL_METHOD)}/confirm`, values);

/** On the Sign-in methods page a 401 other than a wrong password is an ended session. */
export function sessionEnded(err: unknown): boolean {
	return err instanceof AccountRefusal && err.status === 401 && err.code !== 'wrong_password';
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

/** The three calls that send a mail say which language the page is in. */
const inPageLanguage = <T extends object>(body: T) => ({ ...body, language: i18n.locale });
/** And bring the token of a passed check, once a busy day asked for it. */
const mailRequest = <T extends object>(body: T, humanToken?: string) => inPageLanguage({ ...body, ...(humanToken ? { human_token: humanToken } : {}) });

export const register = ({ humanToken, ...values }: { name: string; email: string; humanToken?: string }) =>
	post('/auth/register', mailRequest(values, humanToken));
export const resendVerification = (email: string, humanToken?: string) => post('/auth/verify/resend', mailRequest({ email }, humanToken));
export const inspectVerification = (token: string) => post<{ email: string }>('/auth/verify/inspect', { token });
export const forgotPassword = (email: string, humanToken?: string) => post('/auth/forgot', mailRequest({ email }, humanToken));
export const inspectReset = (token: string) => post<{ email: string }>('/auth/reset/inspect', { token });
export const resetPassword = (values: { token: string; password: string }) => post('/auth/reset', values);
