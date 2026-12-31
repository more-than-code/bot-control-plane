/**
 * The value-request fill page (api-v1 v1.28, spec-env-request-value §3.3). An agent asked for an env
 * value; the person who asked fills it here. The value goes from this form to the API and nowhere
 * else: it is never in page data, `form`, a URL, or a log.
 */
import { GENERATE_KINDS, isGenerateKind, PASSWORD_LENGTH, type GenerateKind } from '$lib/env-generate';
import { t, type TextKey } from '$lib/i18n';
import { boundedText, isRequestId, isRequestState, nameField, requestView, UUID, type RequestState, type RequestView } from '$lib/request-shape';

const SET_NAME = /^[a-z0-9][a-z0-9-]{0,47}$/;
/** An entry-private set (api-v1 v1.33 item 6): `@` and the entry's name. */
const PRIVATE_SET_NAME = /^@[a-z0-9][a-z0-9-]{0,47}$/;
const ENV_KEY = /^[A-Z_][A-Z0-9_]{0,63}$/;
export type FillState = RequestState;

/** One value a request asks for. */
export type FillValue = { key: string; plain: boolean; replace: boolean; generate: FillGenerate | null };

export type FillRequest = {
	request_id: string;
	project_id: string;
	project_name: string;
	set: string;
	/** '' when the request asks for several values: `values` names them. */
	key: string;
	/** Every value the request asks for, in the agent's order: one, or several (api-v1 v1.147). */
	values: FillValue[];
	state: FillState;
	expires_at: string;
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	/**
	 * The value is saved as readable text, not as a secret (api-v1 v1.128). The agent asked for it; the page only says so.
	 * For an entry's own `env`, `set` is '' and `entry` names the entry. Missing (an older API) is false.
	 */
	plain: boolean;
	/** Filling replaces a stored value (api-v1 v1.33 item 3; a plain one since v1.128). Missing (an older API) is false. */
	replace: boolean;
	/** The entry of a private set `@<entry>` (v1.33 item 6) or of a plain value, as the API names it. Missing or malformed is ''. */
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

/** The page's own sentences, as text keys: the page and the actions say them with `t()`, a load never does. */
export const FILL_TEXT = {
	used: 'req_used',
	withdrawn: 'req_withdrawn',
	expired: 'req_expired',
	missing: 'req_missing',
	invalid: 'req_invalid',
	saved: 'req_saved',
	// api-v1 v1.78: the agent asked for a generated value; the page opens on Generate.
	generateAsked: 'fill_generate_asked',
	copyOnce: 'fill_copy_once',
	replaceNote: 'fill_replace_note',
	declined: 'req_declined',
	noValue: 'fill_no_value',
	noPlainValue: 'fill_no_plain_value',
	// api-v1 v1.128: the two answers to a plain save that leave the request open.
	looksSecret: 'fill_looks_secret',
	entryChanged: 'fill_entry_changed',
	// api-v1 v1.39 item 3: env values refuse line breaks (v1.6 item 8), so a key file goes through a file request.
	lineBreak: 'fill_line_break',
	lineBreakHint: 'fill_line_break_hint',
	safety: 'fill_safety'
} as const satisfies Record<string, TextKey>;

export const isValueRequestId = isRequestId;

const text = boundedText;

/** `GET /v1/value-requests/{id}/fill`. Anything unexpected is null (fail closed). */
export function parseFillRequest(payload: unknown, id: string): FillRequest | null {
	if (!payload || typeof payload !== 'object' || Array.isArray(payload)) return null;
	const record = payload as Record<string, unknown>;
	const project_id = text(record, 'project_id', 36);
	const project_name = nameField(record, 'project_name');
	const set = text(record, 'set', 49);
	const key = text(record, 'key', 64);
	const state = text(record, 'state', 16);
	const expires_at = text(record, 'expires_at', 64);
	const reason = text(record, 'reason', 1000);
	if (record.request_id !== id || !project_id || !UUID.test(project_id) || project_name == null) return null;
	// Fail closed: a plain request read as a secret one would promise an encryption that does not happen.
	if (record.plain != null && typeof record.plain !== 'boolean') return null;
	const plain = record.plain === true;
	const entryName = text(record, 'entry', 48);
	const entry = entryName != null && SET_NAME.test(entryName) ? entryName : '';
	const several = parseSeveral(record.values);
	if (several == null) return null;
	const readable = plain || several.some((value) => value.plain);
	const placed = readable ? (set === '' ? entry !== '' : set != null && SET_NAME.test(set)) : set != null && (SET_NAME.test(set) || PRIVATE_SET_NAME.test(set));
	if (set == null || !placed || key == null || (several.length > 0 ? key !== '' : !ENV_KEY.test(key)) || !expires_at || reason == null) return null;
	if (!isRequestState(state)) return null;
	const replace = record.replace === true;
	const generate = plain ? null : parseFillGenerate(record.generate);
	const values = several.length > 0 ? several : [{ key, plain, replace, generate }];
	return { request_id: id, project_id, project_name, set, key, values, state, expires_at, reason, plain, replace, entry, generate };
}

/**
 * The `values` of a request for several (api-v1 v1.147). Empty for one key, which the older fields describe, and for an
 * older API. Null when it can't be trusted: a value read as secret by mistake would promise an encryption that does not happen.
 */
function parseSeveral(value: unknown): FillValue[] | null {
	if (value == null) return [];
	if (!Array.isArray(value)) return null;
	const out: FillValue[] = [];
	for (const item of value) {
		if (!item || typeof item !== 'object') return null;
		const { key, plain, replace, generate } = item as Record<string, unknown>;
		if (typeof key !== 'string' || !ENV_KEY.test(key) || typeof plain !== 'boolean' || out.some((other) => other.key === key)) return null;
		out.push({ key, plain, replace: replace === true, generate: plain ? null : parseFillGenerate(generate) });
	}
	return out.length > 1 ? out : [];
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

/** How the page names a request's place, before and after the save. */
type FillSubject = { label: TextKey; name: string; /** Who gets the value, and where it is kept. */ place: TextKey; saved: TextKey; view: TextKey; /** The same three for several values. */ several: { place: TextKey; saved: TextKey; view: TextKey } };

const SHARED_SET = { label: 'fill_env_set', place: 'fill_place_set', saved: 'fill_saved_set', view: 'fill_view_set', several: { place: 'fill_places_set', saved: 'fill_saved_values_set', view: 'fill_view_values_set' } } as const satisfies Omit<FillSubject, 'name'>;
const ONE_ENTRY = { label: 'fill_entry', place: 'fill_place_entry', saved: 'fill_saved_entry', view: 'fill_view_entry', several: { place: 'fill_places_entry', saved: 'fill_saved_values_entry', view: 'fill_view_values_entry' } } as const satisfies Omit<FillSubject, 'name'>;

/**
 * What the page names the request's place by: a shared env set by its name, an entry-private set `@<entry>`
 * (api-v1 v1.33 item 6) and an entry's plain value (v1.128, no set) by its entry.
 */
export function fillSubject(set: string, entry = ''): FillSubject {
	if (entry !== '') return { ...ONE_ENTRY, name: entry };
	return PRIVATE_SET_NAME.test(set) ? { ...ONE_ENTRY, name: set.slice(1) } : { ...SHARED_SET, name: set };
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
		if (!isGenerateKind(kind)) return { ok: false, message: t('fill_choose_kind', { kinds: GENERATE_KINDS.join(', ') }) };
		// The length the agent asked for (api-v1 v1.78), else the console's own.
		const asked = Number(length);
		const chars = Number.isInteger(asked) && asked >= 16 && asked <= 64 ? asked : PASSWORD_LENGTH;
		return { ok: true, body: { generate: kind === 'password' ? { kind, length: chars } : { kind } } };
	}
	if (value === '') return { ok: false, message: t(FILL_TEXT.noValue) };
	if (lineBreakCheck(value).block) return { ok: false, message: t(FILL_TEXT.lineBreak) };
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

/** The page's own words for an answer to a plain save that leaves the request open (api-v1 v1.128), or null for any other. */
export function plainRefusal(message: string): TextKey | null {
	if (message.startsWith('this looks like a secret')) return FILL_TEXT.looksSecret;
	return message === 'the entry changed; save again' ? FILL_TEXT.entryChanged : null;
}

/** The names of one value's fields in the form of several (api-v1 v1.147); the form also posts each key as `key`, in order. */
export function fillField(part: 'plain' | 'source' | 'value' | 'kind' | 'length', key: string): string {
	return `${part}.${key}`;
}

/** What a refused save of several values says: `message` at the top, and at each marked field its own text ('' for none). */
export type FillMarks = { message: string; fields: Record<string, string> };

/** Every value of the posted form, or the fields to correct before anything is sent. */
export function fillValues(field: (name: string) => string, keys: readonly string[]): { ok: true; values: Array<{ key: string } & FillBody> } | { ok: false; marks: FillMarks } {
	const values: Array<{ key: string } & FillBody> = [];
	const fields: Record<string, string> = {};
	for (const key of keys) {
		const get = (part: Parameters<typeof fillField>[0]) => field(fillField(part, key));
		if (get('plain') === '1' && get('value') === '') {
			fields[key] = t(FILL_TEXT.noPlainValue);
			continue;
		}
		const parsed = fillBody(get('source'), get('value'), get('kind'), get('length'));
		if (parsed.ok) values.push({ key, ...parsed.body });
		else fields[key] = parsed.message;
	}
	return Object.keys(fields).length === 0 ? { ok: true, values } : { ok: false, marks: { message: t('fill_check_fields'), fields } };
}

/**
 * Where a refusal of one of several values shows (api-v1 v1.147): the API names the key, and its message starts with it.
 * Null when it names none of them. The same text in a plain and a secret field marks both fields the
 * message names (the API also finds a secret inside a longer plain value), and every other field with that same text.
 */
export function fillMarks(message: string, key: unknown, sent: ReadonlyArray<{ key: string } & FillBody>): FillMarks | null {
	const refused = sent.find((item) => item.key === key);
	if (!refused) return null;
	if (message.includes(' hold the same text, and ') && 'value' in refused) {
		const same = sent.filter(
			(item) => 'value' in item && (item.value === refused.value || message.startsWith(`${refused.key} and ${item.key} hold `))
		);
		// The first one gets the focus, so it says why.
		return { message: t('fill_check_fields'), fields: Object.fromEntries(same.map((item, i) => [item.key, i === 0 ? t('fill_same_text') : ''])) };
	}
	const own = message.startsWith(`${refused.key}: `) ? message.slice(refused.key.length + 2) : message;
	const words = plainRefusal(own);
	return { message: t('fill_check_fields'), fields: { [refused.key]: words ? t(words) : withoutValues(own, sent) } };
}

/** The same for several values, the longest first, so that one inside another leaves nothing of it. */
export function withoutValues(message: string, sent: ReadonlyArray<FillBody>): string {
	const typed = sent.flatMap((item) => ('value' in item ? [item.value] : []));
	return typed.sort((a, b) => b.length - a.length).reduce(withoutValue, message);
}

/** Replace a typed value in a message, should one ever come back. */
export function withoutValue(message: string, value: string): string {
	return value === '' ? message : message.split(value).join('[redacted]');
}
