import assert from 'node:assert/strict';
import type { Org, Project, User } from '$lib/api-types';
import type { ActionResult, RequestEvent } from '@sveltejs/kit';
import { i18n, t } from '../src/lib/i18n.ts';
import { WITHDRAWN_MESSAGE } from '../src/lib/request-shape.ts';
import type { ClientAction } from '$lib/action-result';
import type { ApiTransport } from '$lib/request-api';
import { browserTransport } from '$lib/browser-event';

export const CONSOLE_ORIGIN = 'http://console.example';

export const TOKEN = 'session-token-0123456789abcdef';
export const JOIN = 'join-plain-0123456789abcdef';

export const USER: User = {
	id: '00000000-0000-4000-8000-000000000001',
	email: 'ada@example.com',
	name: 'Ada',
	avatar_url: null
};

export const PROJECT: Project = {
	id: '00000000-0000-4000-8000-000000000010',
	name: 'Lab',
	slug: 'lab',
	role: 'owner',
	created_at: '2026-10-13T00:00:00Z',
	org_id: '00000000-0000-4000-8000-0000000000a0',
	via: 'member'
};

/** The org PROJECT belongs to; the caller owns it. */
export const ORG: Org = {
	id: '00000000-0000-4000-8000-0000000000a0',
	name: 'Home Lab',
	slug: 'home-lab',
	handle: null,
	role: 'owner',
	created_at: '2026-10-13T00:00:00Z'
};

/** The part of the root layout's data that every page gets and the approve pages read (`$lib/approval-who`). */
export const SHELL = {
	user: { id: USER.id, name: USER.name, email: USER.email, avatarUrl: null },
	orgs: [{ id: ORG.id, name: ORG.name, role: ORG.role }],
	projects: [{ id: PROJECT.id, name: PROJECT.name, org_id: PROJECT.org_id, org_name: ORG.name, role: PROJECT.role, via: PROJECT.via, created_at: PROJECT.created_at }]
};

export type CookieOp = {
	op: 'set' | 'delete';
	name: string;
	value?: string;
	options: {
		httpOnly?: boolean;
		sameSite?: string | boolean;
		path?: string;
		maxAge?: number;
		secure?: boolean;
	};
};

export type FetchCall = {
	url: URL;
	method: string;
	authorization: string | null;
	body: string | null;
	signal: AbortSignal | null;
	redirect: RequestInit['redirect'];
	headers: Headers;
};

export function installFetch(handler: (call: FetchCall) => Response | Promise<Response>): FetchCall[] {
	const calls: FetchCall[] = [];
	globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
		const raw = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
		const headers = new Headers(init?.headers);
		const call: FetchCall = {
			// The browser client ($lib/api) calls a relative /v1 path on the console's own origin.
			url: new URL(raw, CONSOLE_ORIGIN),
			method: init?.method ?? 'GET',
			authorization: headers.get('authorization'),
			body: typeof init?.body === 'string' ? init.body : null,
			signal: init?.signal ?? null,
			redirect: init?.redirect,
			headers
		};
		calls.push(call);
		return handler(call);
	}) as typeof fetch;
	return calls;
}

export function envelope(payload: unknown, status = 200, code = 'ok', msg = ''): Response {
	return new Response(JSON.stringify({ code, msg, payload }), {
		status,
		headers: { 'content-type': 'application/json' }
	});
}

function formBody(form: Record<string, string | readonly string[]>): URLSearchParams {
	const params = new URLSearchParams();
	for (const [key, value] of Object.entries(form)) {
		if (typeof value === 'string') params.append(key, value);
		else for (const item of value) params.append(key, item);
	}
	return params;
}

