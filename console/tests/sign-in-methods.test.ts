// The Sign-in methods page and its bell notices (docs/spec-github-sign-in.md, api-v1 v1.97). The card is the kit's and
// tested there; here is what the console passes it.
import assert from 'node:assert/strict';
import { after, describe, test } from 'node:test';
import { isRedirect } from '@sveltejs/kit';
import { AccountRefusal } from '@more-than-code/product-kit-web/sign-in';
import { render } from 'svelte/server';
import { addEmailMethod, addSignInMethod, confirmEmailMethod, inspectEmailMethod, loadSignInMethods, removeSignInMethod, sessionEnded } from '../src/lib/account.ts';
import { bellIcon, bellRows } from '../src/lib/bell-rows.ts';
import { i18n } from '../src/lib/i18n.ts';
import { parseNotification } from '../src/lib/notification-shape.ts';
import AddEmailPage from '../src/routes/add-email/+page.svelte';
import HelpPage from '../src/routes/help/sign-in/+page.svelte';
import { load as loadHelp } from '../src/routes/help/sign-in/+page.ts';
import SignInMethodsPage from '../src/routes/account/sign-in/+page.svelte';
import { load } from '../src/routes/account/sign-in/+page.ts';
import { load as loadSignIn } from '../src/routes/signin/+page.ts';
import { envelope, installFetch, runPageLoad } from './harness.ts';

const savedFetch = globalThis.fetch;
const METHODS = { password: true, fresh: false, identities: [{ provider: 'google', label: 'ann@elsewhere.example' }] };
const ANSWERS: Record<string, object> = {
	'/auth/methods': { github: true, google: true, email: true },
	'/v1/me/passkeys': { passkeys: [], events: [], checked_until: null, can_add: 'now', removal: null },
	'/v1/me/sign-in-methods': METHODS
};
const runLoad = (path: string, signedIn = true) =>
	Promise.resolve().then(() => runPageLoad(load as never, { url: `http://console.example${path}`, ...(signedIn ? {} : { user: null }) }));
const html = (data: object) => render(SignInMethodsPage as never, { props: { data: { user: { email: 'ann@example.com' }, ...data } } as never }).body;

