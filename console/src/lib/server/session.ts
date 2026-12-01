import { logicalPath, safeNext } from '../safe-next';

// safeNext, signinLocation and logicalPath moved to $lib/safe-next (spec-console-embedded §4.4).
export { logicalPath, safeNext, signinLocation } from '../safe-next';

export { SESSION_COOKIE } from '../redact';
import { SESSION_COOKIE } from '../redact';
export const OAUTH_COOKIE = 'bot_oauth';
export const SESSION_MAX_AGE = 604800;
export const OAUTH_MAX_AGE = 600;

export type SessionCookieOptions = {
	httpOnly: true;
	sameSite: 'lax';
	path: '/';
	maxAge: number;
	secure: boolean;
};

export function sessionCookieOptions(url: URL): SessionCookieOptions {
	return {
		httpOnly: true,
		sameSite: 'lax',
		path: '/',
		maxAge: SESSION_MAX_AGE,
		secure: url.protocol === 'https:'
	};
}

export function oauthCookieOptions(url: URL): SessionCookieOptions {
	// Lax so the browser still sends this cookie on the top-level GET back from Google.
	return { ...sessionCookieOptions(url), maxAge: OAUTH_MAX_AGE };
}

export function clearSessionCookieHeader(url: URL): string {
	const secure = url.protocol === 'https:' ? '; Secure' : '';
	return `${SESSION_COOKIE}=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax${secure}`;
}

export function isApiPath(pathname: string): boolean {
	const path = logicalPath(pathname);
	return path === '/api' || path.startsWith('/api/');
}

/** Built assets and root files. App routes, including sign-in, are not static. */
export function isStaticAsset(pathname: string): boolean {
	const path = logicalPath(pathname);
	if (path.startsWith('/_app/') || path.startsWith('/.well-known/')) return true;
	return /^\/[^/]+\.(svg|png|ico|webp|txt|webmanifest|gif|jpe?g)$/i.test(path);
}

/** The public site pages and the apex's 404 page. They render without a session and make no API call. */
const SITE_PATHS = ['/about', '/privacy', '/terms', '/not-found'] as const;

export function isSitePath(pathname: string): boolean {
	return (SITE_PATHS as readonly string[]).includes(logicalPath(pathname));
}

export function isPublicPath(pathname: string): boolean {
	const path = logicalPath(pathname);
	// Safety net: the hook returns earlier for site paths and never reaches the auth gate.
	if (isSitePath(path)) return true;
	if (path === '/signin' || path.startsWith('/signin/')) return true;
	if (path === '/theme' || path.startsWith('/theme/')) return true;
	if (path === '/auth/google/callback') return true;
	return isStaticAsset(path);
}

export function needsNoStore(pathname: string): boolean {
	return !isStaticAsset(pathname);
}

export function parseOauthCookie(raw: string | undefined): { state: string; next: string } | null {
	if (!raw || raw.length > 3000) return null;
	let body: unknown;
	try {
		body = JSON.parse(raw);
	} catch {
		return null;
	}
	if (!body || typeof body !== 'object' || Array.isArray(body)) return null;
	const record = body as Record<string, unknown>;
	if (typeof record.state !== 'string' || typeof record.next !== 'string') return null;
	if (record.state.length < 1 || record.state.length > 512 || !/^[\x21-\x7E]+$/.test(record.state)) return null;
	return { state: record.state, next: safeNext(record.next) };
}

export function clearSession(event: {
	url: URL;
	cookies: { delete: (name: string, options: SessionCookieOptions) => void };
}): void {
	event.cookies.delete(SESSION_COOKIE, sessionCookieOptions(event.url));
}
