/**
 * The copy page (api-v1 v1.90, docs/spec-secret-copy.md). An agent asked to copy named values from one project's env
 * set to another's; the person who asked reviews the names here and approves with a passkey. The page data holds names
 * and states only: no value ever reaches the browser. Anything unexpected in it fails closed (null).
 */
import { t, type TextKey } from '$lib/i18n';
import type { PasskeyStatus } from '$lib/passkey';
import { boundedText, isRequestId, UUID } from '$lib/request-shape';

/** The API takes at most 16 keys in one request. */
const KEYS_MAX = 16;
const KEY_STATES = ['proposed', 'copied', 'skipped'] as const;
const STATES = ['pending', 'approved', 'declined', 'expired'] as const;
const WHYS = ['source_missing', 'target_has_value'] as const;

export type CopyState = (typeof STATES)[number];

export type CopyKey = {
	from: string;
	/** The name it gets in the target set; unique in a request. */
	to: string;
	state: (typeof KEY_STATES)[number];
	can_copy: boolean;
	why: (typeof WHYS)[number] | null;
};

export type CopyRequest = {
	state: CopyState;
	from: { project_id: string; project_name: string; set: string };
	to: { project_id: string; project_name: string; set: string };
	org_name: string;
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	expires_at: string;
	keys: CopyKey[];
};

/** What the page shows: the keys with Approve, the outcome, or one problem. */
export type CopyView = 'form' | 'approved' | 'declined' | 'expired' | 'missing' | 'invalid' | 'error';

/** The page's own sentences, as text keys: the page and the actions say them with `t()`, a load never does. */
export const COPY_TEXT = {
	approved: 'envcopy_used',
	declined: 'envcopy_was_declined',
	declinedNow: 'envcopy_declined_now',
	expired: 'setup_expired',
	missing: 'envcopy_missing',
	invalid: 'req_invalid',
	safety: 'envcopy_safety'
} as const satisfies Record<string, TextKey>;

function oneOf<T extends string>(values: readonly T[], value: unknown): T | null {
	return values.find((item) => item === value) ?? null;
}

function record(value: unknown): Record<string, unknown> | null {
	return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
}

function placeOf(value: unknown, name: string | null): CopyRequest['from'] | null {
	const rec = record(value);
	const project_id = rec && boundedText(rec, 'project_id', 36);
	const set = rec && boundedText(rec, 'set', 64);
	return project_id && UUID.test(project_id) && set && name ? { project_id, project_name: name, set } : null;
}

function keyOf(value: unknown): CopyKey | null {
	const rec = record(value);
	if (!rec) return null;
	const from = boundedText(rec, 'from', 64);
	const to = boundedText(rec, 'to', 64);
	const state = oneOf(KEY_STATES, rec.state);
	const why = oneOf(WHYS, rec.why);
	// A key that cannot be copied must say why.
	if (!from || !to || !state || typeof rec.can_copy !== 'boolean' || (!rec.can_copy && !why)) return null;
	return { from, to, state, can_copy: rec.can_copy, why: rec.can_copy ? null : why };
}

/** `GET /v1/copy-requests/{id}/page`, checked; null when it does not fit the contract. */
export function parseCopyRequest(payload: unknown): CopyRequest | null {
	const rec = record(payload);
	if (!rec || !Array.isArray(rec.keys) || rec.keys.length < 1 || rec.keys.length > KEYS_MAX) return null;
	const state = oneOf(STATES, rec.state);
	const from = placeOf(rec.from, boundedText(rec, 'from_project_name', 200));
	const to = placeOf(rec.to, boundedText(rec, 'to_project_name', 200));
	const org_name = boundedText(rec, 'org_name', 200);
	const reason = boundedText(rec, 'reason', 200);
	const expires_at = boundedText(rec, 'expires_at', 64);
	const keys = rec.keys.map(keyOf).filter((key) => key != null);
	if (!state || !from || !to || org_name == null || reason == null || !expires_at || Number.isNaN(Date.parse(expires_at))) return null;
	if (keys.length !== rec.keys.length || new Set(keys.map((key) => key.to)).size !== keys.length) return null;
	return { state, from, to, org_name, reason, expires_at, keys };
}

export function copyView(state: CopyState): CopyView {
	return state === 'pending' ? 'form' : state;
}

/** Copy requests use the shared request id rule (an id, or a handle from the Requests page). */
export const isCopyRequestId = isRequestId;

export function copyTitle(request: CopyRequest): string {
	return t('envcopy_title_from', { count: request.keys.length, source: request.from.project_name, target: request.to.project_name });
}

/** Why a key cannot be copied now, or null. */
export function blockedText(key: CopyKey, request: CopyRequest): string | null {
	if (key.why === 'source_missing') return t('envcopy_source_missing', { project: request.from.project_name });
	if (key.why === 'target_has_value') return t('envcopy_target_has_value', { key: key.to, project: request.to.project_name });
	return null;
}

/** The passkey step before Approve: none, a check, a first passkey, or a browser that cannot do either. */
export type PasskeyNeed = 'none' | 'check' | 'add' | 'unsupported';

export function passkeyNeed(status: Pick<PasskeyStatus, 'passkeys' | 'checked_until'>, supported: boolean, now: number = Date.now()): PasskeyNeed {
	if (status.checked_until != null && Date.parse(status.checked_until) > now) return 'none';
	if (!supported) return 'unsupported';
	return status.passkeys.length > 0 ? 'check' : 'add';
}
