/**
 * The owner's Server settings page (api-v1 v1.102, docs/spec-server-settings-page.md): the list, and the passkey check
 * that opens it. The check counts for one read of the list; the 5-minute check of `$lib/passkey` is neither used nor set.
 * Keys saved here (api-v1 v1.118, docs/spec-server-keys-in-console.md): each save and clear has a check of its own, made
 * for that step and that group.
 */
import { ApiError, apiCall } from './api';
import type { TextKey } from './i18n';
import { askPasskey, preparedFrom, type CredentialJson, type Prepared } from './passkey';
import { displayText, isRecord } from './shape';

export const SETTING_GROUPS = ['server', 'database', 'sign_in', 'mail', 'secrets', 'agents'] as const;
export type SettingGroup = (typeof SETTING_GROUPS)[number];

export const SETTING_FEATURES = ['google_sign_in', 'email_sign_in', 'github_sign_in', 'mail', 'connect_github', 'stored_secrets', 'report_pictures'] as const;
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
	/** Where the value is now; a setting that is `set` without an origin was cleared since the server started. */
	origin: 'host' | 'console' | null;
	/** It can be saved here. */
	editable: boolean;
	/** Changed since the server started, or saved but not used. */
	pending: 'restart' | 'unused' | null;
	reason: 'host' | 'unreadable' | 'invalid' | null;
};
export type ServerSettings = { features: Array<{ id: SettingFeature; on: boolean }>; settings: ServerSetting[]; visitorChats: VisitorChats | null };

/**
 * What the visitors' chats may cost in a day (api-v1 v1.138, docs/spec-visitor-chat-limit-page.md), in micro-USD. They run
 * in the demo server: `now` is its last report, null while it is not connected.
 */
export type VisitorChats = {
	/** The demo server's key exists (`VisitorKey.svelte`); the demo server asks with it. */
	key: boolean;
	saved: number | null;
	now: { inUse: number; spent: number; least: number; resetsAt: string } | null;
};

const MICRO = 1_000_000;
const amount = (value: unknown) => (typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null);

function parseVisitorChats(value: unknown): VisitorChats | null {
	if (!isRecord(value) || typeof value.key !== 'boolean') return null;
	const [inUse, spent, least] = [amount(value.in_use), amount(value.spent), amount(value.least)];
	const resetsAt = typeof value.resets_at === 'string' && Number.isFinite(Date.parse(value.resets_at)) ? value.resets_at : null;
	const now = value.connected === true && inUse != null && spent != null && least != null && resetsAt ? { inUse, spent, least, resetsAt } : null;
	return { key: value.key, saved: amount(value.saved), now };
}

/** An amount in micro-USD as text: "US$2.50", and more digits only for less than a cent. */
export function dollars(micro: number): string {
	const digits = micro > 0 && micro < MICRO / 100 ? 4 : 2;
	return `US$${(micro / MICRO).toFixed(digits)}`;
}

/** What a person typed as micro-USD, by the API's rule: digits with at most one point, "$" allowed; or null. */
export function parseDollars(typed: string): number | null {
	const text = typed.trim().replace(/^\$/, '');
	if (!/^\d{1,7}(\.\d{1,6})?$/.test(text) || Number(text) > 1_000_000) return null;
	return Math.round(Number(text) * MICRO);
}

function oneOf<const T extends string>(value: unknown, words: readonly T[]): T | null {
	return words.find((word) => word === value) ?? null;
}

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
		fallback: shown(value.default),
		origin: oneOf(value.origin, ['host', 'console']),
		editable: value.editable === true,
		pending: oneOf(value.pending, ['restart', 'unused']),
		reason: oneOf(value.reason, ['host', 'unreadable', 'invalid'])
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
		settings: payload.settings.map(parseSetting).filter((row): row is ServerSetting => row != null),
		visitorChats: parseVisitorChats(payload.visitor_chats)
	};
}

/** With no purpose the check opens the list. A check for a save or a clear works for that step and group only. */
export async function prepareSettings(purpose?: 'save' | 'clear', group?: KeyGroupId): Promise<Prepared<PublicKeyCredentialRequestOptions> & KeyFacts> {
	const payload = await apiCall(fetch, '/v1/server-settings/challenge', { method: 'POST', body: purpose ? { purpose, group } : {} });
	const fact = (name: 'mail' | 'trial') => (isRecord(payload) && typeof payload[name] === 'boolean' ? payload[name] : null);
	const project = isRecord(payload) && typeof payload.project === 'string' && FILES_PROJECT.test(payload.project) ? payload.project : null;
	return { ...preparedFrom(payload), mail: fact('mail'), trial: fact('trial'), project, visitorChats: isRecord(payload) ? parseVisitorChats(payload.visitor_chats) : null };
}

/**
 * What the API says before a save. Of the support agent's key (api-v1 v1.120): an email follows it, and only the owner
 * has the agent. Of the report pictures (v1.136): the project that is saved now.
 */
export type KeyFacts = { mail: boolean | null; trial: boolean | null; project: string | null; visitorChats: VisitorChats | null };

