/**
 * The owner's Server settings page (api-v1 v1.102, docs/spec-server-settings-page.md): the list, and the passkey check
 * that opens it. The check counts for one read of the list; the 5-minute check of `$lib/passkey` is neither used nor set.
 * Keys saved here (api-v1 v1.118, docs/spec-server-keys-in-console.md): each save and clear has a check of its own, made
 * for that step and that group. The limits (api-v1 v1.142, docs/spec-settings-sections.md)
 * have a page for each part of the server; `$lib/limit-words` words them and the kit draws them.
 */
import type { ServerSetting as Limit, ServerSettingChange as LimitChange } from '@more-than-code/product-kit-web/server-settings';
import { ApiError, apiCall } from './api';
import type { TextKey } from './i18n';
import { askPasskey, preparedFrom, type CredentialJson, type Prepared } from './passkey';
import { displayText, isRecord } from './shape';

export type { Limit, LimitChange };

/** The tables of what the server's file sets, in the order of their page. */
export const SETTING_GROUPS = ['server', 'database', 'sign_in', 'mail', 'secrets', 'agents'] as const;
export type SettingGroup = (typeof SETTING_GROUPS)[number];

/** The parts of the server that have limits, in the main page's order. Each has a page for them, `/server-settings/<section>`. */
export const SECTIONS = ['visitor-chats', 'assistant', 'email', 'reports', 'server'] as const;
export type SectionId = (typeof SECTIONS)[number];

export function sectionOf(value: unknown): SectionId | null {
	return oneOf(value, SECTIONS);
}

const SECTION_WORDS = { 'visitor-chats': 'visitor_chats', assistant: 'assistant', email: 'email', reports: 'reports', server: 'server' } as const satisfies Record<SectionId, string>;
/** The text of a section: `srvsec_name_email` and the like. */
export function sectionName<K extends 'name' | 'about' = 'name'>(id: SectionId, kind = 'name' as K): `srvsec_${K}_${(typeof SECTION_WORDS)[SectionId]}` {
	return `srvsec_${kind}_${SECTION_WORDS[id]}`;
}

/** The settings read from the host, each table under its own title. */
export const FILE_PAGE = '/server-settings/file';

/** Where a table is now that a link names on the main page (`#database`), or null. */
export function tableHref(hash: string): string | null {
	const id = oneOf(hash.slice(1), SETTING_GROUPS);
	return id && `${FILE_PAGE}#${id}`;
}

/** How many settings the server's file sets. */
export const setOnHost = (list: ServerSettings) => list.settings.filter((row) => row.origin === 'host').length;

/** The addresses that api-v1 v1.142 names for parts without limits, and their tables. */
const TABLE_OF = new Map<string, SettingGroup>([['sign-in', 'sign_in'], ['hosts', 'agents'], ['secrets', 'secrets']]);
export function movedSection(value: string): string {
	const id = TABLE_OF.get(value);
	return id ? `${FILE_PAGE}#${id}` : '/server-settings';
}

export const sectionHref = (id: SectionId) => `/server-settings/${id}`;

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
/** A section's limits; `spent` is what the assistant cost since the day began, in micro-USD. */
export type Section = { id: SectionId; limits: Limit[]; spent: number | null; resetsAt: string | null };
export type ServerSettings = { features: Array<{ id: SettingFeature; on: boolean }>; settings: ServerSetting[]; sections: Section[]; visitorChats: VisitorChats | null; locks: SecretLocks | null };

/** What the saved secrets are locked with (api-v1 v1.144, docs/spec-keys-in-kms.md); null for a server without a key in AWS. */
export type SecretLocks = {
	service: 'ready' | 'unreachable' | 'refused';
	/** How many of the `total` saved secrets still need the old keys. */
	old: number;
	total: number;
	/** When the last backup that needs the old keys goes. */
	oldUntil: string | null;
	/** Some backup from before the change may be Deploybot's own, and that can't be told. */
	oldUnknown: boolean;
	/** Fingerprints of the recovery key in use, and of a new one that waits for the owner. */
	recovery: string | null;
	newRecovery: string | null;
};

/** The visitors' chats run in the demo server (api-v1 v1.138): `now` is its last report, null while it is not connected. */
export type VisitorChats = {
	/** The demo server's key exists (`VisitorKey.svelte`); the demo server asks with it. */
	key: boolean;
	now: { spent: number; resetsAt: string } | null;
};

const MICRO = 1_000_000;
const time = (value: unknown) => (typeof value === 'string' && Number.isFinite(Date.parse(value)) ? value : null);
const amount = (value: unknown) => (typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null);