describe('sign-in methods', { concurrency: false }, () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});

	test('the load reads the methods and what the server offers, and passes on why an add was refused', async () => {
		installFetch((call) => envelope(ANSWERS[call.url.pathname]));
		assert.deepEqual(await runLoad('/account/sign-in?error=identity_taken'), {
			methods: METHODS,
			offered: { github: true, google: true, email: true },
			passkey: false,
			refusal: 'identity_taken',
			message: null
		});
		await assert.rejects(runLoad('/account/sign-in', false), (err) => isRedirect(err) && err.location === '/signin?next=%2Faccount%2Fsign-in');
		installFetch(() => envelope(null, 503, 'unavailable', 'down'));
		assert.deepEqual(await runLoad('/account/sign-in'), { methods: null, offered: null, passkey: false, refusal: undefined, message: 'down' });
	});

	test('after "sign in first" the usual sign-in leads to Sign-in methods, unless the person was going somewhere', async () => {
		installFetch((call) => envelope(ANSWERS[call.url.pathname]));
		const next = async (query: string) =>
			((await runPageLoad(loadSignIn as never, { url: `http://console.example/signin${query}`, user: null })) as { next: string }).next;
		assert.equal(await next('?error=sign_in_first'), '/account/sign-in');
		assert.equal(await next('?error=sign_in_first&next=%2Fhosts'), '/hosts');
		assert.equal(await next('?error=identity_unverified'), '/projects');
		assert.equal(await next(''), '/projects');
	});

	test('adding goes on to an https address only, and both writes carry the password only when there is one', async () => {
		const calls = installFetch(() => envelope({ url: 'https://github.com/login/oauth/authorize?x=1' }));
		assert.equal(await addSignInMethod('github', ''), 'https://github.com/login/oauth/authorize?x=1');
		await addSignInMethod('github', 'correct horse');
		await removeSignInMethod('google', 'correct horse');
		assert.deepEqual(
			calls.map((call) => [call.method, call.url.pathname, JSON.parse(call.body ?? ''), call.headers.get('x-deploybot-console')]),
			[
				['POST', '/v1/me/sign-in-methods/github', {}, '1'],
				['POST', '/v1/me/sign-in-methods/github', { password: 'correct horse' }, '1'],
				['DELETE', '/v1/me/sign-in-methods/google', { password: 'correct horse' }, '1']
			]
		);
		installFetch(() => envelope({ url: 'javascript:alert(1)' }));
		await assert.rejects(addSignInMethod('github', ''));
	});

	test('with a passkey its answer goes with the call instead of a password', async () => {
		const calls = installFetch(() => envelope({ url: 'https://github.com/login/oauth/authorize?x=1' }));
		await addSignInMethod('github', '', { id: 'AQID' });
		await removeSignInMethod('google', '', { id: 'AQID' });
		assert.deepEqual(calls.map((call) => [call.method, call.body]), [['POST', '{"credential":{"id":"AQID"}}'], ['DELETE', '{"credential":{"id":"AQID"}}']]);
	});

	test('a wrong password is not an ended session; any other 401 is', async () => {
		installFetch(() => envelope(null, 401, 'wrong_password', 'wrong password'));
		await assert.rejects(removeSignInMethod('google', 'x'), (err) => err instanceof AccountRefusal && err.code === 'wrong_password' && !sessionEnded(err));
		installFetch(() => envelope(null, 401, 'unauthorized', 'unauthorized'));
		await assert.rejects(removeSignInMethod('google', 'x'), sessionEnded);
		assert.equal(sessionEnded(new AccountRefusal('proof_needed', 403)), false);
	});

	test('the page shows what is on, and links the password to the reset page only when email is on', () => {
		const all = html({ methods: METHODS, offered: { github: true, google: true, email: true } });
		assert.match(all, /Sign-in methods/);
		assert.match(all, /href="\/forgot"/);
		assert.match(all, /ann@elsewhere\.example/);
		// The kit's one order in every product: Google before GitHub.
		assert.deepEqual([...all.matchAll(/data-provider="(\w+)"/g)].map((row) => row[1]), ['google', 'github']);

		// Google was turned off later: it still shows, to remove it. GitHub is not offered.
		const off = html({ methods: METHODS, offered: { github: false, google: false, email: false }, refusal: 'wrong_account' });
		assert.match(off, /data-provider="google"/);
		assert.doesNotMatch(off, /data-provider="github"|\/forgot/);
		assert.match(off, /started from another account/);

		assert.match(html({ methods: null, message: 'The API is unavailable.' }), /The API is unavailable\./);
	});

	test('a second email: the ask carries the address and the passkey answer, the link its token, and Remove takes it off', async () => {
		const calls = installFetch(() => envelope({ email: 'ann@second.example' }));
		await addEmailMethod('ann@second.example');
		await addEmailMethod('ann@second.example', { id: 'AQID' });
		assert.deepEqual(await inspectEmailMethod('tok'), { email: 'ann@second.example' });
		await confirmEmailMethod({ token: 'tok', password: 'correct horse' });
		await removeSignInMethod('email', '', { id: 'AQID' });
		assert.deepEqual(
			calls.map((call) => [call.method, call.url.pathname, JSON.parse(call.body ?? ''), call.headers.get('x-deploybot-console')]),
			[
				['POST', '/v1/me/sign-in-methods/email', { email: 'ann@second.example' }, '1'],
				['POST', '/v1/me/sign-in-methods/email', { email: 'ann@second.example', credential: { id: 'AQID' } }, '1'],
				['POST', '/v1/me/sign-in-methods/email/inspect', { token: 'tok' }, '1'],
				['POST', '/v1/me/sign-in-methods/email/confirm', { token: 'tok', password: 'correct horse' }, '1'],
				['DELETE', '/v1/me/sign-in-methods/email', { credential: { id: 'AQID' } }, '1']
			]
		);
		installFetch(() => envelope({ ...METHODS, added_email: 'ann@second.example' }));
		assert.equal((await loadSignInMethods(fetch)).added_email, 'ann@second.example');
	});

	test('the page offers a second email only without a password and with email on, and shows the one there is', () => {
		const offered = { github: true, google: true, email: true };
		const none = { ...METHODS, password: false };
		assert.match(html({ methods: none, offered }), /aria-label="Add email and password"/);
		assert.match(html({ methods: none, offered }), /href="\/help\/sign-in"/);
		assert.doesNotMatch(html({ methods: METHODS, offered }), /Add email and password/);
		assert.doesNotMatch(html({ methods: none, offered: { ...offered, email: false } }), /Add email and password|\/help\/sign-in/);
		const added = html({ methods: { ...METHODS, added_email: 'ann@second.example' }, offered });
		assert.match(added, /Second email/);
		assert.match(added, /aria-label="Remove ann@second\.example"/);
	});

	test('the link\'s page and the help render, and the help goes away with email sign-in', async () => {
		assert.match(render(AddEmailPage as never, { props: {} as never }).head, /Add a second email/);
		const load = () => Promise.resolve().then(() => runPageLoad(loadHelp as never, { url: 'http://console.example/help/sign-in', user: null }));
		installFetch(() => envelope({ github: false, google: true, email: true }));
		const help = render(HelpPage as never, { props: { data: await load() } as never }).body;
		// Signed out nothing is above it; signed in it is below Sign-in methods.
		assert.doesNotMatch(help, /data-slot="breadcrumb/);
		assert.match(render(HelpPage as never, { props: { data: { ...((await load()) as object), user: { id: 'u' } } } as never }).body, /data-slot="breadcrumb-link"[^>]*href="\/account\/sign-in"/);
		assert.match(help, /More than one way to sign in/);
		assert.match(help, /Google, email and password/);
		assert.doesNotMatch(help, /GitHub/);
		installFetch(() => envelope({ google: true, email: false }));
		await assert.rejects(load(), (err) => isRedirect(err) && err.location === '/account/sign-in');
	});

	test('the bell shows a password reset, and words a second email as one', async () => {
		const notice = (kind: string, more: object = {}) => {
			const item = parseNotification({ key: 'account:2', kind, title: 'API title', detail: 'API detail', href: '/account/sign-in', at: '2026-12-27T00:00:00Z', read: false, ...more });
			assert.ok(item, kind);
			assert.ok(bellIcon(item));
			return bellRows([item])[0];
		};
		const email = { provider: 'email', label: 'ann@second.example' };
		assert.equal(notice('password_reset').title, 'Your password was reset');
		assert.equal(notice('sign_in_method_added', email).title, 'Second email added: ann@second.example');
		assert.match(notice('sign_in_method_removed', email).detail ?? '', /Your password stays/);
		try {
			await i18n.setLocale('zh-TW');
			assert.equal(notice('password_reset').title, '你的密碼已重設');
			assert.equal(notice('sign_in_method_added', email).title, '已新增第二個電子郵件：ann@second.example');
		} finally {
			await i18n.setLocale('en');
		}
	});

	test('the bell words its notices in the reader\'s language', async () => {
		const item = parseNotification({
			key: 'account:1', kind: 'sign_in_method_added', title: 'Google account ann@example.com can now sign in to your account', detail: 'If …',
			href: '/account/sign-in', at: '2026-12-26T00:00:00Z', read: false, provider: 'google', label: 'ann@example.com'
		});
		assert.ok(item);
		assert.equal(bellRows([item])[0].title, item.title);
		assert.ok(bellIcon(item));
		const removed = { ...item, kind: 'sign_in_method_removed' as const };
		try {
			await i18n.setLocale('zh-CN');
			assert.equal(bellRows([item])[0].title, 'Google 账户 ann@example.com 现在可以登录你的账户');
			assert.equal(bellRows([removed])[0].title, 'Google 账户 ann@example.com 已无法登录你的账户');
			assert.equal(bellRows([{ ...item, label: undefined }])[0].title, item.title);
		} finally {
			await i18n.setLocale('en');
		}
	});
});
