// Input checks (moved from lib/server, spec-console-embedded §4.4).
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const CONTROL = /[\u0000-\u001F\u007F]/;
const USER_CODE_ALPHABET = 'BCDFGHJKLMNPQRSTVWXZ';

export function isUuid(value: string): boolean {
	return UUID.test(value);
}

export function isSessionToken(value: unknown): value is string {
	return (
		typeof value === 'string' &&
		value.length >= 16 &&
		value.length <= 3500 &&
		/^[\x21-\x7E]+$/.test(value) &&
		!value.includes(';') &&
		!value.includes('\\')
	);
}

export function normalizeUserCode(value: string | null | undefined): string | null {
	if (!value) return null;
	const compact = value.trim().toUpperCase().replaceAll('-', '');
	if (compact.length !== 8) return null;
	for (const char of compact) {
		if (!USER_CODE_ALPHABET.includes(char)) return null;
	}
	return `${compact.slice(0, 4)}-${compact.slice(4)}`;
}

export function cleanName(value: string): string | null {
	const name = value.trim();
	if (name.length < 1 || name.length > 80 || CONTROL.test(name)) return null;
	return name;
}

/** Person-set service name. 1–64 printable characters after trim. */
export function cleanDisplayName(value: string): string | null {
	const name = value.trim();
	if (name.length < 1 || name.length > 64 || CONTROL.test(name)) return null;
	return name;
}

export function cleanEmail(value: string): string | null {
	const email = value.trim();
	if (email.length < 3 || email.length > 254 || CONTROL.test(email)) return null;
	if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) return null;
	return email;
}

export function cleanRole(value: string): 'admin' | 'viewer' | null {
	if (value === 'admin' || value === 'viewer') return value;
	return null;
}

export function isHttpsUrl(value: unknown): value is string {
	if (typeof value !== 'string' || value.length < 8 || value.length > 4096 || CONTROL.test(value)) return false;
	try {
		const url = new URL(value);
		return url.protocol === 'https:' && !url.username && !url.password;
	} catch {
		return false;
	}
}

/** 256-bit unpadded base64url. One path segment, nothing else. */
const INVITE_TOKEN = /^[A-Za-z0-9_-]{43}$/;

export function isInviteToken(value: unknown): value is string {
	return typeof value === 'string' && INVITE_TOKEN.test(value);
}

/**
 * Shareable invite link from the API. The origin must be this console's origin
 * and the path must be exactly `/invite/<token>`. A foreign host, an http/https
 * mismatch, javascript:, userinfo, and a mismatched path are refused.
 */
export function acceptedInviteUrl(token: string, raw: unknown, origin: string): string | null {
	if (!isInviteToken(token)) return null;
	if (typeof origin !== 'string' || origin.length === 0 || origin.length > 2048 || CONTROL.test(origin)) return null;
	if (typeof raw !== 'string' || raw.length < 8 || raw.length > 2048 || CONTROL.test(raw)) return null;
	if (raw !== raw.trim()) return null;
	let url: URL;
	let expected: URL;
	try {
		url = new URL(raw);
		expected = new URL(origin);
	} catch {
		return null;
	}
	if (expected.origin !== origin || expected.pathname !== '/' || expected.search !== '' || expected.hash !== '') return null;
	if (url.username || url.password || url.hostname.length === 0) return null;
	if (url.protocol !== 'https:' && url.protocol !== 'http:') return null;
	if (url.origin !== expected.origin) return null;
	if (url.search !== '' || url.hash !== '') return null;
	if (url.pathname !== `/invite/${token}`) return null;
	return url.href;
}

/** Opaque consent id. At least 128 bits, and safe to place in one path segment. */
const OAUTH_REQUEST_ID = /^[A-Za-z0-9_-]{16,256}$/;

export function isOauthRequestId(value: unknown): value is string {
	return typeof value === 'string' && OAUTH_REQUEST_ID.test(value);
}

function isLoopbackHost(hostname: string): boolean {
	return hostname === 'localhost' || hostname === '127.0.0.1' || hostname === '::1' || hostname === '[::1]';
}

/**
 * OAuth `redirect_to` from the API. https, or http only for a loopback host
 * (RFC 8252). Returns the parsed URL, or null for javascript:, data:, a
 * non-loopback http URL, userinfo, or a value that does not parse.
 */
export function consentRedirect(value: unknown): string | null {
	if (typeof value !== 'string' || value.length < 8 || value.length > 4096 || CONTROL.test(value)) return null;
	if (value !== value.trim()) return null;
	let url: URL;
	try {
		url = new URL(value);
	} catch {
		return null;
	}
	if (url.username || url.password || url.hostname.length === 0) return null;
	if (url.protocol !== 'https:' && !(url.protocol === 'http:' && isLoopbackHost(url.hostname))) return null;
	return url.href;
}

/** Characters a server URL may use. No quotes, `$`, backticks, spaces, `?`, `#`, `%` or non-ASCII (bidi, zero-width). */
const SERVER_CHARS = /^[A-Za-z0-9._~:/\-[\]]+$/;
const SERVER_HOSTNAME = /^(?:[A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])$/;

/** A URL of `secure`, or of `loopback` on a loopback host only; no userinfo, query or fragment; plain ASCII. As given, or null. */
function plainUrl(value: string, secure: string, loopback: string): string | null {
	if (value.length === 0 || value.length > 2048 || !SERVER_CHARS.test(value)) return null;
	let url: URL;
	try {
		url = new URL(value);
	} catch {
		return null;
	}
	if (url.username || url.password || url.search || url.hash) return null;
	if (!SERVER_HOSTNAME.test(url.hostname)) return null;
	if (url.protocol !== secure && !(url.protocol === loopback && isLoopbackHost(url.hostname))) return null;
	return value;
}

/**
 * An agent server URL that is safe to put inside single quotes in a shell command and into an AI agent prompt:
 * wss://, or ws:// only for a loopback host.
 */
export function acceptedServerUrl(server: string): string | null {
	return plainUrl(server, 'wss:', 'ws:');
}

/** The MCP address (api-v1 v1.108), safe in the command people paste: https://, or http:// only for a loopback host. */
export function acceptedMcpUrl(address: string): string | null {
	return plainUrl(address, 'https:', 'http:');
}

