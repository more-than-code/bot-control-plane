/**
 * Generated env values and the show-once reveal (api-v1 v1.27 items 1–3, spec-env-generate §3.2, §3.6).
 * The API makes the value; the console sees it only in the one reveal answer, holds it in dialog state,
 * and drops it on close.
 */

import { t } from './i18n';

export const GENERATE_KINDS = ['password', 'hex', 'base64url'] as const;
export type GenerateKind = (typeof GENERATE_KINDS)[number];

/** Length of a generated password (api-v1 v1.27 item 1: 16–64, the console always sends this). */
export const PASSWORD_LENGTH = 32;

/** The kind in words: "Password, 32 characters". */
export function generateLabel(kind: GenerateKind, passwordLength: number = PASSWORD_LENGTH): string {
	return kind === 'password' ? t('value_password', { length: passwordLength }) : t(`value_${kind}`);
}

export function isGenerateKind(value: string): value is GenerateKind {
	return (GENERATE_KINDS as readonly string[]).includes(value);
}

/** `PUT …/keys/{key}` body for a generated value. A generated key is always secret. */
export function generateRequestBody(kind: GenerateKind): { generate: { kind: GenerateKind; length?: number }; is_secret: true } {
	return { generate: kind === 'password' ? { kind, length: PASSWORD_LENGTH } : { kind }, is_secret: true };
}

/** A reveal that failed without an API answer may still have used up the one-time view. */
export function revealFailedText(key: string): string {
	return t('envset_reveal_failed', { key });
}

/**
 * The reveal dialog's state. Only `shown` holds a value. `token` ties an answer to the request that
 * asked for it, so an older answer never replaces a newer one.
 */
export type RevealState =
	| { status: 'closed' }
	| { status: 'loading'; key: string; token: number }
	| { status: 'shown'; key: string; token: number; value: string }
	/** The project is protected and the passkey question was cancelled: nothing was read, and the person can try again. */
	| { status: 'passkey'; key: string; token: number }
	| { status: 'failed'; key: string; token: number; message: string };

export const REVEAL_CLOSED: RevealState = { status: 'closed' };

export function revealOpened(key: string, token: number): RevealState {
	return { status: 'loading', key, token };
}

/** While the request is out the dialog cannot be dismissed: the answer is the only copy of the value. */
export function revealCanClose(state: RevealState): boolean {
	return state.status !== 'loading';
}

/** Close, Escape or the X. Refused while loading; otherwise the value is dropped. */
export function revealClosed(state: RevealState): RevealState {
	return revealCanClose(state) ? REVEAL_CLOSED : state;
}

/**
 * Apply the reveal answer. An answer for another key or an older request, or one that arrives after the
 * dialog closed, is dropped, so a value never lands in a dialog that no longer asked for it.
 */
export function revealSettled(state: RevealState, key: string, token: number, answer: RevealAnswer): RevealState {
	if (state.status !== 'loading' || state.key !== key || state.token !== token) return state;
	if (answer.ok) return { status: 'shown', key, token, value: answer.value };
	if (answer.code === 'step_up_required') return { status: 'passkey', key, token };
	return { status: 'failed', key, token, message: answer.message };
}

/** `code` is set only for `step_up_required` (api-v1 v1.81, v1.103): the dialog asks for a passkey check. */
export type RevealAnswer = { ok: true; value: string } | { ok: false; message: string; code?: string };

/**
 * Reveal once in a protected project (api-v1 v1.103): `apiCall` leaves `/reveal` to its dialog, so the passkey question
 * is asked here, and the value is read again after a yes. The refused read showed and changed nothing.
 */
export async function revealAsking(read: () => Promise<RevealAnswer>, ask: () => Promise<boolean>): Promise<RevealAnswer> {
	const answer = await read();
	return !answer.ok && answer.code === 'step_up_required' && (await ask()) ? read() : answer;
}

/** Read the deserialized `revealEnvKey` action result. Only a success for `key` carries a value. */
export function revealAnswer(result: { type: string; data?: unknown }, key: string): RevealAnswer {
	const data = result.data != null && typeof result.data === 'object' ? (result.data as Record<string, unknown>) : null;
	if (result.type === 'success') {
		const revealed = data?.revealed;
		if (revealed != null && typeof revealed === 'object') {
			const item = revealed as Record<string, unknown>;
			if (item.key === key && typeof item.value === 'string') return { ok: true, value: item.value };
		}
		return { ok: false, message: revealFailedText(key) };
	}
	if (result.type === 'failure' && typeof data?.revealError === 'string' && data.revealError !== '') {
		// Only a missing passkey check changes what the dialog does next; other codes are just the message.
		if (data.revealCode === 'step_up_required') return { ok: false, message: data.revealError, code: 'step_up_required' };
		return { ok: false, message: data.revealError };
	}
	return { ok: false, message: revealFailedText(key) };
}

/**
 * Reveal once is offered on a secret key only while the API says its generated value is pending. Regenerate
 * (api-v1 v1.54) is offered only on a secret key whose value Deploybot generated (api-v1 v1.56): a value the person
 * entered by hand, such as a provider's API key, is changed with Edit, since a random value would destroy it.
 */
export function envRowActions(item: {
	is_secret: boolean;
	reveal_pending: boolean;
	needs_value?: boolean;
	generated?: boolean;
	can_reveal?: boolean;
}): { revealOnce: boolean; showValue: boolean; regenerate: boolean } {
	return {
		revealOnce: item.is_secret && item.reveal_pending,
		// api-v1 v1.81: a saved value again, after a passkey check; Reveal once keeps its row while pending.
		showValue: item.is_secret && !item.reveal_pending && item.needs_value !== true && item.can_reveal === true,
		regenerate: item.is_secret && item.needs_value !== true && item.generated === true
	};
}

