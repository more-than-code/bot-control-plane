// The language of the emails to a person (docs/spec-email-language.md, api-v1 v1.106): when the console saves it.
import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { languageKeeper } from '../src/lib/account-language.ts';

function keeper(fail = false) {
	const saved: string[] = [];
	const keep = languageKeeper(async (locale) => {
		saved.push(locale);
		if (fail) throw new Error('offline');
	});
	return { saved, keep };
}

describe('the language of emails', () => {
	test('an account without one gets the language shown', () => {
		const { saved, keep } = keeper();
		keep(true, null, 'zh-CN');
		assert.deepEqual(saved, ['zh-CN']);
	});

	test('opening the console in another language changes nothing; choosing one does', () => {
		const { saved, keep } = keeper();
		keep(true, 'zh-CN', 'en');
		keep(true, 'zh-CN', 'en');
		assert.deepEqual(saved, []);
		keep(true, 'zh-CN', 'zh-TW');
		// The account's data is read again, now with the new language.
		keep(true, 'zh-TW', 'zh-TW');
		assert.deepEqual(saved, ['zh-TW']);
	});

	test('signed out nothing is saved, and a choice made there is not the next account\'s', () => {
		const { saved, keep } = keeper();
		keep(false, null, 'en');
		keep(false, null, 'zh-CN');
		assert.deepEqual(saved, []);
		keep(true, 'en', 'zh-CN');
		assert.deepEqual(saved, []);
	});

	test('a failed first save is tried again', async () => {
		const { saved, keep } = keeper(true);
		keep(true, null, 'en');
		await Promise.resolve();
		keep(true, null, 'en');
		assert.deepEqual(saved, ['en', 'en']);
	});
});
