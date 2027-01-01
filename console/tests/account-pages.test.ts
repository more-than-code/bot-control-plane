// The email account pages (docs/spec-email-sign-in.md, api-v1 v1.84): the calls, the loads and what each page shows.
// The cards are the kit's and tested there; here is what the console passes them.
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { after, describe, test } from 'node:test';
import { isRedirect } from '@sveltejs/kit';
import { AccountRefusal } from '@more-than-code/product-kit-web/sign-in';
import { render } from 'svelte/server';
import {
	forgotPassword,
	providerLocation,
	inspectReset,
	inspectVerification,
	type Methods,
	register,
	resendVerification,
	resetPassword,
	signIn,
	verify,
	withNext
} from '../src/lib/account.ts';
import { i18n } from '../src/lib/i18n.ts';
import ForgotPage from '../src/routes/forgot/+page.svelte';
import { load as forgotLoad } from '../src/routes/forgot/+page.ts';
import ResetPage from '../src/routes/reset/+page.svelte';
import SigninPage from '../src/routes/signin/+page.svelte';
import { load as signinLoad } from '../src/routes/signin/+page.ts';
import SignupPage from '../src/routes/signup/+page.svelte';
import { load as signupLoad } from '../src/routes/signup/+page.ts';
import VerifyPage from '../src/routes/verify/+page.svelte';
import { load as verifyLoad } from '../src/routes/verify/+page.ts';
import { envelope, installFetch, runPageLoad } from './harness.ts';

const LINK = 'v'.repeat(43);
const PASSWORD = 'correct horse battery';
const savedFetch = globalThis.fetch;

const redirectsTo = (location: string) => (err: unknown) => isRedirect(err) && err.location === location;
const runLoad = (load: unknown, url: string, signedIn = false) =>
	Promise.resolve().then(() => runPageLoad(load as never, { url: `http://console.example${url}`, ...(signedIn ? {} : { user: null }) }));
const html = (page: unknown, data: object = {}) => render(page as never, { props: { data } as never }).body;

