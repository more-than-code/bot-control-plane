// The app routes after the public site left the console (spec-console-embedded §4.4: deploybot.dev is the
// deploybot-site repo). Kept from the former public-site and SEO tests: the sign-in gate, noindex, the legal links.
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { after, describe, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import RootLayout from '../src/routes/+layout.svelte';
import SigninPage from '../src/routes/signin/+page.svelte';
import SignupPage from '../src/routes/signup/+page.svelte';
import { SITE_URL, SUPPORT_EMAIL } from '../src/lib/site-url.ts';
import { load as layoutLoad } from '../src/routes/+layout.ts';
import { load as rootLoad } from '../src/routes/+page.ts';
import { envelope, installFetch, meEnvelope, runLayoutLoad } from './harness.ts';
import { setPageUrl, setRouteId } from './stubs/app-state.ts';

const root = fileURLToPath(new URL('..', import.meta.url));
const APP_HTML = readFileSync(join(root, 'src/app.html'), 'utf8');
const NOINDEX = '<meta name="robots" content="noindex" />';
const LAYOUT = { user: null, orgs: [], projects: [], timeZone: 'UTC', whatsNew: null };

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

const savedFetch = globalThis.fetch;

describe('app shell without the public site', () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});

	test('the site pages, their modules and the apex reroute are gone', () => {
		for (const path of ['src/routes/(site)', 'src/lib/site', 'src/lib/legal', 'src/hooks.ts']) {
			assert.equal(existsSync(join(root, path)), false, path);
		}
	});

	test('signed out, every page but sign-in and the email account pages goes to /signin and back after one /v1/me read; / goes to /projects', async () => {
		for (const path of ['/about', '/privacy', '/not-found', '/projects', '/account/apps', '/hosts/x']) {
			const calls = installFetch(() => envelope(null, 401, 'unauthorized', 'sign in'));
			await assert.rejects(Promise.resolve(runLayoutLoad(layoutLoad as never, `http://pi.local${path}`)), (err: unknown) => {
				assert.ok(isRedirect(err), path);
				assert.equal(err.status, 303);
				assert.equal(err.location, `/signin?next=${encodeURIComponent(path)}`);
				return true;
			});
			assert.deepEqual(calls.map((call) => call.url.pathname), ['/v1/me'], path);
		}
		installFetch(() => envelope(null, 401, 'unauthorized', 'sign in'));
		for (const path of ['/signin?next=/projects', '/signup', '/verify', '/forgot', '/reset', '/add-email', '/help/sign-in']) {
			const page = (await runLayoutLoad(layoutLoad as never, `http://pi.local${path}`)) as { user: unknown };
			assert.equal(page.user, null, path);
		}
		assert.throws(() => (rootLoad as (event: never) => unknown)({} as never), (err: unknown) => isRedirect(err) && err.location === '/projects');
	});

	test('signed in, the shell reads /v1/me once: the user, the header orgs and projects, the What\'s new version', async () => {
		const calls = installFetch(() => meEnvelope());
		const data = (await runLayoutLoad(layoutLoad as never, 'http://pi.local/projects')) as {
			user: { id: string; name: string; avatarUrl: string | null };
			orgs: Array<{ id: string; role: string }>;
			projects: Array<{ id: string; org_id: string; role: string }>;
			whatsNew: { version: string | null };
		};
		assert.deepEqual(calls.map((call) => [call.method, call.url.origin, call.url.pathname, call.authorization]), [
			['GET', 'http://console.example', '/v1/me', null]
		]);
		assert.equal(data.user.name, 'Ada');
		assert.equal(data.orgs[0]?.role, 'owner');
		assert.equal(data.projects[0]?.role, 'owner');
		assert.equal('theme' in data, false);
		assert.match(data.whatsNew.version ?? '', /^\d+\.\d+\.\d+$/);
	});

	test('the API down is a 503 page, except on sign-in, which still shows', async () => {
		installFetch(() => {
			throw new Error('down');
		});
		await assert.rejects(Promise.resolve(runLayoutLoad(layoutLoad as never, 'http://pi.local/projects')), (err: unknown) => isHttpError(err) && err.status === 503);
		installFetch(() => envelope({ unexpected: true }));
		await assert.rejects(Promise.resolve(runLayoutLoad(layoutLoad as never, 'http://pi.local/projects')), (err: unknown) => isHttpError(err) && err.status === 503);
		const signin = (await runLayoutLoad(layoutLoad as never, 'http://pi.local/signin')) as { user: unknown };
		assert.equal(signin.user, null);
	});

	test('the page keeps noindex and sets the theme before paint from a static script', () => {
		assert.ok(APP_HTML.includes(NOINDEX));
		assert.ok(APP_HTML.includes('<script src="%sveltekit.assets%/theme-init.js" data-key="deploybot.theme"></script>'));
		assert.equal(APP_HTML.includes('nonce'), false);
		const init = readFileSync(join(root, 'static/theme-init.js'), 'utf8');
		assert.match(init, /prefers-color-scheme: dark/);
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

	test('the footer links to the legal pages on deploybot.dev and shows the contact email; sign-in links to the legal pages', () => {
		assert.equal(SITE_URL, 'https://deploybot.dev');
		const legal = ['https://deploybot.dev/privacy', 'https://deploybot.dev/terms'];
		const children = createRawSnippet(() => ({ render: () => '<p>child</p>' }));
		setPageUrl('http://console.example/projects');
		setRouteId('/projects');
		const app = render(RootLayout, { props: { children, data: LAYOUT } }).body;
		const foot = app.slice(app.indexOf('</main>'));
		assert.equal(SUPPORT_EMAIL, 'support@deploybot.dev');
		assert.deepEqual(hrefs(foot), [...legal, 'mailto:support@deploybot.dev']);
		assert.ok(text(foot).includes('support@deploybot.dev'), 'the address is readable, not only a link target');
		const data = { ...LAYOUT, next: '/projects', methods: { github: false, google: true, email: true } };
		for (const page of [SigninPage, SignupPage]) {
			const html = render(page, { props: { data } }).body;
			assert.ok(text(html).includes('By continuing you agree to the Terms of Service and acknowledge the Privacy Policy.'));
			for (const href of legal) assert.ok(hrefs(html).includes(href), href);
		}
	});
});
