// The parts of a new passkey that the relay's file holds, and its name on the
// person's device.

// A device may cut a name at 64 bytes (WebAuthn), and the date has to stay.
const MAX_NAME_BYTES = 64 - ' 2000-01-01'.length;

/** The passkey's name: what the person typed and the date, or null when it can't be used. It is a help for the person and no check. */
export function passkeyName(typed, date) {
	const name = typed.normalize('NFC').trim();
	// No control, direction or other invisible characters.
	if (!/^[\p{L}\p{M}\p{N}\p{P}\p{S} ]*$/u.test(name) || new TextEncoder().encode(name).length > MAX_NAME_BYTES) return null;
	return `${name || 'Relay'} ${date.toISOString().slice(0, 10)}`;
}

/** Where the CBOR item at start ends. A COSE key holds only numbers and bytes. */
function itemEnd(bytes, start) {
	const kind = bytes[start] >> 5;
	const small = bytes[start] & 31;
	const extra = small < 24 ? 0 : small === 24 ? 1 : small === 25 ? 2 : -1;
	if (extra < 0) throw new Error('unknown key');
	let value = extra ? 0 : small;
	for (let i = 1; i <= extra; i++) value = value * 256 + bytes[start + i];
	const next = start + 1 + extra;
	if (kind === 0 || kind === 1) return next;
	if (kind === 2) return next + value;
	throw new Error('unknown key');
}

/** The passkey's id and its COSE public key, out of the authenticator data. */
export function passkeyData(data) {
	const bytes = new Uint8Array(data);
	// 32 bytes hash, 1 flags (0x40: a key is there), 4 count, 16 model, 2 the id's length.
	if (bytes.length < 55 || !(bytes[32] & 0x40)) throw new Error('no key');
	const start = 55 + bytes[53] * 256 + bytes[54];
	if (bytes[start] >> 5 !== 5 || (bytes[start] & 31) > 23) throw new Error('unknown key');
	let end = start + 1;
	for (let i = 2 * (bytes[start] & 31); i > 0; i--) end = itemEnd(bytes, end);
	if (end > bytes.length) throw new Error('unknown key');
	return { id: bytes.slice(55, start), key: bytes.slice(start, end) };
}

/** The short name of a key, as the relay prints it. */
export async function fingerprint(key) {
	const sum = new Uint8Array(await crypto.subtle.digest('SHA-256', key));
	return 'SHA256:' + btoa(String.fromCharCode(...sum)).replaceAll('=', '');
}
