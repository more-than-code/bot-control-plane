import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { checkKitGuard, formatViolations } from '@more-than-code/product-kit-web/guard';
import askEn from '../src/lib/ask/en.ts';
import askZhCN from '../src/lib/ask/zh-CN.ts';
import askZhTW from '../src/lib/ask/zh-TW.ts';
import { STARTERS, CHAT_MAX_LENGTH } from '../src/lib/chat.ts';
import en from '../src/lib/i18n/en.ts';
import zhCN from '../src/lib/i18n/zh-CN.ts';
import zhTW from '../src/lib/i18n/zh-TW.ts';
import { leaveSaved } from '../src/lib/leave-saved.ts';

test('every text of the page is translated, and none is written in a component (kit guard)', () => {
	const violations = checkKitGuard({
		root: new URL('..', import.meta.url),
		topPages: ['/ask'],
		i18n: {
			base: { ...askEn, ...en },
			locales: { 'zh-CN': { ...askZhCN, ...zhCN }, 'zh-TW': { ...askZhTW, ...zhTW } },
			folders: ['src'],
			words: ['Deploybot', 'deploybot.dev']
		}
	});
	assert.deepEqual(violations, [], formatViolations(violations));
});

test('a translation keeps the values of its sentence', () => {
	const values = (text: string) => (text.match(/\{\w+\}/g) ?? []).sort();
	for (const table of [zhCN, zhTW]) {
		for (const [key, text] of Object.entries(table)) assert.deepEqual(values(text), values(en[key as keyof typeof en]), key);
	}
});

test('a question the page offers fits the chat, in every language', () => {
	for (const table of [en, zhCN, zhTW]) for (const key of STARTERS) assert.ok(table[key].length <= CHAT_MAX_LENGTH);
});

test("the visitor's console keeps its language under the same name, so it opens in the page's", () => {
	const key = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8').match(/key: '(\w+)'/)?.[1];
	assert.ok(key('../src/lib/i18n.ts'));
	assert.equal(key('../src/lib/i18n.ts'), key('../../../console/src/lib/i18n.ts'));
	const linked = readFileSync(new URL('../src/lib/i18n.ts', import.meta.url), 'utf8').match(/leaveSaved\('(\w+)'/)?.[1];
	assert.equal(linked, key('../src/lib/i18n.ts'));
});

test("a link's language is not kept, and does not replace the one the visitor picked", async (context) => {
	const store = new Map<string, string>();
	const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
	const put = (value: unknown) => Object.defineProperty(globalThis, 'localStorage', { value, configurable: true });
	context.after(() => (original ? Object.defineProperty(globalThis, 'localStorage', original) : Reflect.deleteProperty(globalThis, 'localStorage')));
	put({
		getItem: (key: string) => store.get(key) ?? null,
		setItem: (key: string, value: string) => store.set(key, value),
		removeItem: (key: string) => store.delete(key)
	});
	const link = async () => void store.set('language', 'zh-CN');
	await leaveSaved('language', link);
	assert.equal(store.has('language'), false);
	store.set('language', 'en');
	await leaveSaved('language', link);
	assert.equal(store.get('language'), 'en');

	let shown = false;
	put({ getItem: () => { throw new Error('storage is off'); } });
	await leaveSaved('language', async () => void (shown = true));
	assert.ok(shown);
});
