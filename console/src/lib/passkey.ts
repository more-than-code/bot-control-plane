/**
 * Passkeys on the console session (api-v1 v1.81, spec-secret-reveal): the list, adding one, the 5-minute passkey
 * check, and the WebAuthn plumbing between the API's JSON options and the browser's credential calls.
 *
 * Safari refuses a credential call that does not run inside a tap, so a ceremony is prepared first (`begin`, a
 * fetch) and the button that starts the browser prompt calls `navigator.credentials` before any other await.
 */
import { apiCall, ApiError } from './api';
import { t, type TextKey } from './i18n';
import { isRecord } from './shape';

export const PASSKEYS_PATH = '/v1/me/passkeys';
export const PASSKEY_NAME_MAX = 40;
export const PASSKEY_MAX = 10;
/** How long a shown value stays before the dialog closes itself (spec: 60 seconds). */
export const SHOW_VALUE_MS = 60_000;

export type Passkey = {
	id: string;
	name: string;
	created_at: string;
	last_used_at: string | null;
};
export type PasskeyEvent = {
	at: string;
	action: string;
	name: string;
	ok: boolean;
};
export type PasskeyRemoval = { requested_at: string; effective_at: string };
export type PasskeyStatus = {
	passkeys: Passkey[];
	events: PasskeyEvent[];
	/** This session's passkey check expiry, or null. */
	checked_until: string | null;
	/** What adding a passkey needs now: nothing more, or a passkey check. */
	can_add: 'now' | 'check';
	removal: PasskeyRemoval | null;
};

const CONTROL = /[\u0000-\u001F\u007F]/;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

function line(value: unknown, max: number): string | null {
	return typeof value === 'string' && value.length <= max && !CONTROL.test(value) ? value : null;
}

function time(value: unknown): string | null {
	const at = line(value, 64);
	return at != null && !Number.isNaN(Date.parse(at)) ? at : null;
}

function parsePasskey(value: unknown): Passkey | null {
	if (!isRecord(value)) return null;
	const id = line(value.id, 36);
	const name = line(value.name, 200);
	const created_at = time(value.created_at);
	const last_used_at = value.last_used_at == null ? null : time(value.last_used_at);
	if (!id || !UUID.test(id) || name == null || !created_at || (value.last_used_at != null && !last_used_at)) return null;
	return { id, name, created_at, last_used_at };
}

function parseEvent(value: unknown): PasskeyEvent | null {
	if (!isRecord(value)) return null;
	const at = time(value.at);
	const action = line(value.action, 64);
	const name = line(value.name, 200) ?? '';
	if (!at || !action || !action.startsWith('passkey.') || typeof value.ok !== 'boolean') return null;
	return { at, action, name, ok: value.ok };
}

/** `GET /v1/me/passkeys`, checked; null when it does not fit the contract. A bad row is left out. */
export function parsePasskeyStatus(value: unknown): PasskeyStatus | null {
	if (!isRecord(value) || !Array.isArray(value.passkeys) || !Array.isArray(value.events)) return null;
	if (value.can_add !== 'now' && value.can_add !== 'check') return null;
	const checked_until = value.checked_until == null ? null : time(value.checked_until);
	let removal: PasskeyRemoval | null = null;
	if (isRecord(value.removal)) {
		const requested_at = time(value.removal.requested_at);
		const effective_at = time(value.removal.effective_at);
		if (requested_at && effective_at) removal = { requested_at, effective_at };
	}
	return {
		passkeys: value.passkeys
			.slice(0, 50)
			.map(parsePasskey)
			.filter((row): row is Passkey => row != null),
		events: value.events
			.slice(0, 50)
			.map(parseEvent)
			.filter((row): row is PasskeyEvent => row != null),
		checked_until,
		can_add: value.can_add,
		removal
	};
}

/** True while this session's check lasts. */
export function checkCurrent(status: Pick<PasskeyStatus, 'checked_until'>, now: number = Date.now()): boolean {
	return status.checked_until != null && Date.parse(status.checked_until) > now;
}