export function fakeEvent(input: {
	url: string;
	method?: string;
	session?: string;
	oauth?: string;
	form?: Record<string, string | readonly string[]>;
	params?: Record<string, string>;
	user?: User | null;
	projects?: Project[];
	orgs?: Org[];
	clientAddress?: string | (() => string);
	requestHeaders?: Record<string, string>;
}): { event: RequestEvent; jar: Map<string, string>; sets: CookieOp[] } {
	const jar = new Map<string, string>();
	if (input.session) jar.set('bot_session', input.session);
	if (input.oauth) jar.set('bot_oauth', input.oauth);
	const sets: CookieOp[] = [];
	const method = input.method ?? (input.form ? 'POST' : 'GET');
	const headers = new Headers();
	if (input.form) {
		headers.set('content-type', 'application/x-www-form-urlencoded');
		headers.set('origin', new URL(input.url).origin);
	}
	if (input.requestHeaders) {
		for (const [name, value] of Object.entries(input.requestHeaders)) headers.set(name, value);
	}
	const request = new Request(input.url, {
		method,
		headers,
		body: input.form ? formBody(input.form) : undefined
	});
	const event = {
		url: new URL(input.url),
		request,
		params: input.params ?? {},
		locals: {
			user: input.user ?? null,
			projects: input.projects ?? [],
			orgs: input.orgs ?? [],
			sessionUnavailable: false,
			api: undefined as ApiTransport | undefined
		},
		cookies: {
			get(name: string) {
				return jar.get(name);
			},
			set(name: string, value: string, options: CookieOp['options']) {
				jar.set(name, value);
				sets.push({ op: 'set', name, value, options });
			},
			delete(name: string, options: CookieOp['options']) {
				jar.delete(name);
				sets.push({ op: 'delete', name, options });
			},
			getAll() {
				return [];
			},
			serialize() {
				return '';
			}
		},
		fetch: globalThis.fetch,
		getClientAddress:
			typeof input.clientAddress === 'function' ? input.clientAddress : () => input.clientAddress ?? '127.0.0.1',
		setHeaders() {},
		depends() {},
		isDataRequest: false,
		isSubRequest: false,
		route: { id: null },
		platform: undefined,
		isRemoteRequest: false
	};
	// The browser's transport: `/v1` on the console's own origin, no bearer (spec-console-embedded §12 A7).
	event.locals.api = browserTransport((resource, init) => globalThis.fetch(resource, init), event.url);
	return { event: event as unknown as RequestEvent, jar, sets };
}

export function containsToken(value: unknown, token = TOKEN): boolean {
	return JSON.stringify(value).includes(token);
}

/** Runs a client action ($lib/actions) as the browser would, with the layout's orgs in the page data. */
export function runClientAction(
	actions: Record<string, ClientAction>,
	name: string,
	input: { url: string; form?: Record<string, string>; params?: Record<string, string>; orgs?: Org[] }
): Promise<ActionResult> {
	const formData = new FormData();
	for (const [key, value] of Object.entries(input.form ?? {})) formData.append(key, value);
	const action = actions[name];
	if (!action) throw new Error(`no client action ${name}`);
	return action({ formData, params: input.params ?? {}, url: new URL(input.url), data: { user: { id: USER.id, name: USER.name, avatarUrl: null }, orgs: input.orgs ?? [] } });
}

/** Runs a universal (+page.ts) load with the layout data its parent() gives. */
export function runPageLoad<T>(
	load: (event: never) => T,
	input: {
		url: string;
		user?: User | null;
		orgs?: Org[];
		projects?: Project[];
		params?: Record<string, string>;
		setHeaders?: (headers: Record<string, string>) => void;
	}
): T {
	const user = input.user === undefined ? USER : input.user;
	const event = {
		url: new URL(input.url),
		params: input.params ?? {},
		fetch: (input: RequestInfo | URL, init?: RequestInit) => globalThis.fetch(input, init),
		parent: async () => ({ user: user ? { id: user.id, name: user.name, avatarUrl: null } : null, orgs: input.orgs ?? [], projects: input.projects ?? [] }),
		depends() {},
		untrack: <V>(fn: () => V) => fn(),
		setHeaders: input.setHeaders ?? (() => {}),
		route: { id: null },
		data: null
	};
	return load(event as never);
}

/** A `post` dependency ($lib/forms `postAction`'s shape) built on a test fetch and decoder, as the server-action path posts. */
export function postViaFetch(
	fetchFn: (url: string, init: RequestInit) => Promise<Response>,
	decode: (text: string) => ActionResult
): (action: string, body: FormData, signal?: AbortSignal) => Promise<ActionResult> {
	return async (action, body, signal) => {
		const response = await fetchFn(action, { method: 'POST', body, headers: { accept: 'application/json', 'x-sveltekit-action': 'true' }, signal });
		return decode(await response.text());
	};
}

/**
 * A fresh in-memory `sessionStorage` on globalThis (the GitHub return target, spec-console-embedded §12 A2), seeded
 * with `initial`. Returns the backing map; `uninstall` removes it.
 */
export function useSessionStorage(initial: Record<string, string> = {}): { items: Map<string, string>; uninstall(): void } {
	const items = new Map(Object.entries(initial));
	const store = {
		get length() {
			return items.size;
		},
		key: (i: number) => [...items.keys()][i] ?? null,
		getItem: (key: string) => items.get(key) ?? null,
		setItem: (key: string, value: string) => void items.set(key, String(value)),
		removeItem: (key: string) => void items.delete(key),
		clear: () => items.clear()
	};
	Object.defineProperty(globalThis, 'sessionStorage', { value: store, configurable: true, writable: true });
	return { items, uninstall: () => void delete (globalThis as { sessionStorage?: unknown }).sessionStorage };
}