function parseVisitorChats(value: unknown): VisitorChats | null {
	if (!isRecord(value) || typeof value.key !== 'boolean') return null;
	const spent = amount(value.spent);
	const resetsAt = time(value.resets_at);
	const now = value.connected === true && spent != null && resetsAt ? { spent, resetsAt } : null;
	return { key: value.key, now };
}

const FINGERPRINT = /^[0-9a-f]{4}( [0-9a-f]{4}){7}$/;

function parseLocks(value: unknown): SecretLocks | null {
	if (!isRecord(value)) return null;
	const service = oneOf(value.service, ['ready', 'unreachable', 'refused']);
	const [old, total] = [amount(value.old), amount(value.total)];
	if (!service || old == null || total == null) return null;
	const recovery = isRecord(value.recovery) ? value.recovery : {};
	const print = (text: unknown) => (typeof text === 'string' && FINGERPRINT.test(text) ? text : null);
	return { service, old, total, oldUntil: time(value.old_keys_needed_until), oldUnknown: value.old_keys_unknown === true, recovery: print(recovery.fingerprint), newRecovery: print(recovery.new_fingerprint) };
}

/** An amount in micro-USD as text: "US$2.50", and more digits only for less than a cent. */
export function dollars(micro: number): string {
	const digits = micro > 0 && micro < MICRO / 100 ? 4 : 2;
	return `US$${(micro / MICRO).toFixed(digits)}`;
}

const LIMIT_KEY = /^[a-z][a-z0-9_]{0,99}$/;
const CHOICE = /^[a-z][a-z_]{0,49}$/;
const LIMIT_KINDS = ['usd', 'count', 'duration', 'choice'] as const;

/** The kit's shape, field by field: a value is one short line, and what does not fit is left out. */
function parseLimit(value: unknown): Limit[] {
	if (!isRecord(value) || typeof value.key !== 'string' || !LIMIT_KEY.test(value.key)) return [];
	const row = value;
	const line = (name: string) => (typeof row[name] === 'string' && row[name].length <= 100 ? displayText(row[name], 100) : undefined);
	const [kind, now, fallback] = [oneOf(row.kind, LIMIT_KINDS), line('value'), line('default')];
	if (!kind || now === undefined || fallback === undefined) return [];
	const limit: Limit = {
		key: value.key,
		section: line('section') ?? '',
		kind,
		editable: row.editable === true,
		value: now,
		default: fallback,
		source: oneOf(row.source, ['saved', 'server', 'default']) ?? undefined,
		inUse: line('inUse'),
		effect: oneOf(row.effect, ['restart', 'elsewhere']) ?? undefined,
		env: line('env'),
		server: line('server'),
		saved: line('saved'),
		savedAt: time(row.savedAt) ?? undefined,
		problem: oneOf(row.problem, ['server_wins', 'invalid']) ?? undefined,
		min: line('min'),
		max: line('max'),
		...(kind === 'choice' ? { choices: Array.isArray(row.choices) ? row.choices.filter((one) => typeof one === 'string' && CHOICE.test(one)) : [] } : {}),
		zero: row.zero === true
	};
	return [limit];
}

function parseSection(value: unknown): Section[] {
	if (!isRecord(value) || !Array.isArray(value.limits)) return [];
	const id = sectionOf(value.id);
	return id ? [{ id, limits: value.limits.flatMap(parseLimit), spent: amount(value.spent), resetsAt: time(value.resets_at) }] : [];
}

function oneOf<const T extends string>(value: unknown, words: readonly T[]): T | null {
	return words.find((word) => word === value) ?? null;
}

const NAME = /^[A-Z][A-Z0-9_]{0,99}$/;

function parseSetting(value: unknown): ServerSetting | null {
	if (!isRecord(value) || typeof value.name !== 'string' || !NAME.test(value.name) || typeof value.set !== 'boolean') return null;
	const group = oneOf(value.group, SETTING_GROUPS);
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
		sections: Array.isArray(payload.sections) ? payload.sections.flatMap(parseSection) : [],
		visitorChats: parseVisitorChats(payload.visitor_chats),
		locks: parseLocks(payload.keys)
	};
}

