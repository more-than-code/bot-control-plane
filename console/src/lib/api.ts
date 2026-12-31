import { redirect } from '@sveltejs/kit';
import { withCsrf } from '@more-than-code/product-kit-web';
import { ApiError, readEnvelope } from './api-envelope';
import { stepUp } from './passkey-gate';
import { signinLocation } from './safe-next';
import { isRecord, parseListPayload } from './shape';

export { ApiError } from './api-envelope';

/**
 * The browser's API client (api-v1 v1.65, spec-console-embedded §4.4). The page calls `/v1` on its own origin with
 * the HttpOnly session cookie, which it never reads; that origin is the API, which serves the console. Every write
 * carries the CSRF header the API requires of cookie writes.
 */
export const CSRF_HEADER = 'x-deploybot-console';

export const API_TIMEOUT_MS = 35_000;
const LIST_PAGE_CAP = 20;
const LIST_ITEM_CAP = 4000;

type Fetch = typeof fetch;

export type CallInit = {
	method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
	/** Sent as JSON. */
	body?: unknown;
	/** A body already serialized as JSON (shared page code passes `JSON.stringify(...)`). */
	json?: string;
	/** Sent as multipart/form-data, in place of JSON. */
	form?: FormData;
	/** Sent as the body itself, with its own type (a picture), in place of JSON. */
	blob?: Blob;
	timeoutMs?: number;
	signal?: AbortSignal;
	/** The key of a terminal, which only the tab that asked for it has ($lib/terminal-key). */
	sessionKey?: string;
};

/** A `/v1/...` path with no scheme, host, dot segment, backslash, fragment or NUL; else null. */
/** The API's browser routes on the console host (spec-console-embedded §4.2), besides `/v1`. */
const BROWSER_ROUTES = new Set(['/auth/methods', '/auth/signout']);

function checkedPath(path: string): string | null {
	if (BROWSER_ROUTES.has(path)) return path;
	if (!path.startsWith('/v1/') || path.includes('://') || path.includes('..') || path.includes('\\') || path.includes('#') || path.includes('\0')) {
		return null;
	}
	return path;
}

/**
 * False for a call that asks for the passkey itself: a step on the account, a step that sends its own prompt's answer,
 * the dialogs that show a value (`/reveal`), and a card of the assistant's chat, which shows that it waits for the passkey.
 */
function asksForPasskey(path: string, body: unknown): boolean {
	return !path.startsWith('/v1/me/') && !path.startsWith('/v1/assistant/actions/') && !path.endsWith('/reveal') && !(isRecord(body) && 'credential' in body);
}

/**
 * One API call (`sendCall`). When the API wants the passkey check first (`step_up_required`: any change to a protected
 * project, its hosts or its organization), the person is asked here, in one place for every page, and the call is made
 * once more. The API refused it before changing anything. Without a check the refusal is thrown.
 */
export async function apiCall(fetchFn: Fetch, path: string, init: CallInit = {}): Promise<unknown> {
	try {
		return await sendCall(fetchFn, path, init);
	} catch (err) {
		if (!(err instanceof ApiError) || err.code !== 'step_up_required' || !asksForPasskey(path, init.body) || !(await stepUp())) throw err;
		return sendCall(fetchFn, path, init);
	}
}

/**
 * Sends one call. Resolves to the envelope's payload, or null for a 204; throws ApiError, with status 401 when the session is gone (the
 * caller sends the browser to sign-in). `fetchFn` is a load's `fetch`, or the global one in an action.
 */
