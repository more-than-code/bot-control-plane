// The Server settings pages (docs/spec-server-settings-page.md, docs/spec-settings-sections.md): who gets them, the
// passkey check in front of them, the main page's sections, the limits, and what a row shows. The menu item is in phone.test.ts.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, afterEach, describe, test } from 'node:test';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { ApiError } from '../src/lib/api.ts';
import { i18n } from '../src/lib/i18n.ts';
import { bellRows } from '../src/lib/bell-rows.ts';
import { parseNotification } from '../src/lib/notification-shape.ts';
import { clearKeys, confirmRecoveryKey, dollars, filesFromLink, keyGroupOf, keyProblem, keysRefusal, keyState, loadSection, parseServerSettings, prepareLimits, prepareRecoveryKey, prepareSettings, readSettings, recoveryKeyRefusal, savedKeys, saveKeys, saveLimits, SECTIONS, SETTING_GROUPS, settingGroups, tableHref, valuesToSave, withoutLinkValues, type KeyGroupId, type SectionId } from '../src/lib/owner-settings.ts';
import { limitGroups, limitState, limitWords } from '../src/lib/limit-words.ts';
import { challengeFresh } from '../src/lib/passkey.ts';
import SettingsPage from '../src/routes/server-settings/+page.svelte';
import SavedKeys from '../src/routes/server-settings/SavedKeys.svelte';
import SettingsList from '../src/routes/server-settings/SettingsList.svelte';
import FilePage from '../src/routes/server-settings/file/+page.svelte';
import SectionPage from '../src/routes/server-settings/[section]/+page.svelte';
import { load } from '../src/routes/server-settings/+layout.ts';
import { load as loadSectionPage } from '../src/routes/server-settings/[section]/+page.ts';
import { envelope, installFetch, runPageLoad } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';
import WithVisit from './stubs/WithVisit.svelte';

const PAGE = 'http://console.example/server-settings';
const savedFetch = globalThis.fetch;
const savedNavigator = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/ class="[^"]*"/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();
const ANSWER = {
	features: [
		{ id: 'google_sign_in', on: true },
		{ id: 'email_sign_in', on: false }
	],
	settings: [
		{ name: 'BOT_API_RESEND_API_KEY', group: 'mail', secret: true, set: true, source: 'file' },
		{ name: 'BOT_SECRETS_KEY', group: 'secrets', secret: true, set: true, source: 'value' },
		{ name: 'DATABASE_URL', group: 'database', secret: true, set: false },
		{ name: 'BOT_API_MAIL_FROM', group: 'mail', secret: false, set: true, value: 'Deploybot <no-reply@example.com>' },
		{ name: 'BOT_API_MAIL_REPLY_TO', group: 'mail', secret: false, set: false },
		{ name: 'BOT_API_ENROLL_REQUEST_TTL', group: 'agents', secret: false, set: false, default: '15' }
	]
};

/** A page inside the visit of the layout, the main one, `file` or a section's: before the passkey, or with the list it opened. */
const page = (answer?: unknown, section?: SectionId | 'file') =>
	render(WithVisit as never, { props: { page: section === 'file' ? FilePage : section ? SectionPage : SettingsPage, list: answer ? parseServerSettings(answer) : null, props: { data: { section } } } as never }).body;

function installPasskey(get: (options: CredentialRequestOptions) => Promise<unknown>) {
	Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { credentials: { get } } });
}
const credential = {
	id: 'AQID',
	rawId: new Uint8Array([1, 2, 3]).buffer,
	type: 'public-key',
	response: { clientDataJSON: new Uint8Array([4]).buffer, authenticatorData: new Uint8Array([5]).buffer, signature: new Uint8Array([6]).buffer }
};

// The kit writes a limit in the language of the page, `<html lang>`.
const savedDocument = globalThis.document;
(globalThis as { document?: unknown }).document = { documentElement: { lang: 'en' } };

