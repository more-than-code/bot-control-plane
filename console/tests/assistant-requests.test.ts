// The bigger jobs the assistant asks for (api-v1 v1.157, docs/spec-assistant-requests.md): each one's card, which leads to the
// request's own page, and what it says once the person answered there.
import assert from 'node:assert/strict';
import { afterEach, describe, test } from 'node:test';
import type { ChatMessage } from '@more-than-code/product-kit-web/chat';
import { ChatAction } from '@more-than-code/product-kit-web/chat';
import { render } from 'svelte/server';
import { actionRecord, CARD_TOOLS, startActions } from '../src/lib/assistant-actions.ts';
import { startSession } from '../src/lib/assistant-session.ts';
import { i18n } from '../src/lib/i18n.ts';
import { envelope, installFetch } from './harness.ts';

const CHAT = '00000000-0000-4000-8000-00000000000c';
const ID = '00000000-0000-4000-8000-0000000000a1';
const savedFetch = globalThis.fetch;
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/ class="[^"]*"/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();
const row = (field: string, to: string, from?: string) => ({ field, to, ...(from === undefined ? {} : { from }) });

const view = (kind: string, entry: string, changes: object[], more: object = {}) => ({
	id: ID, kind, project_id: CHAT, project: 'Shop', org: 'Acme', host_id: null, host: '', entry, changes, plan: '', level: 'highest', review: '/restore/abc', passkey: true,
	state: 'waiting', outcome: '', detail: '', started_at: null, expires_at: new Date(Date.now() + 300_000).toISOString(), ...more
});
const KINDS = {
	setup: view('setup', 'Shop', [row('new_project', 'Shop'), row('access:pi1', 'deploy'), row('access:pi2', 'metrics'), row('domain', 'shop.example.com')], { level: 'ordinary', project: '', project_id: null, review: '/setup/abc' }),
	backups: view('database_setup', 'orders', [row('new_database', 'orders'), row('host', 'pi1'), row('address_setting', 'app.DATABASE_URL'), row('network', 'project'), row('schedule', 'daily 03:30 UTC'), row('keep_hourly_days', '2'), row('keep_daily_days', '31'), row('test', 'weekly')], { level: 'ordinary', review: '/database/abc' }),
	fewer: view('database_setup', 'orders', [row('schedule', 'off', 'weekly monday 03:30 UTC')], { level: 'interrupts', review: '/database/abc' }),
	restore: view('database_restore', 'orders', [row('backup', '2026-12-30 03:30 UTC'), row('from', 'orders'), row('to', 'orders')]),
	rehearsal: view('database_move', 'orders-new', [row('from', 'orders'), row('to', 'orders-new'), row('mode', 'rehearsal')], { level: 'interrupts', review: '/move/abc' }),
	move: view('database_move', 'orders-new', [row('from', 'orders'), row('to', 'orders-new'), row('mode', 'final')], { review: '/move/abc' }),
	copy: view('volume_copy', 'web', [row('volume', 'data'), row('from_host', 'pi1'), row('to_host', 'pi2'), row('mode', 'final')], { review: '/copy-volume/abc' }),
	hosts: view('host_approval', '2', [row('servers', 'pi8, pi9'), row('access_of:Shop', 'deploy')], { project: '', project_id: null, review: '/enroll/abc' }),
	removal: view('host_removal', '1', [row('host', 'pi9')], { project: '', project_id: null, review: '/remove/abc' })
};
const message = (output: unknown, tool: string) => ({ id: 'm', role: 'assistant', parts: [{ type: `tool-${tool}`, toolCallId: 'call', state: 'output-available', input: {}, output }] }) as unknown as ChatMessage;
function chat(output: unknown, tool = 'request_database_restore') {
	const session = startSession(CHAT, [message(output, tool)], () => {});
	const actions = startActions(session, CHAT, () => true);
	const card = { callId: 'call', name: tool, input: {}, output, message: session.messages[0], latest: true };
	return { actions, card, shown: () => actions.shown(card)! };
}
const show = (output: unknown) => {
	const { actions, card } = chat(output);
	return render(ChatAction as never, { props: { actions, card } as never }).body;
};