export type SettingsAnswer = { ok: true; list: ServerSettings } | { ok: false; message: string };

/** The browser's prompt, before any other await, then the list. A refusal of the API is thrown. */
export async function readSettings(prepared: Prepared<PublicKeyCredentialRequestOptions>, signal?: AbortSignal): Promise<SettingsAnswer> {
	const asked = await askPasskey(prepared, signal);
	if (!asked.ok) return asked;
	return { ok: true, list: await settingsCall('read', { credential: asked.credential }, signal) };
}

async function settingsCall(step: 'read' | 'save' | 'clear', body: object, signal?: AbortSignal): Promise<ServerSettings> {
	const list = parseServerSettings(await apiCall(fetch, `/v1/server-settings/${step}`, { method: 'POST', body, signal }));
	if (!list) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	return list;
}

// ---- Keys saved here ----

/** The groups that can be saved, and their settings in the form's order. */
export const KEY_GROUPS = {
	'robot-check': ['BOT_API_TURNSTILE_SITE_KEY', 'BOT_API_TURNSTILE_SECRET_KEY'],
	'agent-release-webhook': ['BOT_API_AGENT_RELEASE_WEBHOOK_SECRET'],
	'support-agent': ['BOT_ASSISTANT_API_KEY'],
	'assistant-actions': ['BOT_ASSISTANT_ACTIONS'],
	'report-pictures': ['BOT_FILES_PROJECT', 'BOT_FILES_KEY', 'BOT_FILES_EMAIL', 'BOT_FILES_PASSWORD'],
	'visitor-chats': ['VISITOR_CHATS_DAY_USD']
} as const;
export type KeyGroupId = keyof typeof KEY_GROUPS;
export const KEY_GROUP_IDS = Object.keys(KEY_GROUPS) as KeyGroupId[];

/** The action the API expects of the Turnstile box on this form. */
export const KEYS_CHECK_ACTION = 'server-settings';

/** The group a link names (`/server-settings?set=robot-check`), or null. */
export function keyGroupOf(value: string | null): KeyGroupId | null {
	return oneOf(value, KEY_GROUP_IDS);
}

const KEY_WORDS = { 'robot-check': 'robot_check', 'agent-release-webhook': 'agent_release_webhook', 'support-agent': 'support_agent', 'assistant-actions': 'assistant_actions', 'report-pictures': 'report_pictures', 'visitor-chats': 'visitor_chats' } as const satisfies Record<KeyGroupId, string>;
type KeyWord = (typeof KEY_WORDS)[KeyGroupId];
/** The text of a group: `srvkeys_name_robot_check` and the like. */
export function keyText<K extends 'name' | 'about' | 'form' | 'from' | 'clear'>(kind: K, group: KeyGroupId): `srvkeys_${K}_${KeyWord}` {
	return `srvkeys_${kind}_${KEY_WORDS[group]}`;
}

/** Who the assistant may prepare changes for (api-v1 v1.124): a choice, not a key, and in effect at once. */
export const ACTION_CHOICES = ['off', 'owner', 'on'] as const;
export type ActionChoice = (typeof ACTION_CHOICES)[number];

/** The choice that is in effect, on the host or saved here; `off` when neither says one. */
export function actionChoice(list: ServerSettings): ActionChoice {
	const row = list.settings.find((setting) => setting.name === KEY_GROUPS['assistant-actions'][0]);
	return oneOf(row?.value, ACTION_CHOICES) ?? 'off';
}

export type KeyState = 'host' | 'host_unused' | 'set' | 'saved' | 'cleared' | 'unreadable' | 'invalid' | 'none';

/** What a group's settings say together, or null for a server that cannot save it here. */
export function keyState(list: ServerSettings, group: KeyGroupId): KeyState | null {
	if (group === 'visitor-chats') return list.visitorChats && (list.visitorChats.saved != null ? 'set' : 'none');
	const names: readonly string[] = KEY_GROUPS[group];
	const rows = list.settings.filter((row) => names.includes(row.name));
	if (rows.some((row) => row.origin === 'host')) return rows.some((row) => row.pending === 'unused') ? 'host_unused' : 'host';
	if (!rows.some((row) => row.editable)) return null;
	const saved = rows.some((row) => row.origin === 'console');
	if (rows.some((row) => row.pending === 'restart')) return saved ? 'saved' : 'cleared';
	if (rows.some((row) => row.pending === 'unused')) return rows.some((row) => row.reason === 'invalid') ? 'invalid' : 'unreadable';
	return saved ? 'set' : 'none';
}

/** True when one of the groups can be saved here or is set on the host, so their section is drawn. */
export function hasSavedKeys(list: ServerSettings): boolean {
	return KEY_GROUP_IDS.some((id) => keyState(list, id) !== null);
}

/** The groups that have settings, in the page's order. */
export function settingGroups(list: ServerSettings): { id: SettingGroup; rows: ServerSetting[] }[] {
	return SETTING_GROUPS.map((id) => ({ id, rows: list.settings.filter((row) => row.group === id) })).filter((group) => group.rows.length > 0);
}

