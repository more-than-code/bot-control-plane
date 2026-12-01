import { isIP } from 'node:net';
import { env } from '$env/dynamic/private';
import { fail, isHttpError, isRedirect, redirect, type RequestEvent } from '@sveltejs/kit';
import type { Org, User, Project } from '../api-types';
import { present } from './redact';
import { clearSession, SESSION_COOKIE, signinLocation } from './session';
import { isRecord, parseListPayload, parseMe } from './shape';
import { isSessionToken } from './validate';
import { ApiError, CODE_STATUS, readEnvelope } from '../api-envelope';

export { ApiError } from '../api-envelope';

export const API_TIMEOUT_MS = 35_000;
export const BODY_LIMIT = 2_000_000;
const LIST_PAGE_CAP = 20;
const LIST_ITEM_CAP = 4000;

/** Client-address headers a caller might copy from the browser request. The API trusts only the address this process sets. */
const CLIENT_ADDRESS_HEADERS = [
	'x-forwarded-for',
	'forwarded',
	'x-real-ip',
	'x-client-ip',
	'client-ip',
	'cf-connecting-ip',
	'true-client-ip',
	'fastly-client-ip',
	'x-cluster-client-ip',
	'forwarded-for',
	'x-originating-ip'
] as const;

export type SessionResult =
	| { kind: 'anonymous' }
	| { kind: 'unauthorized' }
	| { kind: 'unavailable' }
	| { kind: 'ready'; user: User; projects: Project[]; orgs: Org[] };

type CallOptions = {
	bearer: string | null;
	on401: 'redirect' | 'throw';
	clearOn401: boolean;
	/** Overrides the default. Out of range falls back to API_TIMEOUT_MS. */
	timeoutMs?: number;
};

const TIMEOUT_FLOOR_MS = 1_000;
const TIMEOUT_CAP_MS = 4_000_000;

function callTimeoutMs(options: CallOptions): number {
	const value = options.timeoutMs;
	if (value == null) return API_TIMEOUT_MS;
	if (!Number.isFinite(value) || value < TIMEOUT_FLOOR_MS || value > TIMEOUT_CAP_MS) return API_TIMEOUT_MS;
	return Math.floor(value);
}

/** Kit env first, then process.env. An empty kit value falls through. */
export function readPrivate(name: string): string {
	const bag = env as Record<string, string | undefined>;
	const kit = bag[name];
	const fromKit = typeof kit === 'string' ? kit.trim() : '';
	if (fromKit) return fromKit;
	return process.env[name]?.trim() ?? '';
}

export const NOT_CONFIGURED_MESSAGE = 'Console is not configured (BOT_API_URL)';

export function configuredApiUrl(): string {
	return readPrivate('BOT_API_URL');
}

function isLoopbackHost(hostname: string): boolean {
	// Node's URL.hostname keeps the brackets on an IPv6 literal (`[::1]`).
	return hostname === 'localhost' || hostname === '127.0.0.1' || hostname === '::1' || hostname === '[::1]';
}

export function apiBaseUrl(): URL | null {
	const raw = configuredApiUrl();
	if (!raw) return null;
	let url: URL;
	try {
		url = new URL(raw);
	} catch {
		return null;
	}
	if (url.username || url.password || url.search || url.hash) return null;
	if (url.pathname !== '/' && url.pathname !== '') return null;
	if (url.protocol === 'https:') return new URL(`${url.origin}/`);
	if (url.protocol !== 'http:') return null;
	if (!isLoopbackHost(url.hostname) && readPrivate('BOT_API_ALLOW_INSECURE_HTTP') !== '1') return null;
	return new URL(`${url.origin}/`);
}

export function apiFetch(event: RequestEvent, path: string, init?: RequestInit, timeoutMs?: number): Promise<unknown> {
	const raw = event.cookies.get(SESSION_COOKIE);
	const bearer = isSessionToken(raw) ? raw : null;
	return callApi(event, path, init, { bearer, on401: 'redirect', clearOn401: true, timeoutMs });
}

/** OAuth start and callback are public. A 401 there must not clear a console session. */
export function apiFetchPublic(event: RequestEvent, path: string, init?: RequestInit): Promise<unknown> {
	return callApi(event, path, init, { bearer: null, on401: 'throw', clearOn401: false });
}

export async function loadSession(event: RequestEvent): Promise<SessionResult> {
	const raw = event.cookies.get(SESSION_COOKIE);
	if (!raw) return { kind: 'anonymous' };
	if (!isSessionToken(raw)) {
		clearSession(event);
		return { kind: 'unauthorized' };
	}
	if (!apiBaseUrl()) return { kind: 'unavailable' };
	try {
		const payload = await callApi(event, '/v1/me', undefined, { bearer: raw, on401: 'throw', clearOn401: true });
		const session = parseMe(payload);
		if (!session) return { kind: 'unavailable' };
		return { kind: 'ready', user: session.user, projects: session.projects, orgs: session.orgs };
	} catch (err) {
		if (isRedirect(err)) throw err;
		if (err instanceof ApiError && err.status === 401) return { kind: 'unauthorized' };
		return { kind: 'unavailable' };
	}
}

