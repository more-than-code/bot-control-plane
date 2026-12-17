/**
 * The value-request fill page (api-v1 v1.28, spec-env-request-value §3.3). An agent asked for an env
 * value; the person who asked fills it here. The value goes from this form to the API and nowhere
 * else: it is never in page data, `form`, a URL, or a log.
 */
import { GENERATE_KINDS, isGenerateKind, PASSWORD_LENGTH, type GenerateKind } from '$lib/env-generate';
import { boundedText, isRequestId, isRequestState, requestView, UUID, type RequestState, type RequestView } from '$lib/request-shape';

const SET_NAME = /^[a-z0-9][a-z0-9-]{0,47}$/;
/** An entry-private set (api-v1 v1.33 item 6): `@` and the entry's name. */
const PRIVATE_SET_NAME = /^@[a-z0-9][a-z0-9-]{0,47}$/;
const ENV_KEY = /^[A-Z_][A-Z0-9_]{0,63}$/;
export type FillState = RequestState;

export type FillRequest = {
	request_id: string;
	project_id: string;
	project_name: string;
	set: string;
	key: string;
	state: FillState;
	expires_at: string;
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	/** Filling replaces a stored secret value (api-v1 v1.33 item 3). Missing (an older API) is false. */
	replace: boolean;
	/** The entry of a private set `@<entry>` (v1.33 item 6), as the API names it. Missing or malformed is ''. */
	entry: string;
	/**
	 * The kind the page opens on (api-v1 v1.78): the agent asked for a generated value. Null when it did not, or the
	 * answer is malformed (the page then opens on Type or paste, as before).
	 */
	generate: FillGenerate | null;
};

export type FillGenerate = { kind: GenerateKind; length?: number };

/** What the page shows: the form, or one problem with no form. `error` is a load failure: its message only. */
export type FillView = RequestView;

export const FILL_TEXT = {
	used: 'This request was already used. You can close this tab.',
	expired: 'This request has expired. Ask the agent for a new one.',
	missing: 'This request was not found. It belongs to the account that asked for it, so sign in as that person. You must also still be an owner or admin of the project.',
	invalid: 'This link is not valid. Check that you copied all of it.',
	saved: 'Saved. You can close this tab.',
	// api-v1 v1.78: the agent asked for a generated value; the page opens on Generate.
	generateAsked: 'The agent asked Deploybot to generate this value. Save, then copy it once if another system needs it.',
	copyOnce: 'Copy it now if another system needs the same value.',
	replaceNote: "Saving replaces the current value. The old value can't be recovered.",
	declined: 'Declined. The agent will see that you declined. You can close this tab.',
	unexpected: 'The API returned an unexpected response.',
	noValue: 'Enter a value, or choose Generate.',
	// api-v1 v1.39 item 3: env values refuse line breaks (v1.6 item 8), so a key file goes through a file request.
	lineBreak:
		'This value has line breaks, which env values cannot hold. For a key file such as a PEM, ask the agent to use a file request (request_file) instead.',
	lineBreakHint: 'One line only.',
	safety: "The value goes straight to Deploybot and is stored encrypted. The agent never sees it."
} as const;

export const isValueRequestId = isRequestId;

const text = boundedText;

/** `GET /v1/value-requests/{id}/fill`. Anything unexpected is null (fail closed). */
export function parseFillRequest(payload: unknown, id: string): FillRequest | null {
	if (!payload || typeof payload !== 'object' || Array.isArray(payload)) return null;
	const record = payload as Record<string, unknown>;
	const project_id = text(record, 'project_id', 36);
	const project_name = text(record, 'project_name', 200);
	const set = text(record, 'set', 49);
	const key = text(record, 'key', 64);
	const state = text(record, 'state', 16);
	const expires_at = text(record, 'expires_at', 64);
	const reason = text(record, 'reason', 1000);
	if (record.request_id !== id || !project_id || !UUID.test(project_id) || project_name == null) return null;
	if (!set || !(SET_NAME.test(set) || PRIVATE_SET_NAME.test(set)) || !key || !ENV_KEY.test(key) || !expires_at || reason == null) return null;
	if (!isRequestState(state)) return null;
	const replace = record.replace === true;
	const entryName = text(record, 'entry', 48);
	const entry = entryName != null && SET_NAME.test(entryName) ? entryName : '';
	return { request_id: id, project_id, project_name, set, key, state, expires_at, reason, replace, entry, generate: parseFillGenerate(record.generate) };
}

/** The request's `generate` (api-v1 v1.78): a known kind, and a length only for a password, 16–64. */
export function parseFillGenerate(value: unknown): FillGenerate | null {
	if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
	const record = value as Record<string, unknown>;
	const kind = typeof record.kind === 'string' ? record.kind : '';
	if (!isGenerateKind(kind)) return null;
	const length = record.length;
	if (length == null) return { kind };
	if (kind !== 'password' || typeof length !== 'number' || !Number.isInteger(length) || length < 16 || length > 64) return null;
	return { kind, length };
}

/**
 * What the page names the request's place by: a shared env set by its name, an entry-private set `@<entry>`
 * (api-v1 v1.33 item 6) by its entry.
 */
export function fillSubject(set: string, entry = ''): { label: 'Env set' | 'Entry'; name: string } {
	if (entry !== '') return { label: 'Entry', name: entry };
	return PRIVATE_SET_NAME.test(set) ? { label: 'Entry', name: set.slice(1) } : { label: 'Env set', name: set };
}

/** The view for a loaded request. */
export const fillView = requestView;

export type FillSource = 'value' | 'generate';

export type FillBody = { value: string } | { generate: { kind: GenerateKind; length?: number } };

/**
 * The fill body from the posted form: `source` is `value` (with `value`) or `generate` (with `kind`).
 * A typed value is sent as typed; the API checks its rules and never echoes it.
 */
export function fillBody(source: string, value: string, kind: string, length = ''): { ok: true; body: FillBody } | { ok: false; message: string } {
	if (source === 'generate') {
		if (!isGenerateKind(kind)) return { ok: false, message: `Choose ${GENERATE_KINDS.join(', ')}.` };
		// The length the agent asked for (api-v1 v1.78), else the console's own.
		const asked = Number(length);
		const chars = Number.isInteger(asked) && asked >= 16 && asked <= 64 ? asked : PASSWORD_LENGTH;
		return { ok: true, body: { generate: kind === 'password' ? { kind, length: chars } : { kind } } };
	}
	if (value === '') return { ok: false, message: FILL_TEXT.noValue };
	if (lineBreakCheck(value).block) return { ok: false, message: FILL_TEXT.lineBreak };
	return { ok: true, body: { value } };
}

/**
 * The one line-break decision for the value field (api-v1 v1.6 item 8, v1.39 item 3): `block` when the text has a
 * line break (\n, \r\n or a lone \r). fillBody checks a posted value with it, and the page checks pasted and
 * dropped text before it reaches the field, because a one-line input would drop the breaks and post a broken value.
 */
export function lineBreakCheck(text: string | null | undefined): { block: boolean } {
	return { block: /[\r\n]/.test(text ?? '') };
}

/** Replace a typed value in a message, should one ever come back. */
export function withoutValue(message: string, value: string): string {
	return value === '' ? message : message.split(value).join('[redacted]');
}
