// The Server settings page (docs/spec-server-settings-page.md, api-v1 v1.102): who gets it, the passkey check in front
// of it, and what a row shows. The menu item is in phone.test.ts.
import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { ApiError } from '../src/lib/api.ts';
import { i18n } from '../src/lib/i18n.ts';
import { parseServerSettings, prepareSettings, readSettings } from '../src/lib/owner-settings.ts';
import { challengeFresh } from '../src/lib/passkey.ts';
import SettingsPage from '../src/routes/server-settings/+page.svelte';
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
});
