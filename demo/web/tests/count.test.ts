import assert from 'node:assert/strict';
import { test } from 'node:test';
import config from '../svelte.config.js';
import { count, COUNT_ORIGIN, countUrl, stepOfLink, stepsTaken } from '../src/lib/count.ts';
import type { Action, Seat } from '../src/lib/demo.ts';

const PROJECT = '0f6f3c1e-1111-4222-8333-444455556666';
const asked = (url: string) => Object.fromEntries(new URL(url).searchParams);

test('the page view has a name no page of the site can have, and names only the site a visitor came from', () => {
	const from = (referrer: string) => asked(countUrl('/demo.deploybot.dev', referrer, 390));
	assert.deepEqual(from(''), { p: '/demo.deploybot.dev', t: 'Demo: page', s: '390' });
	assert.equal(from('https://example.com/search?q=private#x').r, 'https://example.com');
	for (const other of ['not an address', 'android-app://com.example.mail/']) assert.equal(from(other).r, undefined, other);
	// Coming back from the console: that address holds the visitor's project.
	assert.doesNotMatch(countUrl('/demo.deploybot.dev', `https://demo.deploybot.dev/projects/${PROJECT}`, 390), /projects|0f6f3c1e|&r=/);
});

test('a step is an event, with nothing but its own words', () => {
	assert.deepEqual(asked(countUrl('demo-deploy', 'https://example.com/', 390)), { p: 'demo-deploy', t: 'Demo: deployed a version', s: '390', e: 'true' });
});

test('steps come from the state: a deploy by the assistant counts, another action does not', () => {
	const seat = (action: Action['action'] | null) => ({ seat: { action: action && { action, state: 'running' } } as Seat });
	assert.deepEqual(stepsTaken({ seat: null }), []);
	assert.deepEqual(stepsTaken(seat(null)), ['demo-start']);
	assert.deepEqual(stepsTaken(seat('deploy')), ['demo-start', 'demo-deploy']);
	assert.deepEqual(stepsTaken(seat('restart')), ['demo-start']);
});

test('only the links to sign up and to the console are steps', () => {
	const origin = 'https://demo.deploybot.dev';
	assert.equal(stepOfLink('https://console.deploybot.dev/signup', origin), 'demo-signup');
	assert.equal(stepOfLink(`${origin}/projects/${PROJECT}`, origin), 'demo-console');
	for (const other of [`${origin}/`, 'https://s01.demo.deploybot.dev/', 'https://deploybot.dev/privacy', '']) assert.equal(stepOfLink(other, origin), null);
});

test('it counts once per page, on the hosted demo only, without cookies or a referrer', (t) => {
	const calls: Array<{ url: string; init: RequestInit }> = [];
	t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
		calls.push({ url, init });
		throw new Error('blocked'); // a blocked count must not surface
	});
	const browser = (hostname: string, webdriver = false) => {
		for (const [name, value] of Object.entries({ location: { hostname }, navigator: { webdriver }, document: { referrer: '' }, screen: { width: 390 } })) {
			Object.defineProperty(globalThis, name, { value, configurable: true });
		}
	};
	const before = Object.getOwnPropertyDescriptor(globalThis, 'navigator')!;
	t.after(() => {
		Object.defineProperty(globalThis, 'navigator', before);
		for (const name of ['location', 'document', 'screen']) Reflect.deleteProperty(globalThis, name);
	});
	browser('localhost');
	count('demo-start');
	browser('demo.deploybot.dev', true);
	count('demo-start');
	assert.equal(calls.length, 0);
	browser('demo.deploybot.dev');
	count('demo-start');
	count('demo-start');
	count('demo-chat');
	assert.deepEqual(calls.map(({ url }) => asked(url).p), ['demo-start', 'demo-chat']);
	assert.equal(calls[0].init.credentials, 'omit');
	assert.equal(calls[0].init.referrerPolicy, 'no-referrer');

	// An older browser, such as Safari 16.4, has no URL.canParse; and whatever fails in a count, the page goes on.
	const canParse = Object.getOwnPropertyDescriptor(URL, 'canParse')!;
	t.after(() => Object.defineProperty(URL, 'canParse', canParse));
	Reflect.deleteProperty(URL, 'canParse');
	Object.defineProperty(globalThis, 'document', { value: { referrer: 'https://example.com/a' }, configurable: true });
	count('/demo.deploybot.dev');
	assert.equal(asked(calls[2].url).r, 'https://example.com');
	Reflect.deleteProperty(globalThis, 'screen');
	assert.doesNotThrow(() => count('demo-signup'));
});

test('the page may send to the counter, and still runs no script of it', () => {
	const directives = config.kit?.csp?.directives;
	assert.deepEqual(directives?.['connect-src'], ['self', COUNT_ORIGIN]);
	assert.deepEqual(directives?.['script-src'], ['self', 'https://challenges.cloudflare.com']);
});
