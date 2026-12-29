// The Server settings page (docs/spec-server-settings-page.md, api-v1 v1.102): who gets it, the passkey check in front
// of it, and what a row shows. The menu item is in phone.test.ts.
import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { ApiError } from '../src/lib/api.ts';
import { i18n } from '../src/lib/i18n.ts';
import { bellRows } from '../src/lib/bell-rows.ts';
import { parseNotification } from '../src/lib/notification-shape.ts';
import { clearKeys, dollars, filesFromLink, hasSavedKeys, keyGroupOf, keyProblem, keysRefusal, keyState, parseDollars, parseServerSettings, prepareSettings, readSettings, saveKeys, settingGroups, valuesToSave, withoutLinkValues, type KeyGroupId } from '../src/lib/owner-settings.ts';
import { challengeFresh } from '../src/lib/passkey.ts';
import SettingsPage from '../src/routes/server-settings/+page.svelte';
import SavedKeys from '../src/routes/server-settings/SavedKeys.svelte';
import SettingsList from '../src/routes/server-settings/SettingsList.svelte';
import { load } from '../src/routes/server-settings/+page.ts';
import { envelope, installFetch, runPageLoad } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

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

function installPasskey(get: (options: CredentialRequestOptions) => Promise<unknown>) {
	Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { credentials: { get } } });
}
const credential = {
	id: 'AQID',
	rawId: new Uint8Array([1, 2, 3]).buffer,
	type: 'public-key',
	response: { clientDataJSON: new Uint8Array([4]).buffer, authenticatorData: new Uint8Array([5]).buffer, signature: new Uint8Array([6]).buffer }
};

