import { isActionFailure, isHttpError, isRedirect, redirect, type ActionResult, type RequestEvent } from '@sveltejs/kit';
import type { ClientAction, ClientActionContext } from './action-result';
import type { Org, Project, User } from './api-types';
import { apiCall, ApiError, type CallInit } from './api';
import type { ApiTransport } from './request-api';
import { signinLocation } from './safe-next';

/**
 * Shared page code (a load or form action written against a SvelteKit event, `$lib/request-api`) run in the browser
 * (spec-console-embedded §12 A7). The event carries only what that code reads; its API is `$lib/api` on the page's
 * own origin, and a signed-out answer is a redirect to sign-in and back to `pageUrl`.
 */
export function browserTransport(fetchFn: typeof fetch, pageUrl: URL): ApiTransport {
	return async (path, init, timeoutMs) => {
		const call: CallInit = { method: (init?.method ?? 'GET') as CallInit['method'], timeoutMs, signal: init?.signal ?? undefined };
		if (typeof init?.body === 'string') call.json = init.body;
		try {
			return await apiCall(fetchFn, path, call);
		} catch (err) {
			if (err instanceof ApiError && err.status === 401) redirect(303, signinLocation(new URL(pageUrl.pathname + pageUrl.search, pageUrl.origin)));
			throw err;
		}
	};
}

type EventInput = {
	url: URL;
	params: Record<string, string>;
	/** The page's data: the root layout's user, orgs and projects. */
	data: Record<string, unknown>;
	fetch?: typeof fetch;
	formData?: FormData;
	signal?: AbortSignal;
	/** The page the call is for (a signed-out answer comes back here). Defaults to `url` without its action query. */
	pageUrl?: URL;
	depends?: (...deps: `${string}:${string}`[]) => void;
	/** The load's setHeaders: a page's own headers (consent, invite) still reach a server-rendered response. */
	setHeaders?: (headers: Record<string, string>) => void;
};

function list<T>(value: unknown): T[] {
	return Array.isArray(value) ? (value as T[]) : [];
}

export type BrowserEvent = RequestEvent & { depends(...deps: `${string}:${string}`[]): void };

export function browserEvent(input: EventInput): BrowserEvent {
	const fetchFn = input.fetch ?? ((resource: RequestInfo | URL, init?: RequestInit) => fetch(resource, init));
	const pageUrl = input.pageUrl ?? pagePath(input.url);
	const request = new Request(input.url, {
		method: input.formData ? 'POST' : 'GET',
		// The headers SvelteKit's enhance sends, which the reveal actions require.
		headers: { accept: 'application/json', 'x-sveltekit-action': 'true' },
		body: input.formData,
		signal: input.signal
	});
	const event = {
		url: input.url,
		params: input.params,
		request,
		route: { id: null },
		locals: {
			user: (input.data.user ?? null) as User | null,
			projects: list<Project>(input.data.projects),
			orgs: list<Org>(input.data.orgs),
			sessionUnavailable: false,
			demo: input.data.demo != null,
			api: browserTransport(fetchFn, pageUrl)
		},
		// The browser never reads the HttpOnly session cookie; nothing to redact, nothing to set.
		cookies: { get: () => undefined, getAll: () => [], set() {}, delete() {}, serialize: () => '' },
		fetch: fetchFn,
		depends: input.depends ?? (() => {}),
		setHeaders: input.setHeaders ?? (() => {}),
		getClientAddress: () => '',
		isDataRequest: false,
		isSubRequest: false,
		platform: undefined
	};
	return event as unknown as BrowserEvent;
}

/** `url` with SvelteKit's `?/action` key removed: where a form action's page is. */
function pagePath(url: URL): URL {
	const page = new URL(url.href);
	for (const key of [...page.searchParams.keys()]) if (key.startsWith('/')) page.searchParams.delete(key);
	return page;
}

type EventAction = (event: RequestEvent) => unknown;

/** Shared form actions as client actions: their return, `fail`, `redirect` and `error` become an ActionResult. */
export function fromEventActions(actions: Record<string, EventAction>): Record<string, ClientAction> {
	const out: Record<string, ClientAction> = {};
	for (const [name, action] of Object.entries(actions)) {
		out[name] = (context: ClientActionContext) => runEventAction(action, context);
	}
	return out;
}

async function runEventAction(action: EventAction, context: ClientActionContext): Promise<ActionResult> {
	const event = browserEvent({ url: context.url, params: context.params, data: context.data, formData: context.formData, signal: context.signal });
	try {
		const result = await action(event);
		if (isActionFailure(result)) return { type: 'failure', status: result.status, data: result.data as unknown as Record<string, unknown> };
		return { type: 'success', status: 200, data: (result ?? undefined) as Record<string, unknown> | undefined };
	} catch (err) {
		if (isRedirect(err)) return { type: 'redirect', status: err.status, location: err.location };
		if (isHttpError(err)) return { type: 'error', status: err.status, error: err.body };
		throw err;
	}
}