/** What a passkey event row says. */
export function eventText(event: PasskeyEvent): string {
	const named = (key: TextKey) => (event.name ? t('pkpage_event', { event: t(key), name: event.name }) : t(key));
	switch (event.action) {
		case 'passkey.add':
			return named('pkpage_event_add');
		case 'passkey.remove':
			return named('pkpage_event_remove');
		case 'passkey.check':
			return named(event.ok ? 'pkpage_event_check' : 'pkpage_event_check_failed');
		case 'passkey.removal_requested':
			return t('pkpage_event_removal');
		case 'passkey.removal_cancelled':
			return t('pkpage_event_removal_cancelled');
		default:
			return event.action;
	}
}

/** A name for a new passkey: trimmed, at most 40 characters, "Passkey" in the page's language when empty. */
export function passkeyName(value: string): string {
	const trimmed = value.trim().replace(CONTROL, '');
	return Array.from(trimmed === '' ? t('pkpage_default_name') : trimmed)
		.slice(0, PASSKEY_NAME_MAX)
		.join('');
}

// ---- base64url and the WebAuthn JSON forms ----

export function base64urlToBytes(value: string): Uint8Array<ArrayBuffer> {
	const normal = value.replaceAll('-', '+').replaceAll('_', '/').replace(/=+$/, '');
	const padded = normal + '='.repeat((4 - (normal.length % 4)) % 4);
	const binary = atob(padded);
	const out = new Uint8Array(binary.length);
	for (let i = 0; i < binary.length; i += 1) out[i] = binary.charCodeAt(i);
	return out;
}

export function bytesToBase64url(value: ArrayBuffer | ArrayBufferView): string {
	const bytes = value instanceof ArrayBuffer ? new Uint8Array(value) : new Uint8Array(value.buffer, value.byteOffset, value.byteLength);
	let binary = '';
	for (const byte of bytes) binary += String.fromCharCode(byte);
	return btoa(binary).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '');
}

type JsonDescriptor = { id: string; type: string; transports?: string[] };

function descriptors(value: unknown): PublicKeyCredentialDescriptor[] {
	if (!Array.isArray(value)) return [];
	return value
		.filter((item): item is JsonDescriptor => isRecord(item) && typeof item.id === 'string')
		.map((item) => ({
			type: 'public-key' as const,
			id: base64urlToBytes(item.id),
			...(Array.isArray(item.transports) ? { transports: item.transports as AuthenticatorTransport[] } : {})
		}));
}

/** The API's creation options (JSON, base64url) as the browser takes them. Throws on a malformed answer. */
export function creationOptions(json: unknown): PublicKeyCredentialCreationOptions {
	if (!isRecord(json) || typeof json.challenge !== 'string' || !isRecord(json.rp) || !isRecord(json.user) || typeof json.user.id !== 'string') {
		throw new Error('bad creation options');
	}
	const { challenge, user, excludeCredentials, ...rest } = json;
	return {
		...(rest as unknown as PublicKeyCredentialCreationOptions),
		challenge: base64urlToBytes(challenge as string),
		user: {
			...(user as unknown as PublicKeyCredentialUserEntity),
			id: base64urlToBytes(user.id as string)
		},
		excludeCredentials: descriptors(excludeCredentials)
	};
}

/** The API's request options (JSON, base64url) as the browser takes them. Throws on a malformed answer. */
export function requestOptions(json: unknown): PublicKeyCredentialRequestOptions {
	if (!isRecord(json) || typeof json.challenge !== 'string') throw new Error('bad request options');
	const { challenge, allowCredentials, ...rest } = json;
	return {
		...(rest as unknown as PublicKeyCredentialRequestOptions),
		challenge: base64urlToBytes(challenge as string),
		allowCredentials: descriptors(allowCredentials)
	};
}

