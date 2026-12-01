// The app routes after the public site left the console (spec-console-embedded §4.4: deploybot.dev is the
// deploybot-site repo). Kept from the former public-site and SEO tests: the sign-in gate, noindex, the legal links.
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { after, describe, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { isRedirect, type Handle, type RequestEvent, type ResolveOptions } from '@sveltejs/kit';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import RootLayout from '../src/routes/+layout.svelte';
import SigninPage from '../src/routes/signin/+page.svelte';
import { SITE_URL } from '../src/lib/site-url.ts';
import { handle } from '../src/hooks.server.ts';
import { fakeEvent, installFetch, restoreEnv, TOKEN, useApi, type FetchCall } from './harness.ts';
import { setPageUrl, setRouteId } from './stubs/app-state.ts';

const root = fileURLToPath(new URL('..', import.meta.url));
const APP_HTML = readFileSync(join(root, 'src/app.html'), 'utf8');
const NOINDEX = '<meta name="robots" content="noindex" />';
const LAYOUT = { user: null, orgs: [], projects: [], theme: 'system' as const, timeZone: 'UTC', whatsNew: null };

function hrefs(html: string): string[] {
	return [...html.matchAll(/<a\b[^>]*\bhref="([^"]*)"/g)].map((m) => m[1] ?? '');
}

function text(html: string): string {
	return html
		.replace(/<!--[\s\S]*?-->/g, '')
		.replace(/<[^>]+>/g, '')
		.replace(/\s+/g, ' ')
		.trim();
}

/** Any API call fails, as when the API is down. */
function apiDown(): FetchCall[] {
	return installFetch(() => {
		throw new Error('api called');
	});
}

async function resolvePage(_event: RequestEvent, options?: ResolveOptions): Promise<Response> {
	const html = (await options?.transformPageChunk?.({ html: APP_HTML, done: true })) ?? APP_HTML;
	return new Response(html, { status: 200, headers: { 'content-type': 'text/html' } });
}

async function run(event: RequestEvent): Promise<Response> {
	return handle({ event, resolve: resolvePage } as Parameters<Handle>[0]);
}

const savedFetch = globalThis.fetch;

describe('app shell without the public site', () => {
	after(() => {
		globalThis.fetch = savedFetch;
		restoreEnv();
	});

	test('the site pages, their modules and the apex reroute are gone', () => {
		for (const path of ['src/routes/(site)', 'src/lib/site', 'src/lib/legal', 'src/hooks.ts']) {
			assert.equal(existsSync(join(root, path)), false, path);
		}
	});

	test('signed out, every page path (the old site paths too) goes to /signin with no API call; / goes to /projects', async () => {
		useApi('https://api.test');
		const calls = apiDown();
		for (const path of ['/about', '/privacy', '/terms', '/not-found', '/projects', '/account', '/hosts/x']) {
			await assert.rejects(run(fakeEvent({ url: `http://pi.local${path}` }).event), (err: unknown) => {
				assert.ok(isRedirect(err), path);
				assert.equal(err.status, 303);
				assert.equal(err.location, `/signin?next=${encodeURIComponent(path)}`);
				return true;
			});
		}
		await assert.rejects(run(fakeEvent({ url: 'http://pi.local/' }).event), (err: unknown) => isRedirect(err) && err.location === '/projects');
		assert.equal(calls.length, 0);
	});

	test('a session cookie on a page makes exactly one /v1/me call', async () => {
		useApi('https://api.test');
		const calls = apiDown();
		const { event } = fakeEvent({ url: 'http://pi.local/projects', session: TOKEN });
		assert.equal((await run(event)).status, 503);
		assert.deepEqual(calls.map((call) => call.url.pathname), ['/v1/me']);
	});

	test('every page keeps noindex and the theme marker', async () => {
		useApi('https://api.test');
		apiDown();
		const html = await (await run(fakeEvent({ url: 'http://pi.local/signin' }).event)).text();
		assert.ok(html.includes(NOINDEX));
		assert.ok(html.includes('<html data-theme="system" lang="en">'));
	});

	test('no source file names the temporary hosts api2 or console2', () => {
		// The production names are api.deploybot.dev and console.deploybot.dev (Joe 2026-10-26).
		const walk = (dir: string): string[] =>
			readdirSync(dir).flatMap((name) => {
				const path = join(dir, name);
				return statSync(path).isDirectory() ? walk(path) : [path];
			});
		const files = walk(join(root, 'src'));
		assert.ok(files.length > 50, 'the src walk found files');
		for (const file of files) assert.equal(/\b(api2|console2)\.deploybot\.dev/.test(readFileSync(file, 'utf8')), false, file);
	});

	test('the signed-in footer and the sign-in page link to the legal pages on deploybot.dev', () => {
		assert.equal(SITE_URL, 'https://deploybot.dev');
		const legal = ['https://deploybot.dev/privacy', 'https://deploybot.dev/terms'];
		const children = createRawSnippet(() => ({ render: () => '<p>child</p>' }));
		setPageUrl('http://console.example/projects');
		setRouteId('/projects');
		const app = render(RootLayout, { props: { children, data: LAYOUT } }).body;
		assert.deepEqual(hrefs(app.slice(app.indexOf('</main>'))), legal);
		for (const form of [null, { message: 'Sign-in failed.', next: '/projects' }]) {
			const signin = render(SigninPage, { props: { data: { ...LAYOUT, next: '/projects' }, form } }).body;
			assert.ok(text(signin).includes('By continuing you agree to the Terms of Service and acknowledge the Privacy Policy.'));
			for (const href of legal) assert.ok(hrefs(signin).includes(href), href);
		}
	});
});