async function sendCall(fetchFn: Fetch, path: string, init: CallInit): Promise<unknown> {
	const target = checkedPath(path);
	if (!target) throw new ApiError(400, 'bad_request', 'The API request was rejected.');
	const method = init.method ?? 'GET';
	const headers: Record<string, string> = { accept: 'application/json' };
	if (init.sessionKey) headers['x-session-key'] = init.sessionKey;
	let body: string | FormData | Blob | undefined;
	if (init.form) {
		body = init.form; // the browser writes the content type, with the boundary
	} else if (init.blob) {
		body = init.blob; // and here the blob's type
	} else if (init.json !== undefined) {
		headers['content-type'] = 'application/json';
		body = init.json;
	} else if (init.body !== undefined) {
		headers['content-type'] = 'application/json';
		body = JSON.stringify(init.body);
	}
	const timeout = AbortSignal.timeout(init.timeoutMs ?? API_TIMEOUT_MS);
	const signal = init.signal ? AbortSignal.any([timeout, init.signal]) : timeout;
	let response: Response;
	try {
		response = await fetchFn(
			target,
			withCsrf(CSRF_HEADER, { method, headers, body, credentials: 'same-origin', redirect: 'error', cache: 'no-store', signal })
		);
	} catch (err) {
		const timedOut = err instanceof Error && (err.name === 'TimeoutError' || err.name === 'AbortError');
		if (timedOut) throw new ApiError(504, 'timeout', 'The API did not respond in time.');
		throw new ApiError(503, 'unavailable', 'The API is unavailable.');
	}
	let text: string;
	try {
		text = await response.text();
	} catch {
		throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	}
	if (response.status === 401) throw new ApiError(401, 'unauthorized', 'Sign in required.');
	// Done, with nothing to say: the answer has no body.
	if (response.status === 204) return null;
	const envelope = readEnvelope(text, response.status);
	if (envelope.code === 'unauthorized') throw new ApiError(401, 'unauthorized', 'Sign in required.');
	if (response.status >= 200 && response.status < 300 && envelope.code === 'ok') return envelope.payload;
	const status = response.status >= 400 ? response.status : 500;
	throw new ApiError(status, envelope.code, envelope.msg || 'The request failed.', envelope.fullMsg, envelope.payload);
}

/** Every page of a `/v1` list, capped at 20 pages and 4,000 items. */
export async function apiList<T>(
	fetchFn: Fetch,
	path: string,
	parseItem: (value: unknown) => T | null
): Promise<{ items: T[]; omitted: number; truncated: boolean }> {
	const items: T[] = [];
	let omitted = 0;
	let truncated = false;
	let cursor: string | null = null;
	const seen = new Set<string>();
	for (let page = 0; page < LIST_PAGE_CAP && items.length < LIST_ITEM_CAP; page += 1) {
		if (cursor) {
			if (seen.has(cursor)) {
				truncated = true;
				break;
			}
			seen.add(cursor);
		}
		const params = new URLSearchParams({ limit: '200' });
		if (cursor) params.set('cursor', cursor);
		const parsed = parseListPayload(await apiCall(fetchFn, `${path}?${params.toString()}`));
		if (!parsed) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
		const rawItems = parsed.raw.length > 500 ? parsed.raw.slice(0, 500) : parsed.raw;
		omitted += Math.max(0, parsed.raw.length - rawItems.length);
		for (const raw of rawItems) {
			if (items.length >= LIST_ITEM_CAP) {
				truncated = true;
				omitted += 1;
				continue;
			}
			const item = parseItem(raw);
			if (item) items.push(item);
			else omitted += 1;
		}
		if (!parsed.next) {
			cursor = null;
			break;
		}
		cursor = parsed.next;
	}
	if (cursor) truncated = true;
	return { items, omitted, truncated };
}

/** The message a page or dialog shows for a failed call. */
export function failureMessage(err: unknown): string {
	if (err instanceof ApiError) return err.msg;
	return 'The API is unavailable.';
}

/** The HTTP status an action failure reports for err. */
export function failureStatus(err: unknown): number {
	return err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
}

export function isSignedOut(err: unknown): boolean {
	return err instanceof ApiError && err.status === 401;
}

/** In a load: a signed-out answer sends the browser to sign-in and back; anything else returns. */
export function redirectIfSignedOut(err: unknown, url: URL): void {
	if (isSignedOut(err)) redirect(303, signinLocation(url));
}
