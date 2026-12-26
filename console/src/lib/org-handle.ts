import { ApiError } from './api-envelope';

/** Unique organization names (api-v1 v1.85, docs/spec-org-names.md): the kit's `HandleField` words the refusals. */

/** A refusal of the unique name, in the API's envelope form, for `HandleField`'s `error`. */
export type HandleRefusal = { code: string; payload: unknown };

/** Codes that are about the name itself. Others, such as a lost connection, are the form's message. */
const HANDLE_CODES = new Set(['invalid_input', 'name_unavailable', 'rename_too_soon', 'rate_limited']);

export function handleRefusal(err: unknown): HandleRefusal | null {
	return err instanceof ApiError && HANDLE_CODES.has(err.code) ? { code: err.code, payload: err.payload } : null;
}

/** The params of a link that fills in the New organization form (MCP `create_org` over its limit, DD wavu). */
const NEW_ORG_PARAM = 'org.new';
const NEW_ORG_HANDLE_PARAM = 'org.handle';

export type NewOrgDraft = { name: string; handle: string };

/** The name travels as base64url, because sign-in decodes the address it returns to (`safeNext`). "" when it is not that. */
function fromBase64Url(value: string): string {
	try {
		const bytes = Uint8Array.from(atob(value.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));
		return new TextDecoder('utf-8', { fatal: true }).decode(bytes);
	} catch {
		return '';
	}
}

/** What such a link fills in, or null. A unique name the form would refuse is replaced by the suggestion. It creates nothing. */
export function newOrgLink(params: URLSearchParams): NewOrgDraft | null {
	const name = fromBase64Url(params.get(NEW_ORG_PARAM) ?? '').trim();
	if (!name || [...name].length > 80 || /\p{Cc}/u.test(name)) return null;
	const handle = params.get(NEW_ORG_HANDLE_PARAM) ?? '';
	return { name, handle: handle.length <= 39 && /^[a-z0-9]+(-[a-z0-9]+)*$/.test(handle) ? handle : suggestHandle(name) };
}

/** The address without the link's params, so a reload does not open the form again. */
export function withoutNewOrgLink(url: URL): URL {
	const next = new URL(url);
	next.searchParams.delete(NEW_ORG_PARAM);
	next.searchParams.delete(NEW_ORG_HANDLE_PARAM);
	return next;
}

/** A unique name made from the free-text one, or "" when that has no Latin letter ("微软"). The person may change it. */
export function suggestHandle(name: string): string {
	const words = name
		.normalize('NFKD')
		.replace(/\p{M}/gu, '')
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, '-');
	return /[a-z]/.test(words) ? words.replace(/^-/, '').slice(0, 39).replace(/-$/, '') : '';
}
