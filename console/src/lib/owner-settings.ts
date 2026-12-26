/**
 * The owner's Server settings page (api-v1 v1.102, docs/spec-server-settings-page.md): the list, and the passkey check
 * that opens it. The check counts for one read of the list; the 5-minute check of `$lib/passkey` is neither used nor set.
 */
import { ApiError, apiCall } from './api';
import { askPasskey, prepareAssertion, type Prepared } from './passkey';
import { displayText, isRecord } from './shape';

export const SETTING_GROUPS = ['server', 'database', 'sign_in', 'mail', 'secrets', 'agents'] as const;
export type SettingGroup = (typeof SETTING_GROUPS)[number];

export const SETTING_FEATURES = ['google_sign_in', 'email_sign_in', 'github_sign_in', 'mail', 'connect_github', 'stored_secrets'] as const;
export type SettingFeature = (typeof SETTING_FEATURES)[number];

export type ServerSetting = {
	name: string;
	group: SettingGroup;
	/** A secret says only that it is set, and in which form. */
	secret: boolean;
	set: boolean;
	source: 'value' | 'file' | null;
	value: string | null;
	fallback: string | null;
};
export type ServerSettings = { features: Array<{ id: SettingFeature; on: boolean }>; settings: ServerSetting[] };

const NAME = /^[A-Z][A-Z0-9_]{0,99}$/;

function parseSetting(value: unknown): ServerSetting | null {
	if (!isRecord(value) || typeof value.name !== 'string' || !NAME.test(value.name) || typeof value.set !== 'boolean') return null;
	const group = SETTING_GROUPS.find((id) => id === value.group);
	if (!group) return null;
	// Anything that is not plainly "not a secret" is one, and its value is dropped here even if one ever came.
	const secret = value.secret !== false;
	const shown = (field: unknown) => (!secret && typeof field === 'string' && field !== '' ? displayText(field, 4000) : null);
	return {
		name: value.name,
		group,
		secret,
		set: value.set,
		source: secret && (value.source === 'value' || value.source === 'file') ? value.source : null,
		value: shown(value.value),
		fallback: shown(value.default)
	};
}

/** The answer of `POST /v1/server-settings/read`; a row that does not fit is left out. */
export function parseServerSettings(payload: unknown): ServerSettings | null {
	if (!isRecord(payload) || !Array.isArray(payload.features) || !Array.isArray(payload.settings)) return null;
	const answered = payload.features.filter(isRecord);
	return {
		features: SETTING_FEATURES.flatMap((id) => {
			const found = answered.find((feature) => feature.id === id);
			return typeof found?.on === 'boolean' ? [{ id, on: found.on }] : [];
		}),
		settings: payload.settings.map(parseSetting).filter((row): row is ServerSetting => row != null)
	};
}

/** The challenge lasts 2 minutes on the API; use it for a minute and a half. */
export function challengeFresh(prepared: Prepared<unknown> | null, now: number = Date.now()): boolean {
	return prepared != null && now - prepared.at < 90_000;
}

export function prepareSettings(): Promise<Prepared<PublicKeyCredentialRequestOptions>> {
	return prepareAssertion('/v1/server-settings/challenge');
}

export type SettingsAnswer = { ok: true; list: ServerSettings } | { ok: false; message: string };

/** The browser's prompt, before any other await, then the list. A refusal of the API is thrown. */
export async function readSettings(prepared: Prepared<PublicKeyCredentialRequestOptions>, signal?: AbortSignal): Promise<SettingsAnswer> {
	const asked = await askPasskey(prepared, signal);
	if (!asked.ok) return asked;
	const list = parseServerSettings(await apiCall(fetch, '/v1/server-settings/read', { method: 'POST', body: { credential: asked.credential }, signal }));
	if (!list) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	return { ok: true, list };
}
