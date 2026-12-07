import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { adoptLegacyTheme, LEGACY_THEME_COOKIE, THEME_KEY } from '../src/lib/legacy-theme.ts';

// The theme is the kit's (product-kit web/v0.5.0 `theme`): createTheme, ThemeSwitch and theme-init.js, tested there.

const read = (path: string) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');

test("static/theme-init.js is the kit's file, byte for byte", () => {
	const ours = readFileSync(new URL('../static/theme-init.js', import.meta.url));
	const kit = readFileSync(new URL('../node_modules/@more-than-code/product-kit-web/dist/components/theme/theme-init.js', import.meta.url));
	assert.ok(ours.equals(kit), 'copy node_modules/@more-than-code/product-kit-web/dist/components/theme/theme-init.js to static/');
});

test('app.html loads theme-init.js before paint with the Deploybot key, with no inline script or nonce', () => {
	const html = read('src/app.html');
	const head = html.slice(0, html.indexOf('%sveltekit.head%'));
	assert.match(head, /<script src="%sveltekit\.assets%\/theme-init\.js" data-key="deploybot\.theme"><\/script>/);
	assert.equal(/<script>|nonce/.test(html), false);
	assert.equal(THEME_KEY, 'deploybot.theme');
});

test('the layout makes the theme once with the same key, after moving the old cookie over', () => {
	const layout = read('src/routes/+layout.svelte');
	assert.match(layout, /adoptLegacyTheme\(.*\);\s*const theme = createTheme\(\{ key: THEME_KEY \}\);/);
	assert.equal((layout.match(/createTheme\(/g) ?? []).length, 1);
	assert.match(layout, /<AccountMenu [^>]*\{theme\}/);
	assert.match(layout, /\{:else\}<ThemeSwitch \{theme\} \/>/);
	assert.doesNotMatch(read('src/routes/+layout.ts'), /theme/i);
	for (const gone of ['src/lib/theme.ts', 'src/lib/components/ThemeSwitch.svelte', 'src/lib/avatar.ts', 'src/lib/components/AccountSheet.svelte'])
		assert.equal(existsSync(new URL(`../${gone}`, import.meta.url)), false, gone);
});

function fakeStore(initial: Record<string, string> = {}) {
	const map = new Map(Object.entries(initial));
	return {
		map,
		getItem: (key: string) => map.get(key) ?? null,
		setItem: (key: string, value: string) => void map.set(key, value)
	};
}

test('adoptLegacyTheme copies light or dark from bot_ui_theme once and clears the cookie', () => {
	const clear = `${LEGACY_THEME_COOKIE}=; Path=/; Max-Age=0; SameSite=Lax`;
	for (const [cookie, saved, want] of [
		['a=1; bot_ui_theme=dark', undefined, 'dark'],
		['bot_ui_theme=light; b=2', undefined, 'light'],
		// A choice already in localStorage wins.
		['bot_ui_theme=dark', 'light', 'light'],
		// System, or anything else, saves nothing: system is the default.
		['bot_ui_theme=system', undefined, undefined],
		['bot_ui_theme="><script>', undefined, undefined]
	] as const) {
		const store = fakeStore(saved ? { [THEME_KEY]: saved } : {});
		const doc = { cookie };
		adoptLegacyTheme(store, doc);
		assert.equal(store.map.get(THEME_KEY), want, cookie);
		assert.equal(doc.cookie, clear, cookie);
	}
	// No old cookie: nothing is written, not even the clearing cookie.
	const store = fakeStore();
	const doc = { cookie: 'x=1' };
	adoptLegacyTheme(store, doc);
	assert.equal(store.map.size, 0);
	assert.equal(doc.cookie, 'x=1');
	// Outside the browser, or storage off.
	assert.doesNotThrow(() => adoptLegacyTheme(null, null));
	assert.doesNotThrow(() => adoptLegacyTheme(null, { cookie: 'bot_ui_theme=dark' }));
	// Storage refusing the write keeps the cookie for the next load.
	const refusing = {
		getItem: () => null,
		setItem: () => {
			throw new Error('quota');
		}
	};
	const kept = { cookie: 'bot_ui_theme=dark' };
	adoptLegacyTheme(refusing, kept);
	assert.equal(kept.cookie, 'bot_ui_theme=dark');
});
