// The terms a person approves, read the way the relay reads them (relay/wire/terms.go,
// turn_on.go, command.go and terminal.go). All are tested with the examples in relay/wire/testdata.

// The longest text of any kind; all but a command have at most SHORT_BYTES.
const MAX_BYTES = 8192;
const SHORT_BYTES = 4096;
// The outer bounds of the length of a session or a terminal, fixed in the relay's program as a guard
// (MinMinutes and MaxMinutes in relay/wire/terms.go). The page shows the length
// that the terms carry.
const MIN_MINUTES = 15;
const MAX_MINUTES = 120;
// The same for a command on Deploybot's own server (MaxOwnCommand and MaxTimeout there).
const MAX_COMMAND = 2000;
const MAX_SECONDS = 900;
const ID = /^(?!0{8}-)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const ADDRESS = /^(\d{1,3}(\.\d{1,3}){3}|\[[0-9a-f:.]+\]):[1-9]\d{0,4}$/;
const HIDDEN = /[\p{Cc}\p{Cf}\p{Co}\p{Cs}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}\p{Variation_Selector}]/u;

/** One line of 1 to limit characters that a person reads as it is. */
export function readable(text, limit) {
	return typeof text === 'string' && text !== '' && [...text].length <= limit && !HIDDEN.test(text);
}

/** A length in whole minutes within the bounds. */
function goodMinutes(n) {
	return Number.isInteger(n) && n >= MIN_MINUTES && n <= MAX_MINUTES;
}

/** A command of visible ASCII, spaces, line breaks and tabs, so that nothing in it looks like something else. */
function plainCommand(text) {
	return typeof text === 'string' && text.length <= MAX_COMMAND && /[!-~]/.test(text) && /^[\n\t -~]*$/.test(text);
}

/** A time in UTC with whole seconds, written in the one way that is signed. */
function wholeSeconds(text) {
	const at = typeof text === 'string' && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/.test(text) ? new Date(text) : new Date(NaN);
	return !Number.isNaN(at.getTime()) && at.toISOString().replace('.000Z', 'Z') === text;
}

/**
 * The kinds of terms: a session, a terminal that the person types in, turning a host's SSH access on again, and one
 * command on the server that runs Deploybot itself. Each has its own label and its own fields, so an approval of one never counts as another.
 */
const KINDS = {
	open: {
		label: 'deploybot-relay/open/v1\n',
		version: 1,
		bytes: SHORT_BYTES,
		fields: ['v', 'relay', 'session', 'host_id', 'host', 'address', 'minutes', 'reason', 'grant_id', 'agent', 'code', 'nonce'],
		ids: ['relay', 'session', 'host_id', 'grant_id'],
		good: (t) => goodMinutes(t.minutes) && readable(t.reason, 200) && readable(t.agent, 100) && readable(t.code, 20),
	},
	terminal: {
		label: 'deploybot-relay/terminal/v1\n',
		version: 1,
		bytes: SHORT_BYTES,
		fields: ['v', 'act', 'relay', 'session', 'host_id', 'host', 'address', 'minutes', 'nonce'],
		ids: ['relay', 'session', 'host_id'],
		good: (t) => t.act === 'terminal' && goodMinutes(t.minutes),
	},
	turn_on: {
		label: 'deploybot-relay/turn-on/v1\n',
		version: 1,
		bytes: SHORT_BYTES,
		fields: ['v', 'act', 'relay', 'request', 'host_id', 'host', 'address', 'nonce'],
		ids: ['relay', 'request', 'host_id'],
		good: (t) => t.act === 'turn_on',
	},
	command: {
		label: 'deploybot-relay/command/v2\n',
		version: 2,
		bytes: MAX_BYTES,
		fields: ['v', 'act', 'relay', 'request', 'host_id', 'host', 'address', 'reason', 'grant_id', 'agent', 'code', 'nonce', 'command', 'seconds', 'internet', 'ends'],
		ids: ['relay', 'request', 'host_id', 'grant_id'],
		good: (t) =>
			t.act === 'command' &&
			readable(t.reason, 200) &&
			readable(t.agent, 100) &&
			readable(t.code, 20) &&
			plainCommand(t.command) &&
			Number.isInteger(t.seconds) &&
			t.seconds >= 1 &&
			t.seconds <= MAX_SECONDS &&
			typeof t.internet === 'boolean' &&
			wholeSeconds(t.ends),
	},
};

/** The kind and the terms in text, or null when they are not in the one form that is signed. */
export function parseTerms(text) {
	const size = new TextEncoder().encode(text).length;
	if (size > MAX_BYTES) return null;
	let t;
	try {
		t = JSON.parse(text);
	} catch {
		return null;
	}
	if (t === null || typeof t !== 'object') return null;
	const kind = !Object.hasOwn(t, 'act') ? 'open' : ['command', 'terminal'].includes(t.act) ? t.act : 'turn_on';
	const { version, bytes, fields, ids, good } = KINDS[kind];
	if (size > bytes) return null;
	// The fields in their order and nothing else, or the text is not the same again.
	if (JSON.stringify(Object.fromEntries(fields.map((f) => [f, t[f]]))) !== text) return null;
	const valid =
		t.v === version &&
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

/** The bytes of a base64url text; throws when it is not one. */
export function fromBase64url(text) {
	return Uint8Array.from(atob(text.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0));
}

/** The text in a link's fragment, or null. */
export function fromFragment(hash) {
	const code = hash.replace(/^#/, '');
	if (!/^[A-Za-z0-9_-]+$/.test(code) || code.length > 2 * MAX_BYTES) return null;
	try {
		return new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(fromBase64url(code));
	} catch {
		return null;
	}
}
