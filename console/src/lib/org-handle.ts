import { ApiError } from './api-envelope';

/** Unique organization names (api-v1 v1.85, docs/spec-org-names.md): the kit's `HandleField` words the refusals. */

/** A refusal of the unique name, in the API's envelope form, for `HandleField`'s `error`. */
export type HandleRefusal = { code: string; payload: unknown };

/** Codes that are about the name itself. Others, such as a lost connection, are the form's message. */
const HANDLE_CODES = new Set(['invalid_input', 'name_unavailable', 'rename_too_soon', 'rate_limited']);

export function handleRefusal(err: unknown): HandleRefusal | null {
	return err instanceof ApiError && HANDLE_CODES.has(err.code) ? { code: err.code, payload: err.payload } : null;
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