/** A credential as JSON, ready to send. */
export type CredentialJson = Record<string, unknown>;

type CredentialLike = {
	id: string;
	rawId: ArrayBuffer;
	type: string;
	authenticatorAttachment?: string | null;
	response: {
		clientDataJSON: ArrayBuffer;
		attestationObject?: ArrayBuffer;
		authenticatorData?: ArrayBuffer;
		signature?: ArrayBuffer;
		userHandle?: ArrayBuffer | null;
		getTransports?: () => string[];
	};
};

/** The browser's credential as the JSON the API reads (the WebAuthn `toJSON` form, built by hand). */
export function credentialJSON(credential: CredentialLike): CredentialJson {
	const r = credential.response;
	const response: Record<string, unknown> = {
		clientDataJSON: bytesToBase64url(r.clientDataJSON)
	};
	if (r.attestationObject) {
		response.attestationObject = bytesToBase64url(r.attestationObject);
		const transports = typeof r.getTransports === 'function' ? r.getTransports() : [];
		if (transports.length > 0) response.transports = transports;
	}
	if (r.authenticatorData) response.authenticatorData = bytesToBase64url(r.authenticatorData);
	if (r.signature) response.signature = bytesToBase64url(r.signature);
	if (r.userHandle) response.userHandle = bytesToBase64url(r.userHandle);
	return {
		id: credential.id,
		rawId: bytesToBase64url(credential.rawId),
		type: credential.type,
		...(credential.authenticatorAttachment ? { authenticatorAttachment: credential.authenticatorAttachment } : {}),
		clientExtensionResults: {},
		response
	};
}

// ---- the browser side ----

/** Why passkeys cannot work in this browser, or null when they can. */
export function passkeyUnsupported(): string | null {
	if (typeof window === 'undefined' || !window.isSecureContext) return t('passkey_https');
	if (typeof window.PublicKeyCredential !== 'function' || !navigator.credentials) return t('passkey_no_browser');
	return null;
}

/** The message for a browser prompt that ended without a credential. */
export function promptFailedText(err: unknown): string {
	if (err instanceof DOMException) {
		if (err.name === 'NotAllowedError' || err.name === 'AbortError') return t('passkey_closed');
		if (err.name === 'InvalidStateError') return t('passkey_exists');
		if (err.name === 'SecurityError') return t('passkey_own_https');
	}
	return t('passkey_failed');
}

export type Prepared<T> = { options: T; at: number };

/** A prepared ceremony is good for 5 minutes on the API; use it for 4. */
export function preparedFresh(prepared: Prepared<unknown> | null, now: number = Date.now()): boolean {
	return prepared != null && now - prepared.at < 4 * 60_000;
}

/** A prompt for one step, or the challenge of the Server settings page, lasts 2 minutes on the API; use it for a minute and a half. */
export function challengeFresh(prepared: Prepared<unknown> | null, now: number = Date.now()): boolean {
	return prepared != null && now - prepared.at < 90_000;
}

export async function loadPasskeys(fetchFn: typeof fetch = fetch): Promise<PasskeyStatus> {
	const status = parsePasskeyStatus(await apiCall(fetchFn, PASSKEYS_PATH));
	if (!status) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	return status;
}

function optionsOf(payload: unknown): unknown {
	return isRecord(payload) ? payload.options : null;
}

/** The prompt in an answer of the API that holds its `options`. */
export function preparedFrom(payload: unknown): Prepared<PublicKeyCredentialRequestOptions> {
	return { options: requestOptions(optionsOf(payload)), at: Date.now() };
}

/** A challenge from `path`, one of the API's passkey checks: the options for the next prompt. */
export async function prepareAssertion(path: string, body: object = {}): Promise<Prepared<PublicKeyCredentialRequestOptions>> {
	return preparedFrom(await apiCall(fetch, path, { method: 'POST', body }));
}

