import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import type { Handle } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { handle } from '../src/hooks.server.ts';
import { isPublicPath } from '../src/lib/server/session.ts';
import {
	applyThemeClass,
	applyThemeMarker,
	cookieTheme,
	LEGACY_THEME_COOKIE,
	parseTheme,
	rememberTheme,
	THEME_COOKIE,
	THEME_MAX_AGE,
	themeCookie,
	themeCookieOptions
} from '../src/lib/theme.ts';
import ThemeSwitch from '../src/lib/components/ThemeSwitch.svelte';
import { fakeEvent, useApi, restoreEnv } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

test('an invalid theme cookie counts as system and is never copied through', () => {
	assert.equal(parseTheme(undefined), 'system');
	assert.equal(parseTheme(''), 'system');
	assert.equal(parseTheme('blue'), 'system');
	assert.equal(parseTheme('Dark'), 'system');
	assert.equal(parseTheme('system'), 'system');
	assert.equal(parseTheme('light'), 'light');
	assert.equal(parseTheme('dark'), 'dark');
	const raw = '"><script>alert(1)</script>';
	const html = applyThemeMarker('<html lang="en"><body>ok</body></html>', parseTheme(raw));
	assert.equal(html, '<html data-theme="system" lang="en"><body>ok</body></html>');
	assert.equal(html.includes(raw), false);
	assert.equal(html.includes('class="dark"'), false);
});

test('the theme cookie is a plain browser cookie, renamed from the HttpOnly bot_theme (§12 A8)', () => {
	assert.equal(THEME_COOKIE, 'bot_ui_theme');
	assert.equal(LEGACY_THEME_COOKIE, 'bot_theme');
	assert.equal(THEME_MAX_AGE, 31536000);
	assert.equal(themeCookie('dark', false), 'bot_ui_theme=dark; Path=/; Max-Age=31536000; SameSite=Lax');
	assert.equal(themeCookie('light', true), 'bot_ui_theme=light; Path=/; Max-Age=31536000; SameSite=Lax; Secure');
	assert.equal(themeCookie('system', true).includes('HttpOnly'), false);
	const http = themeCookieOptions(new URL('http://console.example/projects'));
	assert.deepEqual(http, { httpOnly: false, sameSite: 'lax', path: '/', maxAge: THEME_MAX_AGE, secure: false });
	assert.equal(themeCookieOptions(new URL('https://console.example/projects')).secure, true);
	// The current cookie wins; the retired one counts only while the current is missing; both allowlisted.
	assert.equal(cookieTheme('light', 'dark'), 'light');
	assert.equal(cookieTheme(undefined, 'dark'), 'dark');
	assert.equal(cookieTheme(undefined, '"><x'), 'system');
	assert.equal(cookieTheme(undefined, undefined), 'system');
});

test('rememberTheme writes the cookie in the browser, Secure over https, and does nothing during SSR', () => {
	const g = globalThis as { document?: unknown; location?: unknown };
	const previous = { document: g.document, location: g.location };
	try {
		g.document = undefined;
		assert.doesNotThrow(() => rememberTheme('dark'));
		const doc = { cookie: '' };
		g.document = doc;
		g.location = { protocol: 'https:' };
		rememberTheme('dark');
		assert.equal(doc.cookie, themeCookie('dark', true));
		g.location = { protocol: 'http:' };
		rememberTheme('light');
		assert.equal(doc.cookie, themeCookie('light', false));
	} finally {
		g.document = previous.document;
		g.location = previous.location;
	}
});

async function renderThroughHook(cookies: Record<string, string>) {
	const { event, jar, sets } = fakeEvent({ url: 'http://console.example/signin' });
	for (const [name, value] of Object.entries(cookies)) jar.set(name, value);
	let seen = '';
	const response = await handle({
		event,
		resolve: (async (_event: unknown, opts?: { transformPageChunk?: (chunk: { html: string }) => string }) => {
			const html = '<html lang="en"><body>theme</body></html>';
			seen = opts?.transformPageChunk ? opts.transformPageChunk({ html }) : html;
			return new Response(seen);
		}) as Parameters<Handle>[0]['resolve']
	} as Parameters<Handle>[0]);
	return { response, seen, jar, sets };
}

test('/theme is gone and the hook writes one marker from the cookie', async () => {
	assert.equal(isPublicPath('/theme'), false);
	useApi('https://api.test');
	try {
		for (const [cookie, expected] of [
			[undefined, '<html data-theme="system" lang="en">'],
			['system', '<html data-theme="system" lang="en">'],
			['light', '<html lang="en">'],
			['dark', '<html class="dark" lang="en">'],
			['not-a-theme', '<html data-theme="system" lang="en">']
		] as const) {
			const { response, seen, sets } = await renderThroughHook(cookie ? { [THEME_COOKIE]: cookie } : {});
			assert.equal(response.status, 200);
			assert.equal(seen.startsWith(expected), true);
			assert.equal((seen.match(/class="dark"/g) ?? []).length, cookie === 'dark' ? 1 : 0);
			assert.equal((seen.match(/data-theme="system"/g) ?? []).length, cookie === 'light' || cookie === 'dark' ? 0 : 1);
			if (cookie === 'not-a-theme') assert.equal(seen.includes('not-a-theme'), false);
			assert.deepEqual(sets, []);
		}
	} finally {
		restoreEnv();
	}
});

