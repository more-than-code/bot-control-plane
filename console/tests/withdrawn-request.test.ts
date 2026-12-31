import assert from 'node:assert/strict';
import { afterEach, describe, test } from 'node:test';
import { render } from 'svelte/server';
import en from '../src/lib/i18n/en.ts';
import { i18n, t } from '../src/lib/i18n.ts';
import { commandStateText } from '../src/lib/own-command.ts';
import { requestView, WITHDRAWN_MESSAGE } from '../src/lib/request-shape.ts';
import { sessionStateText } from '../src/lib/ssh-access.ts';
import ConnectPage from '../src/routes/connect/[id]/+page.svelte';
import CopyVolumePage from '../src/routes/copy-volume/[id]/+page.svelte';
import CopyPage from '../src/routes/copy/[id]/+page.svelte';
import DatabasePage from '../src/routes/database/[id]/+page.svelte';
import EnrollPage from '../src/routes/enroll/[id]/+page.svelte';
import FillFilePage from '../src/routes/fill-file/[id]/+page.svelte';
import FillPage from '../src/routes/fill/[id]/+page.svelte';
import MovePage from '../src/routes/move/[id]/+page.svelte';
import RemovePage from '../src/routes/remove/[id]/+page.svelte';
import RestorePage from '../src/routes/restore/[id]/+page.svelte';
import SetupPage from '../src/routes/setup/[id]/+page.svelte';
import SqlPage from '../src/routes/sql/[id]/+page.svelte';
import UnlockPage from '../src/routes/unlock/[id]/+page.svelte';
import { SHELL } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// api-v1 v1.148, docs/spec-withdraw-requests.md: a link that the agent took back says the same on every page.

const ID = 'WiThDrAwNrEqUeSt34567890-_abcdefghijklmnopq';
const PAGES: Record<string, unknown> = {
	fill: FillPage, 'fill-file': FillFilePage, connect: ConnectPage, copy: CopyPage, database: DatabasePage, restore: RestorePage, move: MovePage,
	'copy-volume': CopyVolumePage, setup: SetupPage, remove: RemovePage, enroll: EnrollPage, unlock: UnlockPage, sql: SqlPage
};

function draw(path: string, data: object = {}, form: unknown = null): string {
	setPageUrl(`http://console.example/${path}/${ID}`);
	const props = { data: { ...SHELL, view: 'withdrawn', request: null, message: null, note: null, connectedEnded: false, after: null, ...data }, form };
	return render(PAGES[path] as never, { props: props as never }).body.replace(/<!--[\s\S]*?-->/g, '');
}

afterEach(() => i18n.setLocale('en'));

describe('a link that the agent took back', () => {
	for (const path of Object.keys(PAGES)) {
		test(`/${path} says so in each language, with no form and no button to answer`, () => {
			for (const locale of ['en', 'zh-CN', 'zh-TW'] as const) {
				i18n.setLocale(locale);
				const html = draw(path);
				assert.ok(html.includes(t('req_withdrawn')), locale);
				assert.doesNotMatch(html, /<form|type="submit"|<input|<textarea/);
			}
		});
	}

	test('a command session says that nothing was opened', () => {
		assert.match(sessionStateText('withdrawn'), /took this link back\. Nothing was opened/);
	});

	test('a command on Deploybot’s own server says that nothing was run', () => {
		assert.match(commandStateText('withdrawn'), /took this link back\. Nothing was run/);
	});

	test('value and file requests are not called used', () => {
		assert.equal(requestView('withdrawn'), 'withdrawn');
	});

	test("the API's refusal is the console's own sentence, so it follows the language", () => {
		assert.equal(en.req_withdrawn_open, WITHDRAWN_MESSAGE);
		i18n.setLocale('zh-CN');
		const html = draw('connect', { view: 'form' }, { message: WITHDRAWN_MESSAGE, closed: true });
		assert.ok(html.includes(t('req_withdrawn_open')));
	});
});
