import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import { test } from 'node:test';
import { render } from 'svelte/server';
import { isPublicPage, load as layoutLoad } from '../src/routes/+layout.ts';
import {
	applyThemeClass,
	parseTheme,
	rememberTheme,
	savedTheme,
	THEME_COOKIE,
	THEME_MAX_AGE,
	themeCookie
} from '../src/lib/theme.ts';
import ThemeSwitch from '../src/lib/components/ThemeSwitch.svelte';
import { envelope, installFetch, runLayoutLoad } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

/** Runs static/theme-init.js against a fake document with `cookie` and an OS preference; returns the html marker. */
function runThemeInit(cookie: string, prefersDark: boolean): { dark: boolean; dataTheme: string | null } {
	const classes = new Set<string>();
	const attrs = new Map<string, string>();
	const root = {
		classList: {
			add: (name: string) => void classes.add(name),
			toggle: (name: string, on: boolean) => (on ? classes.add(name) : classes.delete(name), on)
		},
		setAttribute: (name: string, value: string) => void attrs.set(name, value),
		getAttribute: (name: string) => attrs.get(name) ?? null
	};
	const context = {
		document: { cookie, documentElement: root },
		window: { matchMedia: () => ({ matches: prefersDark, addEventListener() {} }) }
	};
	runInNewContext(readFileSync(new URL('../static/theme-init.js', import.meta.url), 'utf8'), context);
	return { dark: classes.has('dark'), dataTheme: attrs.get('data-theme') ?? null };
}

test('an invalid theme cookie counts as system and is never copied through', () => {
	assert.equal(parseTheme(undefined), 'system');
	assert.equal(parseTheme(''), 'system');
	assert.equal(parseTheme('blue'), 'system');
	assert.equal(parseTheme('Dark'), 'system');
	assert.equal(parseTheme('system'), 'system');
	assert.equal(parseTheme('light'), 'light');
	assert.equal(parseTheme('dark'), 'dark');
});

test('the page sets the saved theme before paint from static/theme-init.js', () => {
	for (const [cookie, prefersDark, expected] of [
		['', false, { dark: false, dataTheme: 'system' }],
		['', true, { dark: true, dataTheme: 'system' }],
		['bot_ui_theme=system', true, { dark: true, dataTheme: 'system' }],
		['a=1; bot_ui_theme=light', true, { dark: false, dataTheme: null }],
		['bot_ui_theme=dark; b=2', false, { dark: true, dataTheme: null }],
		['bot_ui_theme="><script>', false, { dark: false, dataTheme: 'system' }],
		// The retired HttpOnly cookie is not readable here and is ignored by name too (§12 A8).
		['bot_theme=dark', false, { dark: false, dataTheme: 'system' }]
	] as const) {
		assert.deepEqual(runThemeInit(cookie, prefersDark), expected, cookie);
	}
});

test('the theme cookie is a plain browser cookie, renamed from the HttpOnly bot_theme (§12 A8)', () => {
	assert.equal(THEME_COOKIE, 'bot_ui_theme');
	assert.equal(THEME_MAX_AGE, 31536000);
	assert.equal(themeCookie('dark', false), 'bot_ui_theme=dark; Path=/; Max-Age=31536000; SameSite=Lax');
	assert.equal(themeCookie('light', true), 'bot_ui_theme=light; Path=/; Max-Age=31536000; SameSite=Lax; Secure');
	assert.equal(themeCookie('system', true).includes('HttpOnly'), false);
});

test('savedTheme and the layout read the cookie; /theme is no page', async () => {
	const g = globalThis as { document?: unknown };
	const previous = g.document;
	try {
		g.document = undefined;
		assert.equal(savedTheme(), 'system');
		g.document = { cookie: 'x=1; bot_ui_theme=dark' };
		assert.equal(savedTheme(), 'dark');
		g.document = { cookie: 'bot_ui_theme=blue' };
		assert.equal(savedTheme(), 'system');
		g.document = { cookie: 'bot_ui_theme=light' };
		installFetch(() => envelope(null, 401, 'unauthorized', 'sign in'));
		const data = (await runLayoutLoad(layoutLoad as never, 'http://console.example/signin')) as { theme: string };
		assert.equal(data.theme, 'light');
	} finally {
		g.document = previous;
	}
	assert.equal(isPublicPage('/theme'), false);
});

test('rememberTheme writes the cookie in the browser, Secure over https, and does nothing outside the browser', () => {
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

test('app.html loads the theme script before paint, with no inline script or nonce', () => {
	const html = readFileSync(new URL('../src/app.html', import.meta.url), 'utf8');
	const head = html.slice(0, html.indexOf('%sveltekit.head%'));
	assert.match(head, /<script src="%sveltekit\.assets%\/theme-init\.js"><\/script>/);
	assert.equal(/<script>|nonce/.test(html), false);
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
