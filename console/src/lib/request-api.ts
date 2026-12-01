import { fail, isHttpError, isRedirect, redirect } from '@sveltejs/kit';
import { ApiError } from './api-envelope';
import { present } from './redact';
import { signinLocation } from './safe-next';
import { parseListPayload } from './shape';

export { ApiError } from './api-envelope';

/**
 * The API as an action or load sees it (spec-console-embedded §12 A7). Page code written against a SvelteKit-style
 * event calls `apiFetch(event, path, init)`; the event's `locals.api` decides how the call is made. On the Node
 * console it is `lib/server/api.ts` `apiFetch` (bearer from the cookie), set in `hooks.server.ts`; in the browser it
 * is `$lib/api` `apiCall` on the page's own origin (`$lib/browser-event`). A signed-out answer throws a redirect to
 * sign-in in both, so the same code runs in either place.
 */
export type ApiTransport = (path: string, init?: RequestInit, timeoutMs?: number) => Promise<unknown>;

/** The parts of a SvelteKit RequestEvent the shared page code reads. */
export type ApiEvent = {
	url: URL;
	params: Partial<Record<string, string>>;
	request: Request;
	locals: App.Locals;
	cookies: { get(name: string): string | undefined };
};

const LIST_PAGE_CAP = 20;
const LIST_ITEM_CAP = 4000;

function transport(event: { locals: App.Locals }): ApiTransport {
	const api = event.locals.api;
	if (!api) throw new ApiError(503, 'unavailable', 'The API is unavailable.');
	return api;
}

export function apiFetch(event: { locals: App.Locals }, path: string, init?: RequestInit, timeoutMs?: number): Promise<unknown> {
	return transport(event)(path, init, timeoutMs);
}

/** Every page of a `/v1` list, capped like `lib/server/api.ts` `apiList`. */
export async function apiList<T>(
	event: { locals: App.Locals },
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
		const parsed = parseListPayload(await apiFetch(event, `${path}?${params.toString()}`));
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

/** One page section's list: the items, or the section's message when the read failed. */
export type ListLoad<T> = { items: T[]; omitted: number; truncated: boolean; message: string | null };

export function emptyList<T>(): ListLoad<T> {
	return { items: [], omitted: 0, truncated: false, message: null };
}

/** One section's list. A failure becomes the section's message; a redirect or HTTP error still throws. */
export async function loadList<T>(event: { locals: App.Locals }, path: string, parse: (value: unknown) => T | null): Promise<ListLoad<T>> {
	try {
		return { ...(await apiList(event, path, parse)), message: null };
	} catch (err) {
		return { ...emptyList<T>(), message: loadFailure(err).message };
	}
}

/** `field` names the form the failure belongs to, so its dialog shows the message instead of the page. */
export function actionFailure(event: Pick<ApiEvent, 'cookies'>, err: unknown, scope?: string, field?: string) {
	if (isRedirect(err) || isHttpError(err)) throw err;
	const base = scope ? { scope, message: messageOf(err) } : { message: messageOf(err) };
	const data = field ? { ...base, field } : base;
	const status = err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
	return fail(status, present(event, data));
}

export function loadFailure(err: unknown): { message: string } {
	if (isRedirect(err) || isHttpError(err)) throw err;
	return { message: messageOf(err) };
}

function messageOf(err: unknown): string {
	if (err instanceof ApiError) return err.msg;
	console.error('bot api request failed');
	return 'The API is unavailable.';
}

/** A signed-out caller goes to sign-in and back. (The Node console's hook has already checked the API is set.) */
export function requireUser(event: Pick<ApiEvent, 'url' | 'locals'>): NonNullable<App.Locals['user']> {
	if (!event.locals.user) redirect(303, signinLocation(event.url));
	return event.locals.user;
}
