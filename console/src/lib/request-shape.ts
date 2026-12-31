/**
 * Shapes shared by the request fill pages: `/fill/[id]` (value requests, api-v1 v1.28) and
 * `/fill-file/[id]` (file requests, v1.30). An agent asked; the person who asked answers here.
 */

/** The 43-character base64url id the API mints for every request type. */
const REQUEST_ID = /^[A-Za-z0-9_-]{43}$/;
/**
 * A handle (api-v1 v1.33 item 8): `h-` and the stored SHA-256 of the id, 64 lowercase hex. The `/requests` page links
 * by it; the API answers it for the request's own signed-in user only. It is passed to the API unchanged.
 */
const REQUEST_HANDLE = /^h-[0-9a-f]{64}$/;

export const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** Pending, declined, withdrawn (the agent took its link back, api-v1 v1.148) and expired are shared; `filled` is the done state of value and file requests. */
export const REQUEST_STATES = ['pending', 'filled', 'declined', 'withdrawn', 'expired'] as const;

/** The API's refusal of an answer to a link that the agent took back meanwhile (`ErrRequestWithdrawn` there). */
export const WITHDRAWN_MESSAGE = 'Your AI agent took this link back before you answered. Nothing was changed.';

export type RequestState = (typeof REQUEST_STATES)[number];

/** What a fill page shows: the form, or one problem with no form. `error` is a load failure: its message only. */
export type RequestView = 'form' | 'used' | 'withdrawn' | 'expired' | 'missing' | 'invalid' | 'error';

/** A request id or a handle (`h-` + 64 hex): what a fill, file or connect page accepts in its path. */
export function isRequestId(value: unknown): value is string {
	return typeof value === 'string' && (REQUEST_ID.test(value) || REQUEST_HANDLE.test(value));
}

/** A bare handle (64 lowercase hex), as `GET /v1/me/requests` sends it. */
export function isRequestHandle(value: unknown): value is string {
	return typeof value === 'string' && REQUEST_HANDLE.test(`h-${value}`);
}

export function isRequestState(value: unknown): value is RequestState {
	return typeof value === 'string' && (REQUEST_STATES as readonly string[]).includes(value);
}

/** A string field of at most max characters, or null. */
export function boundedText(record: Record<string, unknown>, key: string, max: number): string | null {
	const value = record[key];
	return typeof value === 'string' && value.length <= max ? value : null;
}

/** The longest name the API stores, in characters. */
const NAME_MAX = 80;

/** Double quotation marks and what looks like one: they would end the marks the page puts around a name. */
const QUOTES = /["“”„‟«»「」『』｢｣〝〞〟＂″‶❝❞]/gu;

/** Control, format (direction-changing, zero-width) and separator characters, except the joiner inside an emoji. */
const UNSEEN = /(?!(?<=\p{Extended_Pictographic}\uFE0F?)\u200D(?=\p{Extended_Pictographic}))[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu;

/**
 * A name as an approve page shows it. A name can be chosen by the agent that asks (docs/spec-approval-effects.md,
 * "Names"), so a character that prints nothing, turns the line around or closes the quotation marks around the name shows as
 * its code, and a name is cut at a length.
 */
export function visibleName(name: string): string {
	const points = [...name];
	const cut = points.length > NAME_MAX ? `${points.slice(0, NAME_MAX).join('')}…` : name;
	const code = (char: string) => `U+${(char.codePointAt(0) ?? 0).toString(16).toUpperCase().padStart(4, '0')}`;
	return cut.replace(UNSEEN, code).replace(QUOTES, code);
}

/** A name field of at most 200 characters, as an approve page shows it, or null. */
export function nameField(record: Record<string, unknown>, key: string): string | null {
	const name = boundedText(record, key, 200);
	return name == null ? null : visibleName(name);
}

/** The view for a loaded request: pending shows the form; any done or declined state is used. */
export function requestView(state: RequestState): RequestView {
	if (state === 'pending') return 'form';
	if (state === 'expired' || state === 'withdrawn') return state;
	return 'used';
}