test('the hook moves a retired HttpOnly bot_theme to the browser cookie and clears it (§12 A8)', async () => {
	useApi('https://api.test');
	try {
		const moved = await renderThroughHook({ [LEGACY_THEME_COOKIE]: 'dark' });
		assert.equal(moved.seen.startsWith('<html class="dark" lang="en">'), true);
		assert.equal(moved.jar.get(THEME_COOKIE), 'dark');
		assert.equal(moved.jar.has(LEGACY_THEME_COOKIE), false);
		const set = moved.sets.find((op) => op.op === 'set');
		assert.equal(set?.name, THEME_COOKIE);
		assert.equal(set?.options?.httpOnly, false);
		assert.equal(moved.sets.some((op) => op.op === 'delete' && op.name === LEGACY_THEME_COOKIE), true);

		// Both present: the browser's choice wins and stays; the retired one is only cleared.
		const both = await renderThroughHook({ [THEME_COOKIE]: 'light', [LEGACY_THEME_COOKIE]: 'dark' });
		assert.equal(both.seen.startsWith('<html lang="en">'), true);
		assert.equal(both.jar.get(THEME_COOKIE), 'light');
		assert.equal(both.sets.some((op) => op.op === 'set'), false);
		assert.equal(both.sets.some((op) => op.op === 'delete' && op.name === LEGACY_THEME_COOKIE), true);

		// A junk retired value moves as system, never copied through.
		const junk = await renderThroughHook({ [LEGACY_THEME_COOKIE]: '"><script>' });
		assert.equal(junk.jar.get(THEME_COOKIE), 'system');
	} finally {
		restoreEnv();
	}
});

test('ThemeSwitch renders the three choices and marks the current one', () => {
	setPageUrl('http://console.example/projects');
	for (const current of ['system', 'light', 'dark'] as const) {
		const html = render(ThemeSwitch, { props: { value: current } }).body;
		assert.match(html, />System</);
		assert.match(html, />Light</);
		assert.match(html, />Dark</);
		const marked = [...html.matchAll(/<button\b[^>]*>/g)].map((match) => match[0]);
		const on = marked.filter((tag) => tag.includes('data-state="on"') || tag.includes('aria-checked="true"'));
		assert.equal(on.length, 1);
		assert.equal(on[0]?.includes(`value="${current}"`) || on[0]?.includes(`data-value="${current}"`), true);
	}
});

test('ThemeSwitch posts nothing: it applies the class and writes the cookie in the browser (D6)', () => {
	setPageUrl('http://console.example/projects?tab=hosts');
	const html = render(ThemeSwitch, { props: { value: 'dark' } }).body;
	assert.equal(/<form\b/.test(html), false);
	assert.equal(html.includes('/theme'), false);
	const source = readFileSync(new URL('../src/lib/components/ThemeSwitch.svelte', import.meta.url), 'utf8');
	assert.match(source, /applyThemeClass\(nextTheme\);\s*\/\/[^\n]*\n\s*rememberTheme\(nextTheme\);/);
	assert.equal(source.includes('requestSubmit'), false);
});

test('the layout mounts ThemeSwitch with the loaded theme', () => {
	const layout = readFileSync(new URL('../src/routes/+layout.svelte', import.meta.url), 'utf8');
	assert.match(layout, /<ThemeSwitch value=\{data\.theme\}/);
});

test('the app.html head script follows system and a dark OS preference', () => {
	const html = readFileSync(new URL('../src/app.html', import.meta.url), 'utf8');
	assert.match(html, /nonce="%sveltekit\.nonce%"/);
	assert.match(html, /getAttribute\('data-theme'\) === 'system'/);
	assert.match(html, /prefers-color-scheme:\s*dark/);
});

test('applyThemeClass sets dark, light, and system on the document', () => {
	const g = globalThis as { document?: unknown; window?: unknown };
	const previous = { document: g.document, window: g.window };
	g.document = undefined;
	g.window = undefined;
	assert.doesNotThrow(() => applyThemeClass('dark'));
	assert.doesNotThrow(() => applyThemeClass('system'));
	assert.doesNotThrow(() => applyThemeClass('light'));

	const classes = new Set<string>();
	const attrs = new Map<string, string>();
	const root = {
		classList: {
			toggle(name: string, on: boolean) {
				if (on) classes.add(name);
				else classes.delete(name);
				return on;
			}
		},
		setAttribute(name: string, value: string) {
			attrs.set(name, value);
		},
		removeAttribute(name: string) {
			attrs.delete(name);
		}
	};
	function install(prefersDark: boolean) {
		g.document = { documentElement: root };
		g.window = { matchMedia: (query: string) => ({ matches: prefersDark && query.includes('dark') }) };
	}
	try {
		install(true);
		applyThemeClass('dark');
		assert.equal(classes.has('dark'), true);
		assert.equal(attrs.has('data-theme'), false);

		applyThemeClass('light');
		assert.equal(classes.has('dark'), false);
		assert.equal(attrs.has('data-theme'), false);

		applyThemeClass('system');
		assert.equal(classes.has('dark'), true);
		assert.equal(attrs.get('data-theme'), 'system');

		install(false);
		applyThemeClass('system');
		assert.equal(classes.has('dark'), false);
		assert.equal(attrs.get('data-theme'), 'system');

		applyThemeClass('light');
		assert.equal(classes.has('dark'), false);
		assert.equal(attrs.has('data-theme'), false);
	} finally {
		g.document = previous.document;
		g.window = previous.window;
	}
});