const VALUE_MAX = 512;
const WEBHOOK_MIN = 32;
const UNPRINTABLE = /[\u0000-\u001F\u007F-\u009F]/;

const FILES_PROJECT = /^[a-z]{20}$/;
/** The settings of the report pictures that are not secret: what each looks like, and what is said of one that does not. */
const FILES_SHAPES = {
	BOT_FILES_PROJECT: [FILES_PROJECT, 'srvkeys_bad_project'],
	BOT_FILES_KEY: [/^sb_publishable_[A-Za-z0-9_-]{10,200}$/, 'srvkeys_bad_public_key'],
	BOT_FILES_EMAIL: [/^[^\s@<>,;"]+@[^\s@<>,;"]+\.[^\s@<>,;"]+$/, 'srvkeys_bad_email']
} as const satisfies Record<string, readonly [RegExp, TextKey]>;
type FilesName = keyof typeof FILES_SHAPES;

/** The parameters of a link to the form of the report pictures. The password has none, so it is always typed. */
const FILES_LINK: Record<FilesName, string> = { BOT_FILES_PROJECT: 'project', BOT_FILES_KEY: 'key', BOT_FILES_EMAIL: 'email' };

/** What a link fills in: only values of the right shape, and never the password. */
export function filesFromLink(params: URLSearchParams): Partial<Record<FilesName, string>> {
	const names = Object.keys(FILES_LINK) as FilesName[];
	return Object.fromEntries(
		names.flatMap((name) => {
			const value = params.get(FILES_LINK[name]) ?? '';
			return FILES_SHAPES[name][0].test(value) ? [[name, value]] : [];
		})
	);
}

/** The address with nothing but the group, or null when it has nothing else. */
export function withoutLinkValues(url: URL): string | null {
	return url.searchParams.size > 1 ? `${url.pathname}?set=${encodeURIComponent(url.searchParams.get('set') ?? '')}` : null;
}

/** Why a value cannot be saved, or null. The API checks again. */
export function keyProblem(group: KeyGroupId, value: string, name = ''): TextKey | null {
	if (group === 'visitor-chats') return parseDollars(value) == null ? 'srvkeys_day_bad' : null;
	const text = value.trim();
	const size = new TextEncoder().encode(text).length;
	if (UNPRINTABLE.test(text) || size > VALUE_MAX) return 'srvkeys_bad_value';
	const shape = FILES_SHAPES[name as FilesName];
	if (shape) return shape[0].test(text) ? null : shape[1];
	return group === 'agent-release-webhook' && size < WEBHOOK_MIN ? 'srvkeys_short' : null;
}

/**
 * What a save sends. The site key is the one Cloudflare's box was shown with, not the field's text: the API can check
 * the secret against the box's token, but not that the site key belongs to them.
 */
export function valuesToSave(group: KeyGroupId, typed: Record<string, string>, boxKey: string): Record<string, string> {
	return Object.fromEntries(KEY_GROUPS[group].map((name) => [name, name === 'BOT_API_TURNSTILE_SITE_KEY' ? boxKey : typed[name].trim()]));
}

/** `proof` is the token of the Turnstile box shown with the typed site key. */
export function saveKeys(credential: CredentialJson, values: Record<string, string>, proof: string): Promise<ServerSettings> {
	return settingsCall('save', { credential, values, ...(proof ? { proof } : {}) });
}

export function clearKeys(credential: CredentialJson, group: KeyGroupId): Promise<ServerSettings> {
	return settingsCall('clear', { credential, group });
}

/** Why a save or clear, or the prompt before it, was refused, in the console's words; null leaves it to the API's. */
export function keysRefusal(err: unknown, group: KeyGroupId, step: 'prepare' | 'save' | 'clear'): TextKey | null {
	if (!(err instanceof ApiError)) return null;
	if (err.code === 'conflict') return 'srvkeys_on_host_help';
	if (err.code === 'forbidden') return 'srvset_refused';
	const robot = group === 'robot-check';
	if (group === 'report-pictures' && step !== 'clear') {
		if (err.code === 'unavailable') return step === 'prepare' ? 'srvkeys_off_pictures' : 'srvkeys_files_not_asked';
		return err.code === 'validation' ? 'srvkeys_files_not_accepted' : null;
	}
	if (err.code === 'unavailable' && group === 'visitor-chats') return 'srvkeys_day_off';
	if (err.code === 'unavailable' && step === 'prepare') return robot ? 'srvkeys_off_robot' : 'srvkeys_off';
	if (step !== 'save' || group === 'agent-release-webhook' || group === 'assistant-actions' || group === 'visitor-chats') return null;
	if (err.code === 'unavailable') return robot ? 'srvkeys_not_asked' : 'srvkeys_claude_not_asked';
	if (err.code === 'validation') return robot ? 'srvkeys_not_accepted' : 'srvkeys_claude_not_accepted';
	return null;
}
