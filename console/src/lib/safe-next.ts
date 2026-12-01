import { isInviteToken } from './validate';

// Where to go after sign-in, shared by the browser and the Node console (moved from lib/server/session.ts,
// spec-console-embedded §4.4). The API's own copy is safeNext in api/internal/api/console.go.

const CONTROL = /[\u0000-\u001F\u007F\\]/;
const DANGEROUS_ENCODING = /%2f|%5c|%00|%09|%0a|%0d/i;

export function logicalPath(pathname: string): string {
	let path = pathname;
	if (path.endsWith('/__data.json')) path = path.slice(0, -'/__data.json'.length);
	else if (path.endsWith('.html__data.json')) path = path.slice(0, -'.html__data.json'.length) + '.html';
	else if (path.endsWith('/__route.js')) path = path.slice(0, -'/__route.js'.length);
	return path === '' ? '/' : path;
}

/**
 * Same-origin relative path only. Rejects protocol-relative URLs, backslash
 * host tricks, and encoded slashes that browsers may treat as `//`.
 */
export function safeNext(value: string | null | undefined, fallback = '/projects'): string {
	if (typeof value !== 'string') return fallback;
	const trimmed = value.trim();
	if (!trimmed || trimmed.length > 2048) return fallback;
	if (!trimmed.startsWith('/') || trimmed.startsWith('//')) return fallback;
	if (CONTROL.test(trimmed)) return fallback;

	const decoded = decodeNext(trimmed);
	if (!decoded) return fallback;

	let url: URL;
	let raw: URL;
	try {
		url = new URL(decoded, 'http://localhost');
		raw = new URL(trimmed, 'http://localhost');
	} catch {
		return fallback;
	}
	if (url.origin !== 'http://localhost' || raw.origin !== 'http://localhost') return fallback;
	if (url.username || url.password || raw.username || raw.password) return fallback;
	if (!url.pathname.startsWith('/') || url.pathname.startsWith('//') || url.pathname.includes('\\')) return fallback;
	if (isBlockedNext(url.pathname)) return fallback;
	if (!acceptedInviteNext(url)) return fallback;
	return url.pathname + url.search;
}

/** `/invite/<token>` is allowed only as that one segment. Other paths are unchanged. */
function acceptedInviteNext(url: URL): boolean {
	const path = url.pathname;
	if (path !== '/invite' && !path.startsWith('/invite/')) return true;
	if (url.search !== '' || url.hash !== '') return false;
	return isInviteToken(path.slice('/invite/'.length));
}

function decodeNext(value: string): string | null {
	let decoded: string;
	try {
		decoded = decodeURIComponent(value);
	} catch {
		return null;
	}
	if (DANGEROUS_ENCODING.test(decoded)) {
		try {
			decoded = decodeURIComponent(decoded);
		} catch {
			return null;
		}
	}
	if (!decoded.startsWith('/') || decoded.startsWith('//') || CONTROL.test(decoded)) return null;
	return decoded;
}

function isBlockedNext(pathname: string): boolean {
	return (
		pathname === '/signin' ||
		pathname.startsWith('/signin/') ||
		pathname === '/signout' ||
		pathname.startsWith('/signout/') ||
		pathname.startsWith('/auth/')
	);
}

export function signinLocation(url: URL): string {
	const next = safeNext(`${logicalPath(url.pathname)}${url.search}`);
	return `/signin?next=${encodeURIComponent(next)}`;
}