/** Starts a passkey check: the options for the next tap. */
export function prepareCheck(): Promise<Prepared<PublicKeyCredentialRequestOptions>> {
	return prepareAssertion('/v1/me/passkey-check/begin');
}

/** Steps that ask for the passkey each time (api-v1 v1.103); the 5-minute check does not count for them. */
export type PromptAction = 'add_passkey' | 'remove_passkey' | 'add_sign_in_method' | 'remove_sign_in_method' | 'connect_feedback' | 'disconnect_feedback' | 'make_visitor_key' | 'remove_visitor_key' | 'delete_visitor_chats' | 'sql_change' | 'send_host_command';

/** A prompt for one such step on `target`. The route of that step takes the answer as `credential`, once. */
export function preparePrompt(action: PromptAction, target = ''): Promise<Prepared<PublicKeyCredentialRequestOptions>> {
	return prepareAssertion('/v1/me/passkey-prompt', { action, target });
}

/** Starts adding a passkey named `name`: the options for the next tap. A further one needs the answer to an `add_passkey` prompt. */
export async function prepareAdd(name: string, credential?: CredentialJson): Promise<Prepared<PublicKeyCredentialCreationOptions>> {
	const payload = await apiCall(fetch, `${PASSKEYS_PATH}/register/begin`, {
		method: 'POST',
		body: { name: passkeyName(name), ...(credential ? { credential } : {}) }
	});
	return { options: creationOptions(optionsOf(payload)), at: Date.now() };
}

export type CeremonyResult = { ok: true } | { ok: false; message: string; code?: string };

function apiResult(err: unknown): CeremonyResult {
	if (err instanceof ApiError) return { ok: false, message: err.msg, code: err.code };
	return { ok: false, message: 'The API is unavailable.' };
}

/** The browser's passkey prompt for a prepared challenge: the answer as the API reads it, or why there is none. */
export async function askPasskey(
	prepared: Prepared<PublicKeyCredentialRequestOptions>,
	signal?: AbortSignal
): Promise<{ ok: true; credential: CredentialJson } | { ok: false; message: string }> {
	try {
		const credential = await navigator.credentials.get({ publicKey: prepared.options, ...(signal ? { signal } : {}) });
		if (credential) return { ok: true, credential: credentialJSON(credential as unknown as CredentialLike) };
	} catch (err) {
		return { ok: false, message: promptFailedText(err) };
	}
	return { ok: false, message: promptFailedText(null) };
}

/** Runs the check from a tap: the browser prompt first, then the API. */
export async function runCheck(prepared: Prepared<PublicKeyCredentialRequestOptions>): Promise<CeremonyResult> {
	const asked = await askPasskey(prepared);
	if (!asked.ok) return asked;
	try {
		await apiCall(fetch, '/v1/me/passkey-check/finish', {
			method: 'POST',
			body: { credential: asked.credential }
		});
		return { ok: true };
	} catch (err) {
		return apiResult(err);
	}
}

/** Adds the passkey from a tap: the browser prompt first, then the API. A new passkey also counts as a check. */
export async function runAdd(prepared: Prepared<PublicKeyCredentialCreationOptions>): Promise<CeremonyResult> {
	let credential: Credential | null;
	try {
		credential = await navigator.credentials.create({
			publicKey: prepared.options
		});
	} catch (err) {
		return { ok: false, message: promptFailedText(err) };
	}
	if (!credential) return { ok: false, message: promptFailedText(null) };
	try {
		await apiCall(fetch, `${PASSKEYS_PATH}/register/finish`, {
			method: 'POST',
			body: {
				credential: credentialJSON(credential as unknown as CredentialLike)
			}
		});
		return { ok: true };
	} catch (err) {
		return apiResult(err);
	}
}

/** Runs `call`, mapping an API refusal to a result. */
export async function apiStep(call: () => Promise<unknown>): Promise<CeremonyResult> {
	try {
		await call();
		return { ok: true };
	} catch (err) {
		return apiResult(err);
	}
}