/** With no purpose the check opens the list. A check for a save or a clear works for that step and group only. */
export async function prepareSettings(purpose?: 'save' | 'clear', group?: KeyGroupId): Promise<Prepared<PublicKeyCredentialRequestOptions> & KeyFacts> {
	const payload = await apiCall(fetch, '/v1/server-settings/challenge', { method: 'POST', body: purpose ? { purpose, group } : {} });
	const fact = (name: 'mail' | 'trial') => (isRecord(payload) && typeof payload[name] === 'boolean' ? payload[name] : null);
	const account = isRecord(payload) && typeof payload.account === 'string' && FILES_ACCOUNT.test(payload.account) ? payload.account : null;
	return { ...preparedFrom(payload), mail: fact('mail'), trial: fact('trial'), account };
}

/**
 * What the API says before a save. Of the support agent's key (api-v1 v1.120): an email follows it, and only the owner
 * has the agent. Of the report pictures (v1.149): the Cloudflare account that is saved now.
 */
export type KeyFacts = { mail: boolean | null; trial: boolean | null; account: string | null };

export type SettingsAnswer = { ok: true; list: ServerSettings } | { ok: false; message: string };

/** The browser's prompt, before any other await, then the list. A refusal of the API is thrown. */
export async function readSettings(prepared: Prepared<PublicKeyCredentialRequestOptions>, signal?: AbortSignal): Promise<SettingsAnswer> {
	const asked = await askPasskey(prepared, signal);
	if (!asked.ok) return asked;
	return { ok: true, list: await settingsCall('read', { credential: asked.credential }, signal) };
}

async function settingsCall(step: 'read' | 'save' | 'clear' | 'recovery-key', body: object, signal?: AbortSignal): Promise<ServerSettings> {
	const list = parseServerSettings(await apiCall(fetch, `/v1/server-settings/${step}`, { method: 'POST', body, signal }));
	if (!list) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	return list;
}

// ---- The recovery key (api-v1 v1.144) ----

/** The prompt that confirms the new recovery key; the server binds it to that key's fingerprint. */
export async function prepareRecoveryKey(): Promise<Prepared<PublicKeyCredentialRequestOptions>> {
	return preparedFrom(await apiCall(fetch, '/v1/server-settings/challenge', { method: 'POST', body: { purpose: 'recovery-key' } }));
}

/** `fingerprint` is the one the owner saw and compared. */
export function confirmRecoveryKey(credential: CredentialJson, fingerprint: string): Promise<ServerSettings> {
	return settingsCall('recovery-key', { credential, fingerprint });
}

/** Why the recovery key was not confirmed, in the console's words; null leaves it to the API's. */
export function recoveryKeyRefusal(err: unknown): TextKey | null {
	if (!(err instanceof ApiError)) return null;
	if (err.code === 'forbidden') return 'srvset_refused';
	return err.code === 'conflict' || err.code === 'validation' ? 'srvlock_changed' : null;
}

// ---- Limits (api-v1 v1.142) ----

/** What the page of a section shows without a passkey: its limits, and nothing else of the server. */
export type OpenSection = { section: Section; visitorChats: VisitorChats | null };

export async function loadSection(id: SectionId): Promise<OpenSection> {
	const payload = await apiCall(fetch, '/v1/server-settings/challenge', { method: 'POST', body: { purpose: 'save', section: id } });
	const [section] = isRecord(payload) ? parseSection(payload.section) : [];
	if (!isRecord(payload) || section?.id !== id) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	return { section, visitorChats: parseVisitorChats(payload.visitor_chats) };
}

/** The prompt for a save of exactly these changes. */
export async function prepareLimits(section: SectionId, changes: LimitChange[]): Promise<Prepared<PublicKeyCredentialRequestOptions>> {
	return preparedFrom(await apiCall(fetch, '/v1/server-settings/challenge', { method: 'POST', body: { purpose: 'save', section, changes } }));
}

export function saveLimits(credential: CredentialJson, section: SectionId, changes: LimitChange[]): Promise<ServerSettings> {
	return settingsCall('save', { credential, section, changes });
}

// ---- Keys saved here ----

/** The groups that can be saved, and their settings in the form's order. */
export const KEY_GROUPS = {
	'robot-check': ['BOT_API_TURNSTILE_SITE_KEY', 'BOT_API_TURNSTILE_SECRET_KEY'],
	'agent-release-webhook': ['BOT_API_AGENT_RELEASE_WEBHOOK_SECRET'],
	'support-agent': ['BOT_ASSISTANT_API_KEY'],
	'assistant-actions': ['BOT_ASSISTANT_ACTIONS'],
	'report-pictures': ['BOT_FILES_ACCOUNT', 'BOT_FILES_BUCKET', 'BOT_FILES_ACCESS_KEY_ID', 'BOT_FILES_SECRET_ACCESS_KEY']
} as const;
export type KeyGroupId = keyof typeof KEY_GROUPS;
export const KEY_GROUP_IDS = Object.keys(KEY_GROUPS) as KeyGroupId[];