/** A list of names as prose: "a", "a and b", "a, b and c". */
function names(list: readonly string[]): string {
	const last = list[list.length - 1] ?? '';
	return list.length <= 1 ? last : t('env_and', { list: list.slice(0, -1).join(t('common_list_separator')), last });
}

/**
 * The Regenerate confirm text (api-v1 v1.54). `usedBy` is the set's `used_by`, or undefined when the API did not
 * send it. Running copies keep the old value until they are redeployed, so the text says which entries those are.
 */
export function regenerateMessage(key: string, usedBy: readonly string[] | undefined): string {
	// v1.56: a value also set somewhere else at first start (a database user, a seed) does not follow.
	if (usedBy === undefined) return t('envset_regen_unknown', { key });
	if (usedBy.length === 0) return t('envset_regen_unused', { key });
	return t('envset_regen_used', { key, entries: names(usedBy) });
}

/** The line under a regenerated value: which entries to redeploy now, or nothing when none use it. */
export function redeployNote(usedBy: readonly string[]): string {
	return usedBy.length === 0 ? '' : t('envset_regen_redeploy', { entries: names(usedBy) });
}

/** A regenerate whose answer was lost may have made a new value: the row shows Reveal once if so. */
export function regenerateFailedText(key: string): string {
	return t('envset_regen_failed', { key });
}

export type RegenerateAnswer = { ok: true; value: string; usedBy: string[] } | { ok: false; message: string };

/**
 * Read the deserialized `regenerateEnvKey` or `regeneratePrivateKey` action result. Only a success for `key` carries
 * a value. A failure answer's `regenerateError` names the key only.
 */
export function regenerateAnswer(result: { type: string; data?: unknown }, key: string): RegenerateAnswer {
	const data = result.data != null && typeof result.data === 'object' ? (result.data as Record<string, unknown>) : null;
	if (result.type === 'success') {
		const done = data?.regenerated;
		if (done != null && typeof done === 'object') {
			const item = done as Record<string, unknown>;
			if (item.key === key && typeof item.value === 'string') {
				const usedBy = Array.isArray(item.used_by) ? item.used_by.filter((name): name is string => typeof name === 'string') : [];
				return { ok: true, value: item.value, usedBy };
			}
		}
		return { ok: false, message: regenerateFailedText(key) };
	}
	if (result.type === 'failure' && typeof data?.regenerateError === 'string' && data.regenerateError !== '') {
		return { ok: false, message: data.regenerateError };
	}
	return { ok: false, message: regenerateFailedText(key) };
}

/**
 * The env-key deep link on project Settings: `env.set`, `env.key` and `env.do`. An agent sends `reveal` or `regenerate`
 * (api-v1 v1.54); the fill page links with `view` after a save (`$lib/saved-value-link`).
 */
export type EnvKeyLink = { set: string; key: string; action: 'reveal' | 'regenerate' | 'view' };

const LINK_SET = /^[a-z0-9][a-z0-9-]{0,47}$/;
const LINK_KEY = /^[A-Z_][A-Z0-9_]{0,63}$/;

/**
 * Read the env-key deep link from the page URL, or null. It only says which row's button to focus; nothing is
 * revealed or regenerated until the person taps it.
 */
export function envKeyLink(params: URLSearchParams): EnvKeyLink | null {
	const set = params.get('env.set') ?? '';
	const key = params.get('env.key') ?? '';
	const action = params.get('env.do');
	if (!LINK_SET.test(set) || !LINK_KEY.test(key) || (action !== 'reveal' && action !== 'regenerate' && action !== 'view')) return null;
	return { set, key, action };
}

/**
 * What the env-key deep link's table says (it never presses a button): where the key is and which button to use,
 * or why the link's key or action is not available. `keys` are the set's rows.
 */
export function envLinkNote(
	link: EnvKeyLink,
	keys: ReadonlyArray<{ key: string; is_secret: boolean; reveal_pending: boolean; needs_value?: boolean; generated?: boolean; can_reveal?: boolean }>
): { tone: 'info' | 'error'; text: string; available: boolean } {
	const row = keys.find((item) => item.key === link.key);
	if (!row) return { tone: 'error', available: false, text: t('envset_link_gone', { key: link.key, set: link.set }) };
	const actions = envRowActions(row);
	if (link.action === 'view' && row.needs_value) return { tone: 'info', available: true, text: t('envset_link_needs_value', { key: link.key }) };
	if (link.action !== 'regenerate') {
		if (actions.revealOnce) return { tone: 'info', available: true, text: t('envset_link_reveal', { key: link.key }) };
		if (actions.showValue) return { tone: 'info', available: true, text: t('envset_link_show', { key: link.key }) };
		if (link.action === 'view') return { tone: 'info', available: true, text: t('envset_link_here', { key: link.key }) };
		return { tone: 'error', available: false, text: t('envset_link_no_reveal', { key: link.key }) };
	}
	if (actions.regenerate) return { tone: 'info', available: true, text: t('envset_link_regenerate', { key: link.key }) };
	return { tone: 'error', available: false, text: t('envset_link_no_regenerate', { key: link.key }) };
}

/** The deep link's note when the project has no set by the link's name, or null. */
export function envLinkMissingSet(link: EnvKeyLink | null, setNames: readonly string[]): string | null {
	if (!link || setNames.includes(link.set)) return null;
	return t('envset_link_no_set', { set: link.set });
}