describe('a request on a card', { concurrency: false }, () => {
	afterEach(async () => {
		globalThis.fetch = savedFetch;
		await i18n.setLocale('en');
	});

	test('it leads to its page in a new tab, and the card itself confirms nothing', () => {
		for (const [name, output] of Object.entries(KINDS)) {
			const html = show(output);
			assert.ok(html.includes(`href="http://console.example${output.review}"`) || html.includes(`href="${output.review}"`), `${name}: ${html}`);
			assert.match(html, /target="_blank"/);
			assert.doesNotMatch(text(html), /Confirm|Cancel/, name);
		}
	});

	test('every row has its name and its words, in the three languages', async () => {
		const said = (output: object) => text(show(output));
		assert.match(said(KINDS.setup), /Set up Shop.*Organization Acme.*New project Shop.*Access to pi1 deploy.*Access to pi2 metrics.*Domain shop\.example\.com/);
		assert.match(said(KINDS.backups), /Set up backups of orders.*Project Shop Database orders.*Host pi1 Connection URL app\.DATABASE_URL Network .*Schedule .*03:30.*Keep every copy \(days\) 2 Then keep one a day \(days\) 31 Restore test/);
		assert.match(said(KINDS.fewer), /Change the backups of orders.*Backups stop, or copies are kept for a shorter time/);
		assert.match(said(KINDS.restore), /Replace orders with a backup/);
		assert.match(said(KINDS.rehearsal), /Copy a database into orders-new.*Replaces the data in the target database.*How Rehearsal/);
		assert.match(said(KINDS.move), /How Final move/);
		assert.match(said(KINDS.copy), /Copy the files of web to another host.*Service web.*Volume data From host pi1 To host pi2 How For real: the apps stop/);
		assert.match(said(KINDS.hosts), /Add 2 new hosts.*Servers pi8, pi9 Access of Shop deploy/);
		assert.match(said(KINDS.removal), /Remove 1 host .*Host pi9/);
		for (const [locale, title] of [['zh-CN', /用备份替换 orders.*数据库 orders/], ['zh-TW', /用備份取代 orders.*資料庫 orders.*查看請求/]] as const) {
			await i18n.setLocale(locale);
			assert.match(said(KINDS.restore), title);
			// No row falls back to the API's field name or its English word.
			for (const output of Object.values(KINDS)) assert.doesNotMatch(said(output), /\b(new_project|access|domain|schedule|keep_\w+|network|mode|rehearsal|final|daily|weekly|deploy|metrics|servers|volume)\b/, locale);
		}
	});

	test('the level is the one of the page, and only the API raises it', () => {
		const level = (output: object, value?: string) => actionRecord(value ? { ...output, level: value } : output)?.impact.severity;
		assert.deepEqual([KINDS.setup, KINDS.backups, KINDS.fewer, KINDS.restore, KINDS.move, KINDS.removal].map((output) => level(output)), ['medium', 'medium', 'high', 'high', 'high', 'high']);
		assert.equal(level({ ...KINDS.setup, changes: [row('new_project', 'Shop')] }), 'low');
		assert.equal(level(KINDS.setup, 'highest'), 'high');
	});

	test('without an address it offers no Confirm, and with no rows there is no card', () => {
		for (const review of [null, undefined, 5, 'https://evil.example/x', '//evil.example/x', 'javascript:alert(1)']) {
			const html = show({ ...KINDS.restore, review });
			assert.doesNotMatch(html, /href="[^"]*(evil|javascript)/, String(review));
			assert.doesNotMatch(text(html), /Confirm/, String(review));
		}
		assert.equal(actionRecord({ ...KINDS.restore, changes: [] }), undefined);
		for (const state of ['running', 'failed', 'constructor']) assert.equal(actionRecord({ ...KINDS.restore, state }), undefined, state);
	});

	test('each end has its own words, and none claims that nothing changed', () => {
		const end = (state: string, outcome = '', detail = '') => text(show({ ...KINDS.setup, state, outcome, detail }));
		assert.match(end('done', 'approved'), /You approved it on its page\. Anything you left out there was not done\./);
		assert.match(end('cancelled'), /You declined it on its page\./);
		assert.match(end('withdrawn'), /This request was taken back\./);
		assert.match(end('withdrawn', 'unknown'), /no longer exists/);
		assert.match(end('withdrawn', '', 'These steps had run already'), /These steps had run already/);
		for (const state of ['done', 'cancelled', 'withdrawn', 'expired']) assert.doesNotMatch(end(state), /Nothing (has )?changed|href=/i, state);
	});

	test('the card asks the chat how the request ended', async () => {
		const ended = { ...KINDS.restore, state: 'done', outcome: 'approved' };
		const calls = installFetch(() => envelope({ id: CHAT, title: 'x', messages: [message(ended, 'request_database_restore')], busy: false }));
		const { actions, shown } = chat(KINDS.restore);
		assert.equal(shown().state, 'waiting');
		await actions.refresh?.(ID);
		assert.ok(calls.length > 0);
		assert.equal(shown().state, 'approved');
	});

	test('back up now and take back are confirmed in the chat', () => {
		const backup = view('backup', 'orders', [], { level: 'ordinary', review: null, passkey: false, host: 'pi1' });
		assert.match(text(show(backup)), /Back up orders now.*Nothing stops.*Database orders Host pi1.*Confirm Cancel/);
		assert.equal(actionRecord({ ...backup, state: 'done', outcome: 'queued' })?.result, actionRecord({ ...backup, state: 'done', outcome: 'succeeded' })?.result);
		const back = view('take_back', 'orders', [row('request', 'database_restore')], { level: 'ordinary', review: null, passkey: false });
		assert.match(text(show(back)), /Take back the request about orders.*Request Database restore/);
		assert.equal(CARD_TOOLS.length, new Set(CARD_TOOLS).size);
	});
});
