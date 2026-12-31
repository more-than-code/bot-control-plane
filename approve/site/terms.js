// The terms a person approves, read the way the relay reads them (relay/wire/terms.go
// and turn_on.go). Both are tested with the examples in relay/wire/testdata.

const MAX_BYTES = 4096;
// The outer bounds of a session's length, fixed in the relay's program as a guard
// (MinMinutes and MaxMinutes in relay/wire/terms.go). The page shows the length
// that the terms carry.
const MIN_MINUTES = 15;
const MAX_MINUTES = 120;
const ID = /^(?!0{8}-)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const ADDRESS = /^(\d{1,3}(\.\d{1,3}){3}|\[[0-9a-f:.]+\]):[1-9]\d{0,4}$/;
const HIDDEN = /[\p{Cc}\p{Cf}\p{Co}\p{Cs}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}\p{Variation_Selector}]/u;

/** One line of 1 to limit characters that a person reads as it is. */
export function readable(text, limit) {
	return typeof text === 'string' && text !== '' && [...text].length <= limit && !HIDDEN.test(text);
}

/**
 * The two kinds of terms: a session, and turning a host's SSH access on again. Each has its own label and its own
 * fields, so an approval of one never counts as the other.
 */
const KINDS = {
	open: {
		label: 'deploybot-relay/open/v1\n',
		fields: ['v', 'relay', 'session', 'host_id', 'host', 'address', 'minutes', 'reason', 'grant_id', 'agent', 'code', 'nonce'],
		ids: ['relay', 'session', 'host_id', 'grant_id'],
		good: (t) =>
			Number.isInteger(t.minutes) && t.minutes >= MIN_MINUTES && t.minutes <= MAX_MINUTES && readable(t.reason, 200) && readable(t.agent, 100) && readable(t.code, 20),
	},
	turn_on: {
		label: 'deploybot-relay/turn-on/v1\n',
		fields: ['v', 'act', 'relay', 'request', 'host_id', 'host', 'address', 'nonce'],
		ids: ['relay', 'request', 'host_id'],
		good: (t) => t.act === 'turn_on',
	},
};

/** The kind and the terms in text, or null when they are not in the one form that is signed. */
export function parseTerms(text) {
	if (new TextEncoder().encode(text).length > MAX_BYTES) return null;
	let t;
	try {
		t = JSON.parse(text);
	} catch {
		return null;
	}
	if (t === null || typeof t !== 'object') return null;
	const kind = Object.hasOwn(t, 'act') ? 'turn_on' : 'open';
	const { fields, ids, good } = KINDS[kind];
	// The fields in their order and nothing else, or the text is not the same again.
	if (JSON.stringify(Object.fromEntries(fields.map((f) => [f, t[f]]))) !== text) return null;
	const valid =
		t.v === 1 &&
		ids.every((id) => typeof t[id] === 'string' && ID.test(t[id])) &&
		readable(t.host, 100) &&
		typeof t.address === 'string' &&
		ADDRESS.test(t.address) &&
		readable(t.nonce, 43) &&
		t.nonce.length === 43 &&
		good(t);
	return valid ? { kind, terms: t } : null;
}

/** What the passkey signs for the text of this kind. */
export async function challenge(kind, text) {
	return new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(KINDS[kind].label + text)));
}

export function toBase64url(bytes) {
	return btoa(String.fromCharCode(...new Uint8Array(bytes))).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '');
}

/** The text in a link's fragment, or null. */
export function fromFragment(hash) {
	const code = hash.replace(/^#/, '');
	if (!/^[A-Za-z0-9_-]+$/.test(code) || code.length > 2 * MAX_BYTES) return null;
	try {
		const bytes = Uint8Array.from(atob(code.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0));
		return new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bytes);
	} catch {
		return null;
	}
}