describe('the Server settings page', { concurrency: false }, () => {
	after(() => {
		(globalThis as { document?: unknown }).document = savedDocument;
		globalThis.fetch = savedFetch;
		if (savedNavigator) Object.defineProperty(globalThis, 'navigator', savedNavigator);
	});
	afterEach(() => i18n.setLocale('en'));

	test('the load asks the API nothing, and only the owner gets the page', async () => {
		const calls = installFetch(() => envelope({}));
		const run = (more: object) => Promise.resolve().then(() => runPageLoad(load as never, { url: PAGE, ...more } as never));
		const as = (owner: boolean | undefined) => Promise.resolve().then(() => (load as unknown as (event: object) => Promise<unknown>)({ url: new URL(PAGE), parent: async () => ({ user: { id: 'x' }, owner }) }));
		assert.deepEqual(await as(true), {});
		for (const owner of [false, undefined]) await assert.rejects(as(owner), (err) => isHttpError(err) && err.status === 404 && err.body.message === 'Not Found');
		await assert.rejects(run({ user: null }), (err) => isRedirect(err) && err.location === '/signin?next=%2Fserver-settings');
		assert.equal(calls.length, 0);
	});

	test('one challenge, one prompt, one read, and never the 5-minute check', async () => {
		const prompts: CredentialRequestOptions[] = [];
		installPasskey(async (options) => (prompts.push(options), credential));
		const calls = installFetch((call) => envelope(call.url.pathname.endsWith('/challenge') ? { options: { challenge: 'AQID', userVerification: 'required' } } : ANSWER));
		const answer = await readSettings(await prepareSettings());
		assert.ok(answer.ok);
		assert.deepEqual(calls.map((call) => `${call.method} ${call.url.pathname}`), ['POST /v1/server-settings/challenge', 'POST /v1/server-settings/read']);
		assert.equal(prompts.length, 1);
		assert.equal(prompts[0]?.publicKey?.userVerification, 'required');
		assert.equal(JSON.parse(calls[1]?.body ?? '{}').credential.id, 'AQID');
	});

	test('a closed prompt reads nothing, and a refusal of the API is thrown', async () => {
		const options = () => envelope({ options: { challenge: 'AQID' } });
		let calls = installFetch(options);
		installPasskey(async () => Promise.reject(new DOMException('no', 'NotAllowedError')));
		assert.deepEqual(await readSettings(await prepareSettings()), { ok: false, message: 'The passkey prompt was closed or timed out. Try again.' });
		assert.equal(calls.length, 1);
		installPasskey(async () => credential);
		calls = installFetch((call) => (call.url.pathname.endsWith('/read') ? envelope(null, 403, 'forbidden', 'the passkey check failed') : options()));
		await assert.rejects(prepareSettings().then((ready) => readSettings(ready)), (err) => err instanceof ApiError && err.status === 403);
	});

	test('a challenge is used within its two minutes', () => {
		const at = 1_000_000;
		assert.deepEqual([0, 89_999, 90_000].map((age) => challengeFresh({ options: null, at }, at + age)), [true, true, false]);
		assert.equal(challengeFresh(null), false);
	});

	test('a value on a secret is dropped, and a row that is not plainly open is a secret', () => {
		const list = parseServerSettings({
			features: [],
			settings: [
				{ name: 'A_KEY', group: 'mail', secret: true, set: true, source: 'value', value: 'leak', default: 'leak' },
				{ name: 'B_KEY', group: 'mail', set: true, value: 'leak' },
				{ name: 'C', group: 'other', secret: false, set: true, value: 'x' },
				{ name: '<b>', group: 'mail', secret: false, set: true, value: 'x' }
			]
		});
		assert.deepEqual(list?.settings.map((row) => row.name), ['A_KEY', 'B_KEY']);
		assert.doesNotMatch(JSON.stringify(list), /leak/);
		assert.equal(parseServerSettings({ settings: null, features: [] }), null);
	});

	test('before the check the page has no list and no setting, and says it will ask', async () => {
		setPageUrl(PAGE);
		const html = page();
		assert.match(text(html), /Server settings What this server uses\. Only you see this page\..*asks for your passkey each time you open it/);
		assert.doesNotMatch(html, /BOT_|<table/);
	});

	test('the rows in three languages, with nothing to change a setting', async () => {
		const show = () => render(SettingsList as never, { props: { list: parseServerSettings(ANSWER) } as never }).body;
		const html = text(show());
		assert.match(html, /Database .*DATABASE_URL .*Not set.*Email .*BOT_API_RESEND_API_KEY .*Set from a file.*BOT_API_MAIL_FROM .*Deploybot &lt;no-reply@example\.com>.*BOT_API_MAIL_REPLY_TO .*Not set.*Secrets and logins .*BOT_SECRETS_KEY .*Set as a value.*Agents and hosts .*BOT_API_ENROLL_REQUEST_TTL .*Default 15/);
		assert.doesNotMatch(show(), /<(form|button|input|a)\b/);
		await i18n.setLocale('zh-CN');
		assert.match(text(show()), /邮件 .*BOT_API_RESEND_API_KEY .*已设置 来自文件/);
		await i18n.setLocale('zh-TW');
		assert.match(text(show()), /資料庫 .*預設 15/);
	});

	// ---- The main page and the limits (api-v1 v1.142, docs/spec-settings-sections.md) ----

	const limit = (key: string, section: SectionId, kind: string, value: string, more: object = {}) => ({ key, section, kind, editable: true, value, default: value, source: 'default', env: key.toUpperCase(), min: '0', max: '1000', zero: true, ...more });
	const FULL = {
		features: [
			{ id: 'google_sign_in', on: true },
			{ id: 'github_sign_in', on: false },
			{ id: 'mail', on: true },
			{ id: 'stored_secrets', on: true },
			{ id: 'report_pictures', on: false }
		],
		settings: [
			...ANSWER.settings,
			{ name: 'BOT_ASSISTANT_API_KEY', group: 'server', secret: true, set: true, origin: 'console', editable: true },
			{ name: 'BOT_FEEDBACK_URL', group: 'server', secret: false, set: true, value: 'https://dd.example', origin: 'host' },
			{ name: 'BOT_SEAL_KEY', group: 'secrets', secret: true, set: true, source: 'file', origin: 'host' },
			{ name: 'BOT_API_AGENT_RELEASE_WEBHOOK_SECRET', group: 'agents', secret: true, set: false, editable: true }
		],
		sections: [
			{ id: 'visitor-chats', limits: [limit('visitor_chats_day_usd', 'visitor-chats', 'usd', '5', { effect: 'elsewhere' })] },
			{ id: 'assistant', limits: [limit('bot_assistant_day_budget_usd', 'assistant', 'usd', '20'), limit('bot_assistant_person_day_messages', 'assistant', 'count', '0')], spent: 1_230_000, resets_at: '2026-12-30T00:00:00Z' },
			{ id: 'email', limits: [limit('bot_api_mail_daily_cap', 'email', 'count', '90'), limit('bot_api_mail_problem_gap_minutes', 'email', 'duration', '30m')] },
			{ id: 'reports', limits: [limit('bot_feedback_day_reports', 'reports', 'count', '100')] },
			{ id: 'server', limits: [limit('bot_api_database_manual_runs_hour', 'server', 'count', '4'), limit('bot_api_database_manual_keep_days', 'server', 'duration', '14d'), limit('bot_api_deploy_lines_keep_days', 'server', 'duration', '30d'), limit('bot_api_sql_runs_hour', 'server', 'count', '40')] }
		],
		visitor_chats: { key: true, connected: true, spent: 420_000, resets_at: '2026-12-30T00:00:00Z' }
	};

	test('the main page has everything on it, in the order of its sidebar', async () => {
		setPageUrl(PAGE);
		const html = page(FULL);
		// Under each section's title the sidebar has the titles in it, and each leads to its element.
		const sidebar = html.slice(html.indexOf('data-slot="section-nav-sidebar"'), html.indexOf('data-slot="section-nav-content"'));
		const entries = [...sidebar.matchAll(/<a\b[^>]*href="#([\w-]+)"/g)].map((match) => match[1]);
		assert.deepEqual(entries, ['key-agent-release-webhook', 'key-support-agent', 'visitor-key', ...SECTIONS.map((id) => `limit-${id}`), 'features', 'file']);
		const content = html.slice(html.indexOf('data-slot="section-nav-content"'));
		const drawn = [...content.matchAll(/\bid="([\w-]+)"/g)].map((match) => match[1]);
		assert.deepEqual(drawn.filter((id) => entries.includes(id)), entries);
		assert.match(text(sidebar), /What you can save here Agent release webhook Assistant Key for the demo server Limits Visitors’ chats Assistant Email Reports about Deploybot Server and database Set on the server Features The server’s file/);
		const said = text(html);
		for (const row of ['Visitors’ chats US$5.00 a day · US$0.42 spent today Change', 'Assistant US$20.00 a day · US$1.23 spent today Change', 'Email At most 90 emails a day', 'Reports about Deploybot At most 100 reports a day', 'Server and database At most 4 backups by hand an hour · 40 SQL runs an hour', 'Set on the server Features Google sign-in On GitHub sign-in Off', 'The server’s file 2 settings are set there']) assert.ok(said.includes(row), `${row} in ${said}`);
		assert.deepEqual([...html.matchAll(/href="\/server-settings\/([\w-]+)"/g)].map((match) => match[1]), [...SECTIONS, 'file']);
		assert.doesNotMatch(html, /<input|<table|BOT_/);
		const state = (more: object, id: SectionId) => limitState(parseServerSettings({ ...FULL, ...more })!, id);
		assert.equal(state({ visitor_chats: { key: false, connected: false } }, 'visitor-chats'), 'The demo server is not connected');
		assert.equal(state({ visitor_chats: { key: true, connected: false } }, 'visitor-chats'), 'US$5.00 a day');
		assert.equal(state({ settings: [] }, 'assistant'), 'Off');
		assert.equal(state({ settings: [] }, 'reports'), 'Off');
		await i18n.setLocale('zh-CN');
		assert.match(text(page(FULL)), /访客对话 每天 US\$5\.00 · 今天已花费 US\$0\.42 更改/);
		await i18n.setLocale('zh-TW');
		assert.match(text(page(FULL)), /訪客對話 每天 US\$5\.00 · 今天已花費 US\$0\.42 變更/);
	});

	test('the server’s file has a page of its own with every row, and says once how to change one', async () => {
		setPageUrl(`${PAGE}/file`);
		const before = page(undefined, 'file');
		assert.match(text(before), /Set on the server Deploybot reads these from a file on the server when it starts\. To change one, change the file and start the server again\..*asks for your passkey each time you open it/);
		assert.doesNotMatch(before, /BOT_|<table/);
		const html = page(FULL, 'file');
		const groups = settingGroups(parseServerSettings(FULL)!);
		assert.deepEqual(groups.map((group) => group.id), ['server', 'database', 'mail', 'secrets', 'agents']);
		const sidebar = html.slice(html.indexOf('data-slot="section-nav-sidebar"'), html.indexOf('data-slot="section-nav-content"'));
		const content = html.slice(html.indexOf('data-slot="section-nav-content"'));
		for (const { id } of groups) {
			assert.ok(sidebar.includes(`href="#${id}"`), id);
			assert.ok(content.includes(`id="${id}"`), id);
		}
		const names = FULL.settings.map((row) => row.name);
		for (const name of names) assert.equal(content.split(`>${name}<`).length - 1, 1, name);
		assert.equal(text(html).split('change the file').length - 1, 1);
		assert.match(text(content), /BOT_ASSISTANT_API_KEY .*?Set saved here/);
		assert.doesNotMatch(content, /<(form|button|input)\b/);
	});

	test('an old link to a table leads to it on the new page, and asks nothing on the way', () => {
		for (const id of SETTING_GROUPS) assert.equal(tableHref(`#${id}`), `/server-settings/file#${id}`);
		for (const hash of ['', '#', '#features', '#limits', '#visitor-key', '#__proto__']) assert.equal(tableHref(hash), null);
		setPageUrl(`${PAGE}#database`);
		assert.doesNotMatch(text(page()), /asks for your passkey/);
	});

	test('no key to save or to show: no such section', () => {
		assert.deepEqual(savedKeys(parseServerSettings(ANSWER)!), []);
		setPageUrl(PAGE);
		assert.doesNotMatch(page(ANSWER), /id="keys"|href="#(key-|visitor-key)|What you can save here/);
	});

	test('the link to the visitors’ amount leads to its page, and asks nothing on the way', () => {
		setPageUrl(`${PAGE}?set=visitor-chats`);
		assert.doesNotMatch(text(page()), /asks for your passkey/);
		setPageUrl(`${PAGE}#visitor-key`);
		assert.match(text(page()), /asks for your passkey/);
	});

	test('only a part with limits has a page of its own', async () => {
		const open = (section: string) => (loadSectionPage as unknown as (event: object) => Promise<unknown>)({ params: { section }, parent: async () => ({}) });
		for (const id of SECTIONS) assert.deepEqual(await open(id), { section: id });
		for (const id of ['__proto__', 'Email']) await assert.rejects(open(id), (err) => isRedirect(err) && err.location === '/server-settings');
		for (const [id, table] of [['sign-in', 'sign_in'], ['hosts', 'agents'], ['secrets', 'secrets']]) await assert.rejects(open(id!), (err) => isRedirect(err) && err.location === `/server-settings/file#${table}`);
	});

	test('a page of limits says what was spent, and has no key and no other setting', async () => {
		setPageUrl(`${PAGE}/assistant`);
		const html = text(page(FULL, 'assistant'));
		assert.match(html, /Assistant What the AI assistant in this console may cost.*Spent today: US\$1\.23\. It starts again at .*Spending caps, in US dollars .*Everyone together, a day .*A third is kept for people.*Limits .*Messages of one person, a day .*No limit on messages/);
		assert.doesNotMatch(html, /BOT_API_RESEND|What you can save here/);
		setPageUrl(`${PAGE}/visitor-chats`);
		const chats = (more: object) => page({ ...FULL, visitor_chats: { ...FULL.visitor_chats, ...more } }, 'visitor-chats');
		assert.match(text(chats({})), /US\$0\.42.*Both chats together, a day .*30 days would cost US\$150\.00/);
		assert.match(text(chats({ connected: false })), /has not reported for a while/);
		assert.doesNotMatch(text(chats({ connected: false })), /US\$0\.42/);
		assert.match(chats({ key: false, connected: false }), /first make the key for the demo server[\s\S]*href="\/server-settings#visitor-key"/);
		setPageUrl(`${PAGE}/server`);
		assert.match(text(page(FULL, 'server')), /Server and database .*Limits .*Backups by hand of one database, an hour .*SQL runs on one database, an hour .*How long copies stay .*Backups made by hand .*never the newest three/);
		await i18n.setLocale('zh-TW');
		setPageUrl(`${PAGE}/email`);
		assert.match(text(page(FULL, 'email')), /電子郵件 .*每天的全部電子郵件 .*寄給同一人的兩封問題郵件之間/);
	});

	test('every limit the API has is named here, in one group of its section', () => {
		// api/internal/limits names them; a limit without a name would show its key.
		const source = readFileSync(new URL('../../api/internal/limits/limits.go', import.meta.url), 'utf8');
		const keys = new Set([...source.matchAll(/^\t[A-Z]\w+ += "([a-z0-9_]+)"$/gm)].map((match) => match[1]));
		assert.ok(keys.size > 1);
		assert.deepEqual(Object.keys(limitWords()).sort(), [...keys].sort());
		assert.deepEqual(limitGroups().flatMap((group) => group.keys).sort(), [...keys].sort());
		// Backups kept longer and a longer copy are a raise, as in the API's `Raises`; the waits between emails are not.
		assert.deepEqual(Object.entries(limitWords()).filter(([, words]) => words.limit).map(([key]) => key), ['bot_api_database_manual_keep_days', 'bot_api_deploy_lines_keep_days', 'bot_api_volume_copy_minutes']);
	});

	test('a link to a section reads its limits without a passkey, and a save is bound to its changes', async () => {
		const prompts: unknown[] = [];
		installPasskey(async (options) => (prompts.push(options), credential));
		const changes = [{ key: 'bot_api_mail_daily_cap', value: '80', was: '90' }];
		const calls = installFetch((call) => {
			const body = JSON.parse(call.body ?? '{}');
			if (call.url.pathname.endsWith('/save')) return envelope(FULL);
			return envelope({ section: FULL.sections.find((one) => one.id === body.section), ...(body.changes ? { options: { challenge: 'AQID' } } : {}) });
		});
		for (const id of SECTIONS) assert.equal((await loadSection(id)).section.id, id);
		assert.equal(prompts.length, 0);
		calls.length = 0;
		await prepareLimits('email', changes);
		const answered = { id: 'AQID', rawId: 'AQID', type: 'public-key', clientExtensionResults: {}, response: {} };
		assert.equal((await saveLimits(answered, 'email', changes)).sections.length, 5);
		assert.deepEqual(calls.map((call) => [call.url.pathname.split('/').at(-1), JSON.parse(call.body ?? '{}')]), [
			['challenge', { purpose: 'save', section: 'email', changes }],
			['save', { credential: answered, section: 'email', changes }]
		]);
		installFetch(() => envelope({ section: FULL.sections[0] }));
		await assert.rejects(loadSection('email'), (err) => err instanceof ApiError);
	});

	test('a limit of another shape is left out', () => {
		const odd = (more: object) => parseServerSettings({ ...FULL, sections: [{ id: 'email', limits: [{ ...limit('bot_api_mail_daily_cap', 'email', 'count', '90'), ...more }] }] })!.sections[0]?.limits.length;
		assert.equal(odd({}), 1);
		for (const more of [{ key: '__proto__' }, { key: 'A' }, { kind: 'text' }, { value: 5 }, { value: 'x'.repeat(101) }]) assert.equal(odd(more), 0, JSON.stringify(more));
		assert.deepEqual(parseServerSettings({ ...FULL, sections: [{ id: 'later', limits: [] }] })!.sections, []);
	});

	// ---- What the saved secrets are locked with (api-v1 v1.144, docs/spec-keys-in-kms.md) ----

	const PRINT = '0123 4567 89ab cdef 0123 4567 89ab cdef';
	const OTHER = 'ffff 4567 89ab cdef 0123 4567 89ab cdef';
	const locked = (more: object = {}, recovery: object = {}) => ({ ...FULL, keys: { service: 'ready', old: 3, total: 120, old_keys_needed_until: null, recovery: { fingerprint: PRINT, new_fingerprint: null, ...recovery }, ...more } });

	test('the keys of the saved secrets: how far the move is, and the recovery key', async () => {
		setPageUrl(PAGE);
		const html = page(locked({ old_keys_needed_until: '2027-01-20T12:00:00Z' }));
		assert.match(html, /href="#aws-key"[\s\S]*href="#recovery-key"/);
		assert.match(text(html), /What locks your saved secrets Key in AWS Working .* Still on the old keys: 3 of 120\. They move by themselves\. Keep your copy of the old keys until .*20.*Recovery key Confirmed .*Fingerprint of the key in use 0123 4567/);
		assert.doesNotMatch(html, /aria-label="Confirm: Recovery key"/);
		assert.match(text(page(locked({ old: 0 }))), /Every saved secret is locked with this key/);
		assert.match(text(page(locked({ service: 'refused' }))), /Key in AWS Refused .*AWS refuses this server/);
		assert.match(text(page(locked({ service: 'unreachable' }))), /Key in AWS No answer .*AWS does not answer/);
		// Until the first one is confirmed nothing moves, so the page does not say that it does.
		const first = page(locked({}, { fingerprint: null, new_fingerprint: OTHER }));
		assert.match(text(first), /Recovery key Waits for you .*Nothing is locked with the key in AWS until you confirm.*Fingerprint of the new key ffff 4567/);
		assert.match(first, /aria-label="Confirm: Recovery key"/);
		assert.doesNotMatch(text(first), /Still on the old keys|key in use/);
		const second = text(page(locked({}, { new_fingerprint: OTHER })));
		assert.match(second, /not used until you confirm it.*key in use 0123.*new key ffff/);
		assert.doesNotMatch(second, /They move by themselves/);
		assert.match(text(page(locked({ old_keys_unknown: true }))), /can’t tell if it is its own/);
		await i18n.setLocale('zh-CN');
		assert.match(text(page(locked())), /AWS 中的密钥 正常 .*恢复密钥 已确认/);
		await i18n.setLocale('zh-TW');
		assert.match(text(page(locked())), /AWS 中的金鑰 正常 .*復原金鑰 已確認/);
	});

	test('no such section without a key in AWS, and nothing odd is shown', () => {
		setPageUrl(PAGE);
		for (const answer of [FULL, locked({ service: 'off' }), locked({ old: -1 }), { ...FULL, keys: null }]) assert.doesNotMatch(page(answer), /id="locks"|#aws-key/);
		assert.equal(parseServerSettings(locked({}, { fingerprint: '<b>', new_fingerprint: 5 }))!.locks?.recovery, null);
	});

	test('a recovery key is confirmed by the fingerprint that was shown', async () => {
		const calls = installFetch((call) => envelope(call.url.pathname.endsWith('/challenge') ? { options: { challenge: 'AQID' }, mail: true } : locked()));
		await prepareRecoveryKey();
		const answered = { id: 'AQID', rawId: 'AQID', type: 'public-key', clientExtensionResults: {}, response: {} };
		assert.equal((await confirmRecoveryKey(answered, PRINT)).locks?.recovery, PRINT);
		assert.deepEqual(calls.map((call) => [call.url.pathname, JSON.parse(call.body ?? '{}')]), [
			['/v1/server-settings/challenge', { purpose: 'recovery-key' }],
			['/v1/server-settings/recovery-key', { credential: answered, fingerprint: PRINT }]
		]);
		const said = (code: string) => recoveryKeyRefusal(new ApiError(409, code, 'raw'));
		assert.deepEqual(['conflict', 'validation', 'forbidden', 'unavailable'].map(said), ['srvlock_changed', 'srvlock_changed', 'srvset_refused', null]);
	});

	// ---- Keys saved here (api-v1 v1.118, docs/spec-server-keys-in-console.md) ----

	const SITE = 'BOT_API_TURNSTILE_SITE_KEY';
	const SECRET = 'BOT_API_TURNSTILE_SECRET_KEY';
	const HOOK = 'BOT_API_AGENT_RELEASE_WEBHOOK_SECRET';
	const withKeys = (site: object, secret: object, hook: object) => ({
		features: [],
		settings: [
			{ name: SITE, group: 'sign_in', secret: false, set: false, ...site },
			{ name: SECRET, group: 'sign_in', secret: true, set: false, ...secret },
			{ name: HOOK, group: 'agents', secret: true, set: false, ...hook }
		]
	});
	const EDIT = { editable: true };
	const shown = (answer: unknown) => render(SavedKeys as never, { props: { list: parseServerSettings(answer), oncleared: () => {}, onvisitorkey: () => {}, onlost: () => false } as never }).body;

	test('what a group says, from its settings', () => {
		const state = (site: object, secret: object, group: KeyGroupId = 'robot-check') => keyState(parseServerSettings(withKeys(site, secret, {}))!, group);
		const on = { ...EDIT, origin: 'console' };
		assert.equal(state(EDIT, EDIT), 'none');
		assert.equal(state({ ...on, set: true }, { ...on, set: true }), 'set');
		assert.equal(state({ ...on, pending: 'restart' }, { ...on, pending: 'restart' }), 'saved');
		assert.equal(state({ ...EDIT, set: true, pending: 'restart' }, { ...EDIT, set: true, pending: 'restart' }), 'cleared');
		assert.equal(state({ ...on, pending: 'unused', reason: 'unreadable' }, { ...on, pending: 'unused', reason: 'unreadable' }), 'unreadable');
		assert.equal(state({ ...on, pending: 'unused', reason: 'invalid' }, { ...on, pending: 'unused', reason: 'invalid' }), 'invalid');
		// One name set on the host makes the whole group the host's.
		assert.equal(state({}, { set: true, origin: 'host', source: 'file' }), 'host');
		assert.equal(state({ pending: 'unused', reason: 'host' }, { set: true, origin: 'host', pending: 'unused', reason: 'host' }), 'host_unused');
		// A server from before v1.118 names neither.
		assert.equal(state({}, {}), null);
		assert.equal(keyState(parseServerSettings(ANSWER)!, 'robot-check'), null);
	});

	test('the keys that can be saved, with their actions, in three languages', async () => {
		const answer = withKeys(EDIT, EDIT, { ...EDIT, set: true, origin: 'console' });
		const html = shown(answer);
		assert.match(text(html), /What you can save here Robot check Not set Asks people .* Nothing is saved yet\. Set Agent release webhook Set .* Saved here and in use\. Replace Clear/);
		assert.match(html, /href="\/server-settings\?set=robot-check"[^>]*aria-label="Set: Robot check"|aria-label="Set: Robot check"[^>]*href="\/server-settings\?set=robot-check"/);
		const host = text(shown(withKeys({}, { set: true, origin: 'host' }, { set: true, origin: 'host', pending: 'unused', reason: 'host' })));
		assert.match(host, /Robot check Set on the host .*take it out of that file.*What you saved here is not used/);
		assert.doesNotMatch(host, /Replace|Clear/);
		assert.equal(text(shown(ANSWER)), '');
		await i18n.setLocale('zh-CN');
		assert.match(text(shown(answer)), /可以在这里保存的设置 机器人验证 未设置/);
		await i18n.setLocale('zh-TW');
		assert.match(text(shown(answer)), /可以在這裡儲存的設定 .*Agent 發行 webhook 已設定.*取代 清除/);
	});

	test('a row says when its value was saved here', () => {
		const show = (row: object) => text(render(SettingsList as never, { props: { list: parseServerSettings(withKeys(row, {}, {})) } as never }).body);
		const saved = { ...EDIT, set: true, value: 'site', origin: 'console' };
		assert.match(show(saved), /BOT_API_TURNSTILE_SITE_KEY site saved here/);
		assert.match(show({ ...saved, pending: 'restart' }), /site changes when the server restarts/);
		assert.match(show({ ...saved, pending: 'unused', reason: 'invalid' }), /site saved here, but not in use/);
	});

	test('a link opens the form alone, and asks the API nothing before it shows', () => {
		const calls = installFetch(() => envelope({}));
		setPageUrl(`${PAGE}?set=robot-check`);
		const html = page();
		assert.match(text(html), /Save the robot check keys Asks people to show they are not a robot/);
		assert.match(html, /id="BOT_API_TURNSTILE_SITE_KEY"/);
		assert.match(text(html), /Site key .*Secret key .*Cloudflare’s box appears here once you enter the site key/);
		assert.doesNotMatch(text(html), /asks for your passkey each time/);
		setPageUrl(`${PAGE}?set=agent-release-webhook`);
		assert.match(text(page()), /Save the agent release webhook secret .*Webhook secret/);
		// An unknown name opens the page as usual.
		assert.equal(keyGroupOf('mail'), null);
		setPageUrl(`${PAGE}?set=mail`);
		assert.match(text(page()), /asks for your passkey each time/);
		assert.equal(calls.length, 0);
	});

	test('a save and a clear name their step and group, and send what was typed once', async () => {
		const calls = installFetch((call) => envelope(call.url.pathname.endsWith('/challenge') ? { options: { challenge: 'AQID' } } : ANSWER));
		await prepareSettings('save', 'robot-check');
		await prepareSettings('clear', 'agent-release-webhook');
		const answered = { id: 'AQID', rawId: 'AQID', type: 'public-key', clientExtensionResults: {}, response: {} };
		await saveKeys(answered, { [SITE]: 's', [SECRET]: 'k' }, 'token');
		await saveKeys(answered, { [HOOK]: 'h' }, '');
		await clearKeys(answered, 'robot-check');
		assert.deepEqual(calls.map((call) => [call.url.pathname.split('/').at(-1), JSON.parse(call.body ?? '{}')]), [
			['challenge', { purpose: 'save', group: 'robot-check' }],
			['challenge', { purpose: 'clear', group: 'agent-release-webhook' }],
			['save', { credential: answered, values: { [SITE]: 's', [SECRET]: 'k' }, proof: 'token' }],
			['save', { credential: answered, values: { [HOOK]: 'h' } }],
			['clear', { credential: answered, group: 'robot-check' }]
		]);
	});

	test('a form opened by its link says what the setting is for, and leads back to Server settings (DD mkqy)', async () => {
		const about = { 'robot-check': 'Asks people to show', 'agent-release-webhook': 'GitHub tells this server', 'support-agent': 'The AI assistant answers', 'assistant-actions': 'The assistant can prepare a deploy, a rollback, a restart and the like. Nothing happens until the person presses Confirm.', 'report-pictures': 'Keeps small, encrypted copies of the pictures people send' };
		for (const [group, says] of Object.entries(about)) {
			setPageUrl(`${PAGE}?set=${group}`);
			const html = page();
			assert.ok(text(html).includes(says), group);
			assert.match(html, /<a data-slot="breadcrumb-link"[^>]*href="\/server-settings"[^>]*>[\s\S]*?Server settings/, group);
			assert.match(text(html), /Only you, the owner, can (save|change) it/, group);
		}
		setPageUrl(PAGE);
		const list = page();
		assert.match(list, /data-slot="breadcrumb-text"[^>]*>Account menu</);
		assert.doesNotMatch(list, /data-slot="breadcrumb-link"/);
	});

	test('the site key that is sent is the one Cloudflare’s box was shown with', () => {
		assert.deepEqual(valuesToSave('robot-check', { [SITE]: 'typed-later', [SECRET]: ' k\n' }, 'in-the-box'), { [SITE]: 'in-the-box', [SECRET]: 'k' });
		assert.deepEqual(valuesToSave('agent-release-webhook', { [HOOK]: ' h ' }, ''), { [HOOK]: 'h' });
	});

	test('values and refusals in the console’s own words', () => {
		assert.equal(keyProblem('robot-check', ' 0x4AAA \n'), null);
		assert.equal(keyProblem('robot-check', 'a\nb'), 'srvkeys_bad_value');
		assert.equal(keyProblem('robot-check', 'x'.repeat(513)), 'srvkeys_bad_value');
		assert.equal(keyProblem('agent-release-webhook', 'x'.repeat(31)), 'srvkeys_short');
		assert.equal(keyProblem('agent-release-webhook', 'x'.repeat(32)), null);
		const said = (status: number, code: string, step: 'prepare' | 'save' | 'clear', group: KeyGroupId = 'robot-check') => keysRefusal(new ApiError(status, code, 'raw'), group, step);
		assert.equal(said(400, 'validation', 'save'), 'srvkeys_not_accepted');
		assert.equal(said(400, 'validation', 'save', 'agent-release-webhook'), null);
		assert.equal(said(503, 'unavailable', 'save'), 'srvkeys_not_asked');
		assert.equal(said(503, 'unavailable', 'prepare'), 'srvkeys_off_robot');
		assert.equal(said(503, 'unavailable', 'prepare', 'agent-release-webhook'), 'srvkeys_off');
		assert.equal(said(409, 'conflict', 'clear'), 'srvkeys_on_host_help');
		assert.equal(said(403, 'forbidden', 'save'), 'srvset_refused');
		assert.equal(keysRefusal(new Error('x'), 'robot-check', 'save'), null);
	});

	test('the support agent’s key: its form, its row, its refusals and its bell', async () => {
		setPageUrl(`${PAGE}?set=support-agent`);
		const form = text(page());
		assert.match(form, /Save the assistant’s key .*Claude API key .*Chats go to the Claude account this key belongs to/);
		// Who gets the agent and whether an email follows are said once the API said so.
		assert.doesNotMatch(form, /only you, the owner|everyone who uses this server|You get an email|sends no email/);
		for (const [answer, facts] of [[{ mail: true, trial: false }, { mail: true, trial: false }], [{}, { mail: null, trial: null }]] as const) {
			installFetch(() => envelope({ options: { challenge: 'AQID' }, ...answer }));
			const { mail, trial } = await prepareSettings('save', 'support-agent');
			assert.deepEqual({ mail, trial }, facts);
		}

		const row = (key: object) => text(shown({ features: [], settings: [{ name: 'BOT_ASSISTANT_API_KEY', group: 'server', secret: true, set: false, ...key }] }));
		assert.match(row(EDIT), /Assistant Not set The AI assistant answers with a Claude API key of yours/);
		assert.match(row({ ...EDIT, origin: 'console', pending: 'unused', reason: 'invalid' }), /The assistant cannot start with it\. Check BOT_ASSISTANT_MODEL/);

		const said = (status: number, code: string, step: 'prepare' | 'save') => keysRefusal(new ApiError(status, code, 'raw'), 'support-agent', step);
		assert.equal(said(400, 'validation', 'save'), 'srvkeys_claude_not_accepted');
		assert.equal(said(503, 'unavailable', 'save'), 'srvkeys_claude_not_asked');
		assert.equal(said(503, 'unavailable', 'prepare'), 'srvkeys_off');

		const bell = (kind: string) => bellRows([parseNotification({ key: 'k', kind, title: 'API title', detail: 'API detail', href: '/server-settings', at: '2026-12-27T00:00:00Z', read: false, label: 'support-agent' })!], 'UTC')[0];
		assert.equal(bell('server_setting_saved')?.title, 'Saved in Server settings: Assistant');
		assert.match(JSON.stringify(bell('server_setting_saved')), /clear the key, remove passkeys you do not know/);
		assert.doesNotMatch(JSON.stringify(bell('server_setting_cleared')), /clear the key/);
	});

	test('the report pictures: a link fills in the account and the bucket, and never the key (api-v1 v1.149)', async () => {
		const account = '0123456789abcdef0123456789abcdef';
		const good = { set: 'report-pictures', account, bucket: 'deploybot' };
		const link = (more: object) => `${PAGE}?${new URLSearchParams({ ...good, ...more })}`;
		const values = (url: string) => {
			setPageUrl(url);
			const html = page();
			return Object.fromEntries([...html.matchAll(/<input\b[^>]*>/g)].map(([input]) => [/ id="([^"]*)"/.exec(input)?.[1], / value="([^"]*)"/.exec(input)?.[1] ?? '']));
		};
		const key = { BOT_FILES_ACCESS_KEY_ID: '', BOT_FILES_SECRET_ACCESS_KEY: '' };
		assert.deepEqual(values(link({ key: 'k3y', access_key_id: 'k3y', secret: 's3c', BOT_FILES_ACCESS_KEY_ID: 'k3y', BOT_FILES_SECRET_ACCESS_KEY: 's3c' })), { BOT_FILES_ACCOUNT: account, BOT_FILES_BUCKET: 'deploybot', ...key });
		// A value of another shape is left out.
		assert.deepEqual(values(link({ account: 'evil.example.com/abc', bucket: 'a/b' })), { BOT_FILES_ACCOUNT: '', BOT_FILES_BUCKET: '', ...key });
		assert.deepEqual(filesFromLink(new URLSearchParams({ account: account + '\n' })), {});
		// Another group's form takes nothing from a link.
		assert.deepEqual(values(link({ set: 'support-agent' })), { BOT_ASSISTANT_API_KEY: '' });
		assert.equal(withoutLinkValues(new URL(link({}))), '/server-settings?set=report-pictures');
		assert.equal(withoutLinkValues(new URL(`${PAGE}?set=report-pictures`)), null);

		setPageUrl(link({}));
		const form = page();
		assert.match(text(form), /Save where report pictures are kept .*Object Read &(amp;)? Write for this bucket only.*Cloudflare account ID Check that this is your account\. Bucket .*Access key ID .*Secret access key/);
		assert.doesNotMatch(/<input\b[^>]*id="BOT_FILES_SECRET_ACCESS_KEY"[^>]*>/.exec(form)?.[0] ?? '', /type="text"(?![^>]*secret)/);
		for (const [answer, saved] of [[{ account, bucket: 'deploybot' }, account], [{ account: '<b>' }, null], [{}, null]] as const) {
			installFetch(() => envelope({ options: { challenge: 'AQID' }, ...answer }));
			assert.equal((await prepareSettings('save', 'report-pictures')).account, saved);
		}

		const problem = (name: string, value: string) => keyProblem('report-pictures', value, name);
		const names = ['BOT_FILES_ACCOUNT', 'BOT_FILES_BUCKET', 'BOT_FILES_ACCESS_KEY_ID', 'BOT_FILES_SECRET_ACCESS_KEY'];
		const problems = (...typed: string[]) => names.map((name, i) => problem(name, typed[i]));
		assert.deepEqual(problems(`https://${account}.r2.cloudflarestorage.com`, 'Deploybot', 'a b', 'a\nb'), ['srvkeys_bad_account', 'srvkeys_bad_bucket', 'srvkeys_bad_value', 'srvkeys_bad_value']);
		assert.deepEqual(problems(` ${account}\n`, 'deploybot', '0a1b-2.c', 's+/='), [null, null, null, null]);
		const said = (status: number, code: string, step: 'prepare' | 'save', msg = 'raw') => keysRefusal(new ApiError(status, code, msg), 'report-pictures', step);
		assert.deepEqual([said(400, 'validation', 'save'), said(503, 'unavailable', 'save'), said(503, 'unavailable', 'prepare')], [null, 'srvkeys_files_not_asked', 'srvkeys_off_pictures']);
		assert.deepEqual(
			[
				'Cloudflare did not accept this key; check its ID and its secret',
				"this key cannot use this bucket; check the bucket's name, and that the key has Object Read & Write for it",
				'this account has no bucket with this name',
				'This key opens every bucket. Make one for this bucket only.'
			].map((msg) => said(400, 'validation', 'save', msg)),
			['srvkeys_files_not_accepted', 'srvkeys_files_no_access', 'srvkeys_files_no_bucket', 'srvkeys_files_every_bucket']
		);

		const bell = (kind: string) => bellRows([parseNotification({ key: 'k', kind, title: 'API title', detail: 'API detail', href: '/server-settings', at: '2026-12-27T00:00:00Z', read: false })!], 'UTC')[0]?.title;
		assert.equal(bell('report_pictures_failing'), 'Pictures of reports are not kept');
		await i18n.setLocale('zh-CN');
		assert.equal(bell('report_pictures_full'), '存放反馈图片的空间已满');
	});

	test('the key for the demo server stands with the keys (DD 1q3q)', () => {
		const key = (on: boolean) => shown({ ...FULL, visitor_chats: { key: on, connected: false } });
		assert.match(key(true), /id="visitor-key"[\s\S]*New key[\s\S]*Remove key/);
		assert.match(key(false), /id="visitor-key"[\s\S]*Make a key/);
		assert.doesNotMatch(key(false), /Remove key|New key/);
	});

	test('an amount in dollars is shown with its cents', () => {
		assert.deepEqual([0, 5_000_000, 2_500_000, 420_000, 6300].map(dollars), ['US$0.00', 'US$5.00', 'US$2.50', 'US$0.42', 'US$0.0063']);
	});

	test('the bell tells every changed limit, before and after', async () => {
		const item = (more: object) => bellRows([parseNotification({ key: 'k', kind: 'server_limits_saved', title: 'API title', detail: 'API detail', href: '/server-settings/email', at: '2026-12-29T00:00:00Z', read: false, label: 'email', ...more })!], 'UTC')[0];
		const changes = [
			{ name: 'bot_api_mail_daily_cap', from: '90', to: '80' },
			{ name: 'bot_api_mail_problem_gap_minutes', from: '30m', to: '1h' },
			{ name: 'later_limit', from: '1', to: '2' }
		];
		assert.equal(item({ changes })?.title, 'Limits changed in Server settings: Email');
		assert.match(JSON.stringify(item({ changes })), /All emails a day: 90 → 80 · Between two emails about problems to one person: 30 minutes → 1 hour · later_limit: 1 → 2\. If this was not you/);
		assert.match(JSON.stringify(item({ label: 'visitor-chats', changes: [{ name: 'visitor_chats_day_usd', from: '5', to: '2.5' }] })), /Both chats together, a day: US\$5\.00 → US\$2\.50/);
		// Of a shape this console does not know, the API's own words.
		for (const more of [{}, { changes: 'x' }, { changes: [{ name: 1 }] }, { label: 'later', changes }]) assert.equal(item(more)?.title, 'API title');
		await i18n.setLocale('zh-CN');
		assert.match(JSON.stringify(item({ changes })), /每天的全部邮件：90 → 80/);
	});

	test('who may have an SSH relay is picked from a list, in words (api-v1 v1.156)', async () => {
		const relays = limit('bot_relay_owners', 'server', 'choice', 'server_owner', { choices: ['nobody', 'server_owner', 'org_owners', '<b>', 5], min: '', max: '' });
		setPageUrl(`${PAGE}/server`);
		const html = page({ ...FULL, sections: FULL.sections.map((one) => (one.id === 'server' ? { ...one, limits: [...one.limits, relays] } : one)) }, 'server');
		assert.match(text(html), /SSH relays .*Who may have an SSH relay .*Only you can set one up\..*Nobody .*Only me .*Owners of every organization/);
		assert.deepEqual([...html.matchAll(/<option value="([^"]*)"/g)].map((match) => match[1]).filter((value) => /nobody|owner|b/.test(value!)), ['nobody', 'server_owner', 'org_owners']);
		const row = bellRows([parseNotification({ key: 'k', kind: 'server_limits_saved', title: 'API title', detail: 'x', href: '/server-settings/server', at: '2026-12-31T00:00:00Z', read: false, label: 'server', changes: [{ name: 'bot_relay_owners', from: 'server_owner', to: 'org_owners' }] })!], 'UTC')[0];
		assert.match(JSON.stringify(row), /Who may have an SSH relay: Only me → Owners of every organization/);
	});

	test('the bell says who still has the relay of an organization that changed hands', async () => {
		const row = (more: object = {}) => bellRows([parseNotification({ key: 'relay_left:a:b', kind: 'relay_left', title: 'API title', detail: 'x', href: '/orgs/a/relay', at: '2026-12-31T00:00:00Z', read: true, label: 'Shop', person: 'ann@example.com', ...more })!], 'UTC')[0]!;
		assert.equal(row().title, 'ann@example.com can still reach the hosts of Shop over SSH');
		assert.equal(row({ person: '' }).title, 'Someone else can still reach the hosts of Shop over SSH');
		assert.equal(parseNotification({ key: 'k', kind: 'relay_left', title: 'x', detail: 'x', href: '/orgs/a/relay', at: '2026-12-31T00:00:00Z', read: true })?.read, false);
		await i18n.setLocale('zh-TW');
		assert.match(row().title, /仍可透過 SSH 存取 Shop 的主機/);
	});

	test('the bell tells of a save and a clear in the reader’s language', async () => {
		const item = (kind: string, label: string) => parseNotification({ key: 'k', kind, title: 'API title', detail: 'API detail', href: '/server-settings', at: '2026-12-27T00:00:00Z', read: false, label })!;
		const title = (kind: string, label = 'robot-check') => bellRows([item(kind, label)], 'UTC')[0]?.title;
		assert.equal(title('server_setting_saved'), 'Saved in Server settings: Robot check');
		assert.equal(title('server_setting_cleared', 'agent-release-webhook'), 'Cleared in Server settings: Agent release webhook');
		assert.equal(title('server_setting_saved', 'later-group'), 'API title');
		await i18n.setLocale('zh-CN');
		assert.equal(title('server_setting_saved'), '已在服务器设置中保存：机器人验证');
	});
});