describe('email account pages', { concurrency: false }, () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});

	test('a mail is asked for in the language of the page', async () => {
		const calls = installFetch(() => envelope({}));
		await i18n.setLocale('zh-TW');
		try {
			await register({ name: 'Ann', email: 'ann@example.com' });
			await forgotPassword('ann@example.com');
		} finally {
			await i18n.setLocale('en');
		}
		assert.deepEqual(calls.map((call) => JSON.parse(call.body ?? '').language), ['zh-TW', 'zh-TW']);
	});

	test('each call posts JSON to its browser route with the CSRF header', async () => {
		const calls = installFetch(() => envelope({ email: 'ann@example.com', next: '/hosts/h1', authorize_url: 'https://accounts.google.com/x' }));
		await register({ name: 'Ann', email: 'ann@example.com' });
		await resendVerification('ann@example.com');
		await forgotPassword('ann@example.com');
		assert.deepEqual((await inspectVerification(LINK)).email, 'ann@example.com');
		assert.deepEqual((await inspectReset(LINK)).email, 'ann@example.com');
		await resetPassword({ token: LINK, password: PASSWORD });
		assert.equal(await verify({ token: LINK, password: PASSWORD }), '/hosts/h1');
		assert.equal(await signIn({ email: 'ann@example.com', password: PASSWORD }, '/hosts/h1'), '/hosts/h1');
		assert.equal(await providerLocation('google', '/hosts/h1'), 'https://accounts.google.com/x');
		assert.deepEqual(
			calls.map((call) => [call.url.pathname + call.url.search, JSON.parse(call.body ?? '')]),
			[
				['/auth/register', { name: 'Ann', email: 'ann@example.com', language: 'en' }],
				['/auth/verify/resend', { email: 'ann@example.com', language: 'en' }],
				['/auth/forgot', { email: 'ann@example.com', language: 'en' }],
				['/auth/verify/inspect', { token: LINK }],
				['/auth/reset/inspect', { token: LINK }],
				['/auth/reset', { token: LINK, password: PASSWORD }],
				['/auth/verify', { token: LINK, password: PASSWORD }],
				['/auth/signin/password', { email: 'ann@example.com', password: PASSWORD, next: '/hosts/h1' }],
				['/auth/signin', { next: '/hosts/h1', provider: 'google' }]
			]
		);
		for (const call of calls) {
			assert.equal(call.method, 'POST');
			assert.equal(call.headers.get('x-deploybot-console'), '1', call.url.pathname);
		}
	});

	test('a request that sends a mail brings the token of a passed check, and none without one', async () => {
		const calls = installFetch(() => envelope({}));
		await register({ name: 'Ann', email: 'ann@example.com', humanToken: 'tok' });
		await resendVerification('ann@example.com', 'tok');
		await forgotPassword('ann@example.com', 'tok');
		await forgotPassword('ann@example.com');
		const bodies = calls.map((call) => JSON.parse(call.body ?? ''));
		assert.deepEqual(bodies.slice(0, 3).map((body) => body.human_token), ['tok', 'tok', 'tok']);
		assert.ok(bodies.every((body) => !('humanToken' in body)) && !('human_token' in bodies[3]));
	});

	test('every page that asks for a mail gets the widget of a busy day, and none loads it before', async () => {
		const humanCheck = { siteKey: 'site-1' };
		installFetch(() => envelope({ email: true, human_check: { site_key: 'site-1' } }));
		const loaded = { signin: await runLoad(signinLoad, '/signin'), signup: await runLoad(signupLoad, '/signup') } as Record<string, { methods: Methods }>;
		assert.deepEqual([loaded.signin.methods.humanCheck, loaded.signup.methods.humanCheck], [humanCheck, humanCheck]);
		assert.deepEqual(await runLoad(forgotLoad, '/forgot'), { next: '/projects', humanCheck });
		assert.deepEqual(await runLoad(verifyLoad, '/verify'), { humanCheck });
		for (const human_check of [null, {}, { site_key: '' }, 'x', undefined]) {
			installFetch(() => envelope({ email: true, human_check }));
			assert.deepEqual(await runLoad(verifyLoad, '/verify'), { humanCheck: undefined });
		}
		for (const page of ['signin', 'signup', 'forgot', 'verify']) {
			assert.match(readFileSync(new URL(`../src/routes/${page}/+page.svelte`, import.meta.url), 'utf8'), /humanCheck=\{data\./, page);
		}
		for (const body of [html(SignupPage, { next: '/projects', methods: { email: true, humanCheck } }), html(ForgotPage, { next: '/projects', humanCheck })]) {
			assert.doesNotMatch(body, /cloudflare|human-check/);
		}
	});

	test('a 401 is a wrong password or a used link: it rejects with its code and never goes to sign-in', async () => {
		installFetch(() => envelope(null, 401, 'invalid_credentials', 'wrong email or password'));
		const refused = (code: string) => (err: unknown) => err instanceof AccountRefusal && err.code === code && err.status === 401;
		await assert.rejects(signIn({ email: 'ann@example.com', password: PASSWORD }, '/projects'), refused('invalid_credentials'));
		installFetch(() => envelope(null, 401, 'invalid_token', 'used'));
		await assert.rejects(inspectVerification(LINK), refused('invalid_token'));
		await assert.rejects(resetPassword({ token: LINK, password: PASSWORD }), refused('invalid_token'));
	});

	test('an answer never sends the browser off the console, and Google only to an https address', async () => {
		for (const next of ['//evil.example', 'https://evil.example/', '/\\evil.example', 7, undefined]) {
			installFetch(() => envelope({ next }));
			assert.equal(await signIn({ email: 'ann@example.com', password: PASSWORD }, '/projects'), '/projects');
			assert.equal(await verify({ token: LINK, password: PASSWORD }), '/projects');
		}
		for (const url of ['http://accounts.google.com/x', 'javascript:alert(1)', null]) {
			installFetch(() => envelope({ authorize_url: url }));
			await assert.rejects(providerLocation('google', '/projects'));
		}
		const calls = installFetch(() => envelope({ authorize_url: 'https://accounts.google.com/x' }));
		await providerLocation('google', '//evil.example');
		assert.deepEqual(JSON.parse(calls[0].body ?? ''), { next: '/projects', provider: 'google' });
	});

	test('the loads read what the server has on, skip a signed-in visitor and send email pages to sign-in when email is off', async () => {
		installFetch(() => envelope({ github: true, google: true, email: true }));
		const all = { github: true, google: true, email: true };
		assert.deepEqual(await runLoad(signinLoad, '/signin?next=%2Fhosts%2Fh1&error=sign_in_first'), { next: '/hosts/h1', methods: all, refusal: 'sign_in_first', refused: null });
		assert.deepEqual(await runLoad(signupLoad, '/signup?next=//evil.example'), { next: '/projects', methods: all, refusal: undefined, refused: null });
		await assert.rejects(runLoad(signupLoad, '/signup?next=%2Fhosts%2Fh1', true), redirectsTo('/hosts/h1'));
		// Sign-in methods links here to set or change the password.
		assert.deepEqual(await runLoad(forgotLoad, '/forgot', true), { next: '/projects', humanCheck: undefined });

		installFetch(() => envelope({ google: true, email: false }));
		await assert.rejects(runLoad(signupLoad, '/signup?next=%2Fhosts%2Fh1'), redirectsTo('/signin?next=%2Fhosts%2Fh1'));
		await assert.rejects(runLoad(forgotLoad, '/forgot'), redirectsTo('/signin'));

		installFetch(() => {
			throw new Error('down');
		});
		assert.deepEqual(await runLoad(signinLoad, '/signin'), { next: '/projects', methods: null, refusal: undefined, refused: null });
		assert.deepEqual(await runLoad(forgotLoad, '/forgot'), { next: '/projects', humanCheck: undefined });
		assert.deepEqual(await runLoad(verifyLoad, '/verify'), { humanCheck: undefined });
	});

	test('sign-in shows the methods that are on, and its links keep where the person was going', () => {
		const both = html(SigninPage, { next: '/oauth/consent?request=r1', methods: { google: true, email: true } });
		assert.match(both, /Continue with Google/);
		assert.match(both, /autocomplete="current-password"/);
		assert.ok(both.includes(`href="${withNext('/signup', '/oauth/consent?request=r1')}"`));
		assert.ok(both.includes('href="/forgot?next=%2Foauth%2Fconsent%3Frequest%3Dr1"'));

		const google = html(SigninPage, { next: '/projects', methods: { google: true, email: false } });
		assert.match(google, /Continue with Google/);
		assert.doesNotMatch(google, /type="password"|\/signup|\/forgot/);

		const email = html(SigninPage, { next: '/projects', methods: { google: false, email: true } });
		assert.doesNotMatch(email, /Google/);
		assert.match(email, /href="\/signup"/);

		const github = html(SigninPage, { next: '/projects', methods: { github: true, google: true, email: true }, refusal: 'sign_in_first' });
		assert.match(github, /Continue with GitHub/);
		assert.match(github, /This email address already has an account\./);
		// The page behind this sign-in is Sign-in methods only when the person was not going somewhere else.
		const first = (next: string) => html(SigninPage, { next, methods: { github: true, google: true, email: true }, refusal: 'sign_in_first', refused: 'github' });
		assert.match(first('/account/sign-in'), /We then take you to “Sign-in methods”, where you can add GitHub\./);
		assert.match(first('/hosts'), /then add GitHub under “Sign-in methods”\./);

		const down = html(SigninPage, { next: '/projects', methods: null, refusal: undefined });
		assert.match(down, /Sign-in is temporarily unavailable\./);
		assert.match(down, /Try again/);
	});

	test('sign-up asks for a name and an address, no password; forgot asks for an address', () => {
		const signup = html(SignupPage, { next: '/projects' });
		assert.match(signup, /autocomplete="name"/);
		assert.match(signup, /type="email"/);
		assert.doesNotMatch(signup, /type="password"|Continue with/);
		const providers = html(SignupPage, { next: '/projects', methods: { github: true, google: true, email: true }, refusal: 'identity_unverified' });
		// The kit's one order in every product: Google, GitHub, then email.
		assert.match(providers, /Continue with Google[\s\S]*Continue with GitHub[\s\S]*type="email"/);
		assert.match(providers, /has not confirmed your email address/);
		const forgot = html(ForgotPage, { next: '/projects' });
		assert.match(forgot, /type="email"/);
		assert.doesNotMatch(forgot, /type="password"/);
	});

	// Rendered on the server, the card shows only its form, so this reads the page's source (as the kit words it).
	test('sign-up says that a taken address is told how it signs in', () => {
		const page = readFileSync(new URL('../src/routes/signup/+page.svelte', import.meta.url), 'utf8');
		assert.match(page, /<SignUpCard\n[\s\S]*\n\ttellsOwner\n/);
	});

	test('the mailed links open a page that checks the link first', () => {
		for (const page of [VerifyPage, ResetPage]) assert.match(html(page), /Checking your link…/);
	});

	test('no console source loads anything from a Google host, which mainland China blocks', () => {
		const root = new URL('../src/', import.meta.url);
		const files = (readdirSync(root, { recursive: true }) as string[]).filter((file) => /\.(svelte|ts|css|html)$/.test(file));
		assert.ok(files.length > 100);
		for (const file of files) {
			// Links that a person follows to set up a relay load nothing.
			const source = readFileSync(new URL(file, root), 'utf8').replace(/^export const GOOGLE(_SHELL)? = 'https:\/\/(console|shell)\.cloud\.google\.com\/(\?show=terminal)?';$/gm, '');
			assert.doesNotMatch(source, /(googleapis|gstatic|google|googletagmanager)\.com/, file);
		}
	});
});