/** The action the API expects of the Turnstile box on this form. */
export const KEYS_CHECK_ACTION = 'server-settings';

/** The group a link names (`/server-settings?set=robot-check`), or null. */
export function keyGroupOf(value: string | null): KeyGroupId | null {
	return oneOf(value, KEY_GROUP_IDS);
}

const KEY_WORDS = { 'robot-check': 'robot_check', 'agent-release-webhook': 'agent_release_webhook', 'support-agent': 'support_agent', 'assistant-actions': 'assistant_actions', 'report-pictures': 'report_pictures' } as const satisfies Record<KeyGroupId, string>;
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
	const names: readonly string[] = KEY_GROUPS[group];
	const rows = list.settings.filter((row) => names.includes(row.name));
	if (rows.some((row) => row.origin === 'host')) return rows.some((row) => row.pending === 'unused') ? 'host_unused' : 'host';
	if (!rows.some((row) => row.editable)) return null;
	const saved = rows.some((row) => row.origin === 'console');
	if (rows.some((row) => row.pending === 'restart')) return saved ? 'saved' : 'cleared';
	if (rows.some((row) => row.pending === 'unused')) return rows.some((row) => row.reason === 'invalid') ? 'invalid' : 'unreadable';
	return saved ? 'set' : 'none';
}

/** The keys that can be saved here or are set on the host, in the page's order. */
export function savedKeys(list: ServerSettings): KeyGroupId[] {
	return KEY_GROUP_IDS.filter((id) => keyState(list, id) !== null);
}

/** The groups that have settings, in the page's order. */
export function settingGroups(list: ServerSettings): { id: SettingGroup; rows: ServerSetting[] }[] {
	return SETTING_GROUPS.map((id) => ({ id, rows: list.settings.filter((row) => row.group === id) })).filter((group) => group.rows.length > 0);
}

const VALUE_MAX = 512;
const WEBHOOK_MIN = 32;
const UNPRINTABLE = /[\u0000-\u001F\u007F-\u009F]/;

const FILES_ACCOUNT = /^[0-9a-f]{32}$/;
/** The settings of the report pictures that are not secret: what each looks like, and what is said of one that does not. */
const FILES_SHAPES = {
	BOT_FILES_ACCOUNT: [FILES_ACCOUNT, 'srvkeys_bad_account'],
	BOT_FILES_BUCKET: [/^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$/, 'srvkeys_bad_bucket'],
	BOT_FILES_ACCESS_KEY_ID: [/^[!-+.0-~-]+$/, 'srvkeys_bad_value']
} as const satisfies Record<string, readonly [RegExp, TextKey]>;
type FilesName = keyof typeof FILES_SHAPES;

/** The parameters of a link to the form of the report pictures. The key has none, neither its ID nor its secret, so it is always pasted. */
const FILES_LINK = { BOT_FILES_ACCOUNT: 'account', BOT_FILES_BUCKET: 'bucket' } as const satisfies Partial<Record<FilesName, string>>;
type LinkedName = keyof typeof FILES_LINK;

/** Why R2 refused the key, by the API's words for it (`msgFiles…` in api/internal/api/server_keys.go). */
const FILES_REFUSALS: Record<string, TextKey> = {
	'Cloudflare did not accept this key; check its ID and its secret': 'srvkeys_files_not_accepted',
	"this key cannot use this bucket; check the bucket's name, and that the key has Object Read & Write for it": 'srvkeys_files_no_access',
	'this account has no bucket with this name': 'srvkeys_files_no_bucket',
	'This key opens every bucket. Make one for this bucket only.': 'srvkeys_files_every_bucket'
};

/** What a link fills in: only values of the right shape, and never the key. */
export function filesFromLink(params: URLSearchParams): Partial<Record<LinkedName, string>> {
	const names = Object.keys(FILES_LINK) as LinkedName[];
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
		return err.code === 'validation' ? (FILES_REFUSALS[err.msg] ?? null) : null;
	}
	if (err.code === 'unavailable' && step === 'prepare') return robot ? 'srvkeys_off_robot' : 'srvkeys_off';
	if (step !== 'save' || group === 'agent-release-webhook' || group === 'assistant-actions') return null;
	if (err.code === 'unavailable') return robot ? 'srvkeys_not_asked' : 'srvkeys_claude_not_asked';
	if (err.code === 'validation') return robot ? 'srvkeys_not_accepted' : 'srvkeys_claude_not_accepted';
	return null;
}