describe('the Server settings page', { concurrency: false }, () => {
	after(() => {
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
		const html = render(SettingsPage as never, { props: { data: {} } as never }).body;
		assert.match(text(html), /Server settings What this server read when it started\. Only you see this page\..*asks for your passkey each time you open it/);
		assert.doesNotMatch(html, /BOT_|<table/);
	});

	test('the rows and the features in three languages, with nothing to change a setting', async () => {
		setPageUrl(PAGE);
		const html = () => render(SettingsList as never, { props: { list: parseServerSettings(ANSWER) } as never }).body;
		const en = text(html());
		assert.match(en, /Features Google sign-in On Email sign-in Off/);
		assert.match(en, /Database .*DATABASE_URL .*Not set.*Email .*BOT_API_RESEND_API_KEY .*Set from a file.*BOT_API_MAIL_FROM .*Deploybot &lt;no-reply@example\.com>/);
		assert.match(en, /BOT_SECRETS_KEY .*Set as a value.*BOT_API_ENROLL_REQUEST_TTL .*Default 15/);
		assert.doesNotMatch(html(), /<(form|button|input|a)\b/);
		await i18n.setLocale('zh-CN');
		assert.match(text(html()), /功能 Google 登录 开.*BOT_API_RESEND_API_KEY .*已设置 来自文件.*默认 15/);
		await i18n.setLocale('zh-TW');
		assert.match(text(html()), /功能 Google 登入 開.*BOT_API_RESEND_API_KEY .*已設定 來自檔案.*預設 15/);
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
		assert.match(text(shown(answer)), /可以在这里保存的设置 机器人验证 未设置.*Agent 发布 webhook 已设置.*替换 清除/);
		await i18n.setLocale('zh-TW');
		assert.match(text(shown(answer)), /可以在這裡儲存的設定 機器人驗證 未設定.*Agent 發行 webhook 已設定.*取代 清除/);
	});

	test('a row says when its value was saved here', () => {
		const rows = (answer: unknown) => text(render(SettingsList as never, { props: { list: parseServerSettings(answer) } as never }).body);
		const on = { ...EDIT, origin: 'console' };
		assert.match(rows(withKeys({ ...on, set: true, value: 'site-1' }, { ...on, set: true }, { ...on, pending: 'restart' })), /site-1 saved here .*TURNSTILE_SECRET_KEY .*Set saved here .*WEBHOOK_SECRET .*Not set changes when the server restarts/);
		assert.match(rows(withKeys({ ...on, pending: 'unused', reason: 'invalid' }, {}, {})), /Not set saved here, but not in use/);
	});

	test('a link opens the form alone, and asks the API nothing before it shows', () => {
		const calls = installFetch(() => envelope({}));
		setPageUrl(`${PAGE}?set=robot-check`);
		const html = render(SettingsPage as never, { props: { data: {} } as never }).body;
		assert.match(text(html), /Save the robot check keys Asks people to show they are not a robot/);
		assert.match(html, /id="BOT_API_TURNSTILE_SITE_KEY"/);
		assert.match(text(html), /Site key .*Secret key .*Cloudflare’s box appears here once you enter the site key/);
		assert.doesNotMatch(text(html), /each time you open it|Features/);
		setPageUrl(`${PAGE}?set=agent-release-webhook`);
		assert.match(text(render(SettingsPage as never, { props: { data: {} } as never }).body), /Save the agent release webhook secret .*Webhook secret/);
		// An unknown name opens the page as usual.
		assert.equal(keyGroupOf('mail'), null);
		setPageUrl(`${PAGE}?set=mail`);
		assert.match(text(render(SettingsPage as never, { props: { data: {} } as never }).body), /each time you open it/);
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
		const about = { 'robot-check': 'Asks people to show', 'agent-release-webhook': 'GitHub tells this server', 'support-agent': 'The AI assistant answers', 'assistant-actions': 'The assistant can prepare a deploy, a rollback, a restart and the like. Nothing happens until the person presses Confirm.', 'report-pictures': 'Keeps small, encrypted copies of the pictures people send', 'visitor-chats': 'What the AI chats for visitors' };
		for (const [group, says] of Object.entries(about)) {
			setPageUrl(`${PAGE}?set=${group}`);
			const html = render(SettingsPage as never, { props: { data: {} } as never }).body;
			assert.ok(text(html).includes(says), group);
			assert.match(html, /<a data-slot="breadcrumb-link"[^>]*href="\/server-settings"[^>]*>[\s\S]*?Server settings/, group);
			assert.match(text(html), /Only you, the owner, can (save|change) it/, group);
		}
		setPageUrl(PAGE);
		const list = render(SettingsPage as never, { props: { data: {} } as never }).body;
		assert.match(list, /data-slot="breadcrumb-text"[^>]*>Account menu</);
		assert.doesNotMatch(list, /data-slot="breadcrumb-link"/);
	});

	test('each section of the list has the id its entry in the section list links to (DD 657d)', () => {
		const list = parseServerSettings({ ...ANSWER, settings: [...ANSWER.settings, { name: 'BOT_ASSISTANT_API_KEY', group: 'agents', secret: true, set: false, editable: true }] })!;
		const ids = (html: string) => [...html.matchAll(/<section id="([\w-]+)"/g)].map((match) => match[1]);
		assert.equal(hasSavedKeys(list), true);
		assert.deepEqual(ids(render(SavedKeys as never, { props: { list, oncleared: () => {}, onvisitorkey: () => {}, onlost: () => false } as never }).body), ['keys']);
		assert.deepEqual(ids(render(SettingsList as never, { props: { list } as never }).body), ['features', ...settingGroups(list).map((group) => group.id)]);
		assert.deepEqual(settingGroups(list).map((group) => group.id), ['database', 'mail', 'secrets', 'agents']);
		// An older server, where nothing can be saved: no section, so no entry.
		const old = parseServerSettings(ANSWER)!;
		assert.equal(hasSavedKeys(old), false);
		assert.deepEqual(ids(render(SavedKeys as never, { props: { list: old, oncleared: () => {}, onvisitorkey: () => {}, onlost: () => false } as never }).body), []);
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
		const form = text(render(SettingsPage as never, { props: { data: {} } as never }).body);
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

	test('the report pictures: a link fills in what is no secret, and never the password (api-v1 v1.136)', async () => {
		const project = 'abcdefghijabcdefghij';
		const key = 'sb_publishable_abcdefghij_1';
		const good = { set: 'report-pictures', project, key, email: 'files@example.com' };
		const link = (more: object) => `${PAGE}?${new URLSearchParams({ ...good, ...more })}`;
		const values = (url: string) => {
			setPageUrl(url);
			const html = render(SettingsPage as never, { props: { data: {} } as never }).body;
			return Object.fromEntries([...html.matchAll(/<input\b[^>]*>/g)].map(([input]) => [/ id="([^"]*)"/.exec(input)?.[1], / value="([^"]*)"/.exec(input)?.[1] ?? '']));
		};
		assert.deepEqual(values(link({ password: 'p4ss', BOT_FILES_PASSWORD: 'p4ss' })), { BOT_FILES_PROJECT: project, BOT_FILES_KEY: key, BOT_FILES_EMAIL: 'files@example.com', BOT_FILES_PASSWORD: '' });
		// A value of another shape is left out.
		const odd = values(link({ project: 'evil.example.com/abc', key: 'sb_secret_abcdefghijkl', email: 'a@b.example, c@d.example' }));
		assert.deepEqual(odd, { BOT_FILES_PROJECT: '', BOT_FILES_KEY: '', BOT_FILES_EMAIL: '', BOT_FILES_PASSWORD: '' });
		assert.deepEqual(filesFromLink(new URLSearchParams({ project: project + '\n' })), {});
		// Another group's form takes nothing from a link.
		assert.deepEqual(values(link({ set: 'support-agent' })), { BOT_ASSISTANT_API_KEY: '' });
		assert.equal(withoutLinkValues(new URL(link({}))), '/server-settings?set=report-pictures');
		assert.equal(withoutLinkValues(new URL(`${PAGE}?set=report-pictures`)), null);

		setPageUrl(link({}));
		const form = render(SettingsPage as never, { props: { data: {} } as never }).body;
		assert.match(text(form), /Save where report pictures are kept .*Supabase project id Check that this is your project before you type the password\. Publishable key .*Email of the account .*Password of the account/);
		assert.doesNotMatch(/<input\b[^>]*id="BOT_FILES_PASSWORD"[^>]*>/.exec(form)?.[0] ?? '', /type="text"(?![^>]*secret)/);
		for (const [answer, saved] of [[{ project }, project], [{ project: '<b>' }, null], [{}, null]] as const) {
			installFetch(() => envelope({ options: { challenge: 'AQID' }, ...answer }));
			assert.equal((await prepareSettings('save', 'report-pictures')).project, saved);
		}

		const problem = (name: string, value: string) => keyProblem('report-pictures', value, name);
		assert.deepEqual([problem('BOT_FILES_PROJECT', `https://${project}.supabase.co`), problem('BOT_FILES_KEY', 'eyJhbGciOi'), problem('BOT_FILES_EMAIL', 'files'), problem('BOT_FILES_PASSWORD', 'a\nb')], ['srvkeys_bad_project', 'srvkeys_bad_public_key', 'srvkeys_bad_email', 'srvkeys_bad_value']);
		assert.deepEqual([problem('BOT_FILES_PROJECT', ` ${project}\n`), problem('BOT_FILES_KEY', key), problem('BOT_FILES_EMAIL', 'files@example.com'), problem('BOT_FILES_PASSWORD', 'long password')], [null, null, null, null]);
		const said = (status: number, code: string, step: 'prepare' | 'save') => keysRefusal(new ApiError(status, code, 'raw'), 'report-pictures', step);
		assert.deepEqual([said(400, 'validation', 'save'), said(503, 'unavailable', 'save'), said(503, 'unavailable', 'prepare')], ['srvkeys_files_not_accepted', 'srvkeys_files_not_asked', 'srvkeys_off_pictures']);

		const bell = (kind: string) => bellRows([parseNotification({ key: 'k', kind, title: 'API title', detail: 'API detail', href: '/server-settings', at: '2026-12-27T00:00:00Z', read: false })!], 'UTC')[0]?.title;
		assert.equal(bell('report_pictures_failing'), 'Pictures of reports are not kept');
		await i18n.setLocale('zh-CN');
		assert.equal(bell('report_pictures_full'), '存放反馈图片的空间已满');
	});

	test('the daily limit of the visitors’ chats: the row says what counts and what was spent (DD 1q3q)', () => {
		const chats = { key: true, connected: true, saved: null, in_use: 5_000_000, spent: 420_000, least: 6300, resets_at: '2026-12-30T00:00:00Z' };
		const row = (more: object) => shown({ features: [], settings: [], visitor_chats: { ...chats, ...more } });
		assert.match(text(row({})), /daily limit The demo server’s setting .*US\$5\.00 a day, from the demo server’s own setting DEMO_CHAT_DAY_USD\. Spent today: US\$0\.42/);
		assert.match(row({}), /href="\/server-settings\?set=visitor-chats"/);
		assert.doesNotMatch(row({}), />Clear</);
		assert.match(text(row({ saved: 2_500_000 })), /US\$2\.50 a day, saved here\. .*Still in use: US\$5\.00/);
		assert.match(row({ saved: 2_500_000 }), />Clear</);
		assert.doesNotMatch(text(row({ saved: 5_000_000 })), /Still in use/);
		assert.match(text(row({ saved: 0 })), /US\$0\.00 a day, saved here/);
		assert.match(text(row({ connected: false })), /has not reported for a while/);
		assert.doesNotMatch(text(row({ connected: false })), /US\$/);
		// Without the key there is nothing to set here, only the way to connect.
		assert.match(row({ key: false, connected: false }), /href="#visitor-key"/);
		assert.doesNotMatch(row({ key: false, connected: false }), /set=visitor-chats/);
		// The key itself is the row above the limit (docs/spec-visitor-key-on-server-settings.md).
		assert.match(row({ key: true }), /id="visitor-key"[\s\S]*New key[\s\S]*Remove key[\s\S]*: daily limit </);
		assert.match(row({ key: false, connected: false }), /id="visitor-key"[\s\S]*Make a key/);
		assert.doesNotMatch(row({ key: false, connected: false }), /Remove key|New key/);
		// An older server does not have it.
		assert.equal(keyState(parseServerSettings(ANSWER)!, 'visitor-chats'), null);
	});

	test('an amount in dollars is read by the API’s rule, and shown with its cents', () => {
		for (const [typed, micro] of [['5', 5_000_000], [' $2.50 ', 2_500_000], ['0', 0], ['0.0063', 6300], ['1000000', 1e12]] as const) assert.equal(parseDollars(typed), micro, typed);
		for (const typed of ['', 'five', '-5', '2,50', '1e3', '5.', '.5', '$', '1000001', '5 5', '0.1234567']) assert.equal(parseDollars(typed), null, typed);
		assert.deepEqual([0, 5_000_000, 2_500_000, 420_000, 6300].map(dollars), ['US$0.00', 'US$5.00', 'US$2.50', 'US$0.42', 'US$0.0063']);
		assert.equal(keyProblem('visitor-chats', '2,50'), 'srvkeys_day_bad');
		assert.equal(keysRefusal(new ApiError(503, 'unavailable', 'raw'), 'visitor-chats', 'prepare'), 'srvkeys_day_off');
	});

	test('the bell tells the old and the new amount', () => {
		const bell = (kind: string, more: object) => JSON.stringify(bellRows([parseNotification({ key: 'k', kind, title: 'API title', detail: 'API detail', href: '/server-settings', at: '2026-12-29T00:00:00Z', read: false, label: 'visitor-chats', ...more })!], 'UTC')[0]);
		assert.match(bell('server_setting_saved', { amount_from: 5_000_000, amount_to: 2_500_000 }), /visitors’ chats: US\$2\.50.*It was US\$5\.00\. If this was not you/);
		assert.match(bell('server_setting_cleared', { amount_from: 2_500_000 }), /Cleared in Server settings: Visitors’ chats: daily limit.*It was US\$2\.50/);
		assert.doesNotMatch(bell('server_setting_saved', { amount_to: 'x' }), /API title|undefined/);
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