export async function apiList<T>(
	event: RequestEvent,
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
		const payload = await apiFetch(event, `${path}?${params.toString()}`);
		const parsed = parseListPayload(payload);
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
export async function loadList<T>(event: RequestEvent, path: string, parse: (value: unknown) => T | null): Promise<ListLoad<T>> {
	try {
		return { ...(await apiList(event, path, parse)), message: null };
	} catch (err) {
		return { ...emptyList<T>(), message: loadFailure(err).message };
	}
}

/** `field` names the form the failure belongs to, so its dialog shows the message instead of the page. */
export function actionFailure(event: RequestEvent, err: unknown, scope?: string, field?: string) {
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

/** One IP from adapter-node, or nothing. Prerender and some tests throw; a chain or hostname is not forwarded. */
function clientAddress(event: RequestEvent): string | null {
	try {
		const value = event.getClientAddress();
		if (typeof value !== 'string' || isIP(value) === 0) return null;
		return value;
	} catch {
		return null;
	}
}

function messageOf(err: unknown): string {
	if (err instanceof ApiError) return err.msg;
	console.error('bot api request failed');
	return 'The API is unavailable.';
}

async function callApi(event: RequestEvent, path: string, init: RequestInit | undefined, options: CallOptions): Promise<unknown> {
	const target = endpointUrl(path);
	const method = init?.method ?? 'GET';
	const headers = new Headers(init?.headers);
	headers.delete('authorization');
	headers.delete('cookie');
	for (const name of CLIENT_ADDRESS_HEADERS) headers.delete(name);
	if (options.bearer) headers.set('authorization', `Bearer ${options.bearer}`);
	headers.set('accept', 'application/json');
	if (init?.body != null && !headers.has('content-type')) headers.set('content-type', 'application/json');
	const client = clientAddress(event);
	if (client) headers.set('x-forwarded-for', client);

	const timeout = AbortSignal.timeout(callTimeoutMs(options));
	const signal = init?.signal ? AbortSignal.any([timeout, init.signal]) : timeout;
	let response: Response;
	try {
		response = await fetch(target, {
			method,
			headers,
			body: init?.body,
			redirect: 'error',
			cache: 'no-store',
			signal
		});
	} catch (err) {
		if (isRedirect(err) || err instanceof ApiError) throw err;
		const timedOut = err instanceof Error && (err.name === 'TimeoutError' || err.name === 'AbortError');
		console.error(`bot api ${method} ${target.pathname} ${timedOut ? 'timeout' : 'unavailable'}`);
		if (timedOut) throw new ApiError(504, 'timeout', 'The API did not respond in time.');
		throw new ApiError(503, 'unavailable', 'The API is unavailable.');
	}

	const text = await readLimitedBody(response);
	if (response.status === 401) {
		rejectUnauthorized(event, options, method, target.pathname, text);
	}
	const envelope = readEnvelope(text, response.status);
	if (envelope.code === 'unauthorized') {
		rejectUnauthorized(event, options, method, target.pathname, text);
	}
	if (response.status >= 200 && response.status < 300 && envelope.code === 'ok') return envelope.payload;
	const status = response.status >= 400 ? response.status : (CODE_STATUS[envelope.code] ?? 500);
	console.error(`bot api ${method} ${target.pathname} ${status} ${envelope.code}`);
	throw new ApiError(status, envelope.code, envelope.msg || 'The request failed.', envelope.fullMsg, envelope.payload);
}

function rejectUnauthorized(
	event: RequestEvent,
	options: CallOptions,
	method: string,
	pathname: string,
	text: string
): never {
	if (options.clearOn401) clearSession(event);
	console.error(`bot api ${method} ${pathname} 401 unauthorized`);
	if (options.on401 === 'redirect') redirect(303, signinLocation(event.url));
	throw new ApiError(401, 'unauthorized', envelopeMessage(text) ?? 'Sign in required.');
}

function envelopeMessage(text: string): string | null {
	try {
		const body: unknown = JSON.parse(text);
		if (isRecord(body) && typeof body.msg === 'string' && body.msg.length > 0 && body.msg.length <= 500) return body.msg;
	} catch {
		return null;
	}
	return null;
}

function endpointUrl(path: string): URL {
	if (!path.startsWith('/v1/') || path.includes('://') || path.includes('..') || path.includes('\\') || path.includes('#') || path.includes('\0')) {
		throw new ApiError(400, 'bad_request', 'The API request was rejected.');
	}
	const base = apiBaseUrl();
	if (!base) throw new ApiError(503, 'unavailable', 'The API is not configured.');
	const split = path.indexOf('?');
	const pathname = split === -1 ? path : path.slice(0, split);
	const search = split === -1 ? '' : path.slice(split);
	const target = new URL(base.origin);
	target.pathname = pathname;
	target.search = search;
	return target;
}

function declaredLength(response: Response): number | 'bad' | null {
	const raw = response.headers.get('content-length');
	if (raw == null) return null;
	if (!/^\d+$/.test(raw)) return 'bad';
	const value = Number(raw);
	if (!Number.isSafeInteger(value)) return 'bad';
	return value;
}

async function readLimitedBody(response: Response): Promise<string> {
	const declared = declaredLength(response);
	if (declared === 'bad' || (typeof declared === 'number' && declared > BODY_LIMIT)) {
		await response.body?.cancel().catch(() => undefined);
		throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	}
	const body = response.body;
	if (!body) return '';
	const reader = body.getReader();
	const chunks: Uint8Array[] = [];
	let total = 0;
	try {
		for (;;) {
			const { done, value } = await reader.read();
			if (done) break;
			if (!value || value.byteLength === 0) continue;
			total += value.byteLength;
			if (total > BODY_LIMIT) {
				await reader.cancel().catch(() => undefined);
				throw new ApiError(502, 'error', 'The API returned an unexpected response.');
			}
			chunks.push(value);
		}
	} catch (err) {
		if (err instanceof ApiError) throw err;
		await reader.cancel().catch(() => undefined);
		if (err instanceof Error && (err.name === 'TimeoutError' || err.name === 'AbortError')) {
			throw new ApiError(504, 'timeout', 'The API did not respond in time.');
		}
		throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	}
	const merged = new Uint8Array(total);
	let offset = 0;
	for (const chunk of chunks) {
		merged.set(chunk, offset);
		offset += chunk.byteLength;
	}
	return new TextDecoder().decode(merged);
}

const PASS_METHODS = new Set(['GET', 'POST', 'PUT', 'PATCH', 'DELETE']);
const CSRF_HEADER = 'x-deploybot-console';

function passError(status: number, code: string, msg: string): Response {
	return new Response(JSON.stringify({ code, msg, payload: null }), {
		status,
		headers: { 'content-type': 'application/json', 'cache-control': 'no-store' }
	});
}

/**
 * The browser's own-origin `/v1` on the Node console (spec-console-embedded §9, PRs 3–6 only; removed with lib/server).
 * It enforces the API's cookie-write CSRF rule (console.go consoleWriteAllowed) against this console's origin, then
 * forwards the call with the session cookie as the bearer. The API's status and envelope come back as they are.
 */
export async function passThrough(event: RequestEvent): Promise<Response> {
	const method = event.request.method;
	if (!PASS_METHODS.has(method)) return passError(405, 'bad_request', 'Method not allowed.');
	if (method !== 'GET') {
		const site = event.request.headers.get('sec-fetch-site');
		const allowed =
			event.request.headers.get(CSRF_HEADER) === '1' &&
			event.request.headers.get('origin') === event.url.origin &&
			(site === null || site === 'same-origin');
		if (!allowed) return passError(403, 'forbidden', 'This request was refused.');
	}
	let target: URL;
	try {
		target = endpointUrl(`${event.url.pathname}${event.url.search}`);
	} catch (err) {
		if (err instanceof ApiError) return passError(err.status, err.code, err.msg);
		throw err;
	}
	const raw = event.cookies.get(SESSION_COOKIE);
	if (!isSessionToken(raw)) return passError(401, 'unauthorized', 'Sign in required.');
	const headers = new Headers({ accept: 'application/json', authorization: `Bearer ${raw}` });
	const contentType = event.request.headers.get('content-type');
	if (contentType) headers.set('content-type', contentType);
	const client = clientAddress(event);
	if (client) headers.set('x-forwarded-for', client);
	const body = method === 'GET' ? undefined : await event.request.arrayBuffer();
	let response: Response;
	try {
		response = await fetch(target, { method, headers, body, redirect: 'error', cache: 'no-store', signal: AbortSignal.timeout(API_TIMEOUT_MS) });
	} catch (err) {
		const timedOut = err instanceof Error && (err.name === 'TimeoutError' || err.name === 'AbortError');
		console.error(`bot api pass ${method} ${target.pathname} ${timedOut ? 'timeout' : 'unavailable'}`);
		return timedOut ? passError(504, 'timeout', 'The API did not respond in time.') : passError(503, 'unavailable', 'The API is unavailable.');
	}
	let text: string;
	try {
		text = await readLimitedBody(response);
	} catch (err) {
		if (err instanceof ApiError) return passError(err.status, err.code, err.msg);
		throw err;
	}
	if (response.status === 401) clearSession(event);
	return new Response(text, { status: response.status, headers: { 'content-type': 'application/json', 'cache-control': 'no-store' } });
}
