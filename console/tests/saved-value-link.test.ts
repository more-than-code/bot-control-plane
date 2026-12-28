import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { envKeyLink, envLinkNote } from '../src/lib/env-generate.ts';
import { savedKeyNote, savedKeyRequest, savedValueHref, withoutSavedKey } from '../src/lib/saved-value-link.ts';
import { PROJECT } from './harness.ts';

// DD 8vxp: after a save, the fill page links to the key where it is kept.
const source = (path: string) => readFileSync(new URL(`../src/${path}`, import.meta.url), 'utf8');
const secret = { is_secret: true, needs_value: false, reveal_pending: false, generated: false };
const params = (href: string) => new URL(href, 'http://console.example').searchParams;

describe('link to a saved value', () => {
	test('a shared set opens its key on Settings', () => {
		const href = savedValueHref({ project_id: PROJECT.id, set: 'services', entry: '', key: 'STRIPE_API_KEY' })!;
		assert.equal(href, `/projects/${PROJECT.id}?tab=settings&env.set=services&env.key=STRIPE_API_KEY&env.do=view#env-sets`);
		assert.deepEqual(envKeyLink(params(href)), { set: 'services', key: 'STRIPE_API_KEY', action: 'view' });
	});

	test('a private set opens the key in its entry, named by the API or by the set', () => {
		for (const entry of ['web', '']) {
			const href = savedValueHref({ project_id: PROJECT.id, set: '@web', entry, key: 'TOKEN' })!;
			assert.equal(href, `/projects/${PROJECT.id}?tab=catalog&catalog.q=web&catalog.key=TOKEN`);
			assert.deepEqual(savedKeyRequest(params(href)), { entry: 'web', key: 'TOKEN' });
		}
	});

	test("an entry's plain value opens its own env in the same drawer; no link when no place is named (api-v1 v1.128)", () => {
		assert.equal(savedValueHref({ project_id: PROJECT.id, set: '', entry: 'web', key: 'CLIENT_ID' }), `/projects/${PROJECT.id}?tab=catalog&catalog.q=web&catalog.key=CLIENT_ID`);
		assert.equal(savedValueHref({ project_id: PROJECT.id, set: '', entry: '', key: 'CLIENT_ID' }), null);
		const dialog = source('routes/projects/[id]/CatalogImageDialog.svelte');
		assert.match(dialog, /Object\.hasOwn\(entry\.spec\.env, linkedKey\)/);
		assert.match(dialog, /linkedKey=\{checksRead \? inlineKey : null\}/);
	});

	test('a malformed link is ignored, and closing the drawer drops only catalog.key', () => {
		for (const query of ['catalog.q=web', 'catalog.key=TOKEN', 'catalog.q=web&catalog.key=token', 'catalog.q=We%20b&catalog.key=TOKEN']) {
			assert.equal(savedKeyRequest(new URLSearchParams(query)), null, query);
		}
		assert.equal(withoutSavedKey(new URL('http://console.example/projects/x?tab=catalog&catalog.q=web&catalog.key=TOKEN')), '/projects/x?tab=catalog&catalog.q=web');
	});

	test('the note says how to see the value, or that it is there, missing or gone', () => {
		const note = (row: object) => savedKeyNote('web', 'TOKEN', [{ key: 'TOKEN', ...secret, ...row }]);
		assert.match(note({ can_reveal: true }).text, /use Show value on its row/);
		assert.match(note({ reveal_pending: true }).text, /use Reveal once/);
		assert.equal(note({}).text, 'TOKEN is saved here.');
		assert.match(note({ needs_value: true }).text, /still needs a value/);
		assert.deepEqual(savedKeyNote('web', 'TOKEN', []), { tone: 'error', text: 'This link points at TOKEN, which web does not have any more.' });
		assert.equal(envLinkNote({ set: 'app', key: 'ID', action: 'view' }, [{ key: 'ID', is_secret: false, reveal_pending: false }]).text, 'ID is saved here.');
	});

	test('the drawer points at the key and never presses or focuses a button', () => {
		const keys = source('routes/projects/[id]/PrivateKeys.svelte');
		const follow = keys.slice(keys.indexOf('async function followLink'), keys.indexOf('function take('));
		assert.match(follow, /-link`\)/);
		assert.equal(/revealKey =|regenKey =|showKey =|showOnce\(/.test(follow), false);
	});
});