/** A kept GitHub return target as `rememberGitHubReturn` writes it, `ageMs` old. */
export function githubReturnItem(project: string, connect = '', ageMs = 0): Record<string, string> {
	return { 'deploybot.github_return': JSON.stringify({ project, connect, at: Date.now() - ageMs }) };
}

/** Runs the root layout's universal load (`src/routes/+layout.ts`) at `url`, with the test fetch. */
export function runLayoutLoad<T>(load: (event: never) => T, url: string): T {
	const event = {
		url: new URL(url),
		params: {},
		fetch: (input: RequestInfo | URL, init?: RequestInit) => globalThis.fetch(input, init),
		untrack: <V>(fn: () => V) => fn(),
		depends() {},
		parent: async () => ({}),
		setHeaders() {},
		route: { id: null },
		data: null
	};
	return load(event as never);
}

/** `/v1/me` as the API answers it for USER with PROJECT in ORG. */
export function meEnvelope(): Response {
	return envelope({ user: USER, projects: [PROJECT], orgs: [ORG] });
}

/** Renders with "Show everything" chosen on this device: the approval pages open compact without it. */
export function inFull<T>(draw: () => T): T {
	const saved = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
	const store = { getItem: (key: string) => (key === 'product-kit.approval-view' ? 'full' : null) };
	Object.defineProperty(globalThis, 'localStorage', { value: store, configurable: true, writable: true });
	try {
		return draw();
	} finally {
		if (saved) Object.defineProperty(globalThis, 'localStorage', saved);
		else delete (globalThis as { localStorage?: unknown }).localStorage;
	}
}

/**
 * An approval page that waits, compact and in full (docs/spec-approval-compact.md): every fact a person needs before
 * approving is in both, and what the compact view leaves out comes back with "Show everything".
 */
export function checkCompact(name: string, draw: () => string, needed: RegExp[], left: RegExp[] = []): void {
	const said = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/&quot;/g, '"').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
	const compact = draw();
	const full = inFull(draw);
	assert.equal(compact.match(/data-slot="approval-view-toggle"/g)?.length, 1, `${name}: one switch`);
	assert.ok(compact.indexOf('approval-effects') < compact.indexOf('approval-view-toggle'), `${name}: the switch ends the view`);
	assert.match(said(compact), /Show everything/, name);
	assert.match(said(full), /Show less/, name);
	for (const fact of needed) {
		assert.match(said(compact), fact, `${name}, compact`);
		assert.match(said(full), fact, `${name}, in full`);
	}
	for (const fact of left) {
		assert.doesNotMatch(said(compact), fact, `${name}, compact`);
		assert.match(said(full), fact, `${name}, in full`);
	}
}

/**
 * An approval page for what the console's assistant asked (api-v1 v1.157): in every state it speaks of the assistant, and
 * never of an AI agent, which has no part in it. Without `via` it is the agent's page, as before.
 */
export async function checkAsked(draw: (over: Record<string, unknown>, form?: unknown) => string): Promise<void> {
	// What an agent does to a request. The agent on a host, and the members' agents, stay in the page's facts.
	const ASKING = /\bagent (asked|took|will see|says|never sees)|\b(ask|by) (the|your) agent|AI agent ?(已收回|提出|建议|建議|提供)/i;
	const said = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ');
	try {
		for (const locale of ['en', 'zh-CN', 'zh-TW'] as const) {
			await i18n.setLocale(locale);
			const assistant = { en: /assistant/, 'zh-CN': /助手/, 'zh-TW': /助理/ }[locale];
			for (const over of [{}, { state: 'withdrawn' }, { state: 'expired' }, { state: 'declined' }, { state: 'approved' }]) {
				const html = said(draw({ via: 'assistant', ...over }));
				assert.match(html, assistant, JSON.stringify(over));
				assert.doesNotMatch(html, ASKING, JSON.stringify(over));
			}
			for (const form of [{ declined: true }, { message: WITHDRAWN_MESSAGE, closed: true }]) assert.doesNotMatch(said(draw({ via: 'assistant' }, form)), ASKING, JSON.stringify(form));
			assert.ok(said(draw({ via: 'assistant' }, { message: WITHDRAWN_MESSAGE, closed: true })).includes(t('asked_withdrawn_open')));
			assert.ok(said(draw({ state: 'withdrawn' })).includes(t('req_withdrawn')));
		}
	} finally {
		await i18n.setLocale('en');
	}
}
