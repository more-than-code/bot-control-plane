import { redirect, type Handle, type RequestEvent } from '@sveltejs/kit';
import { apiBaseUrl, loadSession, NOT_CONFIGURED_MESSAGE, serverApi } from '$lib/server/api';
import {
	clearSessionCookieHeader,
	isApiPath,
	isPublicPath,
	isStaticAsset,
	logicalPath,
	needsNoStore,
	signinLocation
} from '$lib/server/session';
import { applyThemeMarker, cookieTheme, LEGACY_THEME_COOKIE, THEME_COOKIE, themeCookieOptions, type ThemeChoice } from '$lib/theme';

import { referrerPolicyFor } from '$lib/referrer-policy';

export { referrerPolicyFor };

function applyHeaders(pathname: string, response: Response): Response {
	response.headers.set('x-content-type-options', 'nosniff');
	response.headers.set('x-frame-options', 'DENY');
	response.headers.set('referrer-policy', referrerPolicyFor(pathname));
	if (needsNoStore(pathname)) response.headers.set('cache-control', 'no-store');
	return response;
}

function notConfigured(): Response {
	const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Unavailable · Deploybot</title><p>${NOT_CONFIGURED_MESSAGE}</p></html>`;
	return new Response(html, {
		status: 503,
		headers: { 'content-type': 'text/html; charset=utf-8', 'cache-control': 'no-store' }
	});
}

/** Document navigations are 303. Client data requests keep SvelteKit's JSON redirect. */
function inviteSignInRedirect(pathname: string, location: string, dataRequest: boolean): Response {
	if (dataRequest) {
		return applyHeaders(
			pathname,
			new Response(JSON.stringify({ type: 'redirect', location }), {
				status: 200,
				headers: { 'content-type': 'application/json', location }
			})
		);
	}
	return applyHeaders(pathname, new Response(null, { status: 303, headers: { location } }));
}

function unavailable(pathname: string): Response {
	if (isApiPath(pathname)) {
		return new Response(JSON.stringify({ message: 'Sign-in is temporarily unavailable.' }), {
			status: 503,
			headers: { 'content-type': 'application/json', 'cache-control': 'no-store' }
		});
	}
	const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Unavailable · Deploybot</title><p>Sign-in is temporarily unavailable.</p><form method="post" action="/signout"><button type="submit">Sign out</button></form></html>`;
	return new Response(html, {
		status: 503,
		headers: { 'content-type': 'text/html; charset=utf-8', 'cache-control': 'no-store' }
	});
}

/**
 * The page's theme. A retired HttpOnly `bot_theme` (which `document.cookie` cannot replace) moves to the plain
 * cookie the browser writes, and is cleared (spec-console-embedded §12 A8).
 */
function pageTheme(event: RequestEvent): ThemeChoice {
	const current = event.cookies.get(THEME_COOKIE);
	const legacy = event.cookies.get(LEGACY_THEME_COOKIE);
	const theme = cookieTheme(current, legacy);
	if (legacy !== undefined) {
		if (current === undefined) event.cookies.set(THEME_COOKIE, theme, themeCookieOptions(event.url));
		event.cookies.delete(LEGACY_THEME_COOKIE, { path: '/' });
	}
	return theme;
}

/** Resolves a page with the theme marker and the shared headers. */
async function renderPage(
	event: RequestEvent,
	resolve: Parameters<Handle>[0]['resolve'],
	path: string
): Promise<Response> {
	const theme = pageTheme(event);
	const response = await resolve(event, { transformPageChunk: ({ html }) => applyThemeMarker(html, theme) });
	return applyHeaders(path, response);
}

export const handle: Handle = async ({ event, resolve }) => {
	event.locals.user = null;
	event.locals.projects = [];
	event.locals.orgs = [];
	event.locals.sessionUnavailable = false;
	event.locals.api = serverApi(event);

	const path = logicalPath(event.url.pathname);
	// The ported pages' own-origin /v1 (routes/v1/[...path]) forwards to the API, which checks the session itself.
	if (path.startsWith('/v1/')) return applyHeaders(path, await resolve(event));
	if (!apiBaseUrl()) {
		if (isStaticAsset(path)) {
			const response = await resolve(event);
			return applyHeaders(path, response);
		}
		return applyHeaders(path, notConfigured());
	}

	if (path === '/') redirect(303, '/projects');

	const session = await loadSession(event);
	if (session.kind === 'ready') {
		event.locals.user = session.user;
		event.locals.projects = session.projects;
		event.locals.orgs = session.orgs;
	} else if (session.kind === 'unavailable') {
		event.locals.sessionUnavailable = true;
	}

	const signOutPost = path === '/signout' && event.request.method === 'POST';
	// POST /signout stays reachable when /v1/me is down so the browser can drop the cookie.
	if (!event.locals.user && !isPublicPath(path) && !signOutPost) {
		if (event.locals.sessionUnavailable) return applyHeaders(path, unavailable(path));
		if (isApiPath(path)) {
			const response = new Response(JSON.stringify({ message: 'Sign in required.' }), {
				status: 401,
				headers: { 'content-type': 'application/json', 'cache-control': 'no-store' }
			});
			if (session.kind === 'unauthorized') response.headers.append('set-cookie', clearSessionCookieHeader(event.url));
			return applyHeaders(path, response);
		}
		// redirect() is handled outside this hook, so an invite URL would be a 303 with no
		// Referrer-Policy. Return the response here so the token-bearing URL cannot leak.
		if (path.startsWith('/invite/')) return inviteSignInRedirect(path, signinLocation(event.url), event.isDataRequest);
		redirect(303, signinLocation(event.url));
	}

	return renderPage(event, resolve, path);
};
