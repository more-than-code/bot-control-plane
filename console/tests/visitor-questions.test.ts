// Visitor questions (docs/spec-visitor-questions.md, api-v1 v1.133): who gets the page, what it reads and sends, and that
// what strangers wrote is shown as plain text.
import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { i18n } from '../src/lib/i18n.ts';
import type { CredentialJson } from '../src/lib/passkey.ts';
import { deleteAll, deleteChat, loadKey, loadSummaries, makeKey, removeKey, searchChats } from '../src/lib/visitor-questions.ts';
import Page from '../src/routes/visitor-questions/+page.svelte';
import { load } from '../src/routes/visitor-questions/+page.ts';
import { envelope, installFetch, USER } from './harness.ts';

const savedFetch = globalThis.fetch;
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^>"])*>/g, ' ').replace(/\s+/g, ' ').trim();
const CREDENTIAL = { id: 'c' } as unknown as CredentialJson;
const MARKUP = '<a href="https://evil.example">win</a> [here](https://evil.example)';

const KEY = { made_at: '2026-12-29T07:00:00Z', chats: 2, last_day: '2026-12-29' };
const RESULT = {
	counts: [
		{ chat: 'ask', chats: 42, questions: 90, chats_before: 30, questions_before: 61 },
		{ chat: 'demo', chats: 1, questions: 1, chats_before: 0, questions_before: 0 },
		{ chat: 'console', chats: 9, questions: 9, chats_before: 0, questions_before: 0 }
	],
	dropped: 3,
	sampled: true,
	left_out: 1,
	top: [{ text: 'What does it cost?', chats: 14 }, { chats: 3 }],
	refused: [{ text: MARKUP, chats: 2 }],
	unanswered: [],
	suggestions: [
		{ kind: 'fact', text: 'Say what it costs.', chats: 14 },
		{ kind: 'sentence', old: 'Runs on your servers.', new: 'Runs on any Linux server.', chats: 11 },
		{ kind: 'run', text: 'rm', chats: 1 }
	]
};
const WEEK = { week: 1, from: '2026-12-27', to: '2027-01-02', mailed_at: null, result: RESULT };
const CHAT = { id: 'ABCDEFGHIJKLMNOP', chat: 'ask', language: 'en', day: '2026-12-29', turns: [{ question: `Is it free?\n${MARKUP}`, answer: 'Yes.', end: 'answered' }, { question: 'And cats?', answer: '', end: 'refused' }] };

/** The API with one week and one chat. */
const api = () =>
	installFetch((call) => {
		if (call.url.pathname.endsWith('/key')) return envelope(KEY);
		if (call.url.pathname.endsWith('/summaries')) return envelope({ items: [WEEK, { ...WEEK, from: '2026-12-20', to: '2026-12-26', result: null }] });
		return envelope({ items: [CHAT, { ...CHAT, chat: 'console' }], next_cursor: 'n' });
	});

describe('Visitor questions', { concurrency: false }, () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});
	afterEach(() => i18n.setLocale('en'));

	const open = (session: { user: unknown; owner: boolean }) =>
		load({ fetch, parent: async () => session, url: new URL('http://console.example/visitor-questions'), depends: () => {} } as never) as Promise<{ kept: unknown; message: string | null }>;

	test('only the owner gets it, and nothing is read for anybody else', async () => {
		const calls = api();
		await assert.rejects(open({ user: null, owner: false }), (err) => isRedirect(err));
		await assert.rejects(open({ user: USER, owner: false }), (err) => isHttpError(err, 404));
		assert.equal(calls.length, 0);
		assert.ok((await open({ user: USER, owner: true })).kept);
		assert.deepEqual(calls.map((call) => `${call.method} ${call.url.pathname}${call.url.search}`).sort(), ['GET /v1/visitor-chats/key', 'GET /v1/visitor-chats/summaries', 'POST /v1/visitor-chats/search']);
	});

	test('the words of a search go in the body, never in the address', async () => {
		const calls = api();
		const answer = await searchChats(fetch, { chat: 'ask', day: '2026-12-29', words: ' secret words ' }, 'n');
		assert.equal(calls[0].url.search, '');
		assert.deepEqual(JSON.parse(String(calls[0].body)), { chat: 'ask', day: '2026-12-29', words: 'secret words', cursor: 'n' });
		assert.deepEqual([answer.chats.length, answer.next], [1, 'n']); // a chat with a name we do not know is left out
	});

	test('the steps behind a passkey send its answer, and a chat that is gone counts as deleted', async () => {
		const calls = installFetch((call) => (call.method === 'POST' ? envelope({ key: 'dbvc_made-up', made_at: KEY.made_at }, 201) : new Response(null, { status: 204 })));
		assert.equal(await makeKey(CREDENTIAL), 'dbvc_made-up');
		await removeKey(CREDENTIAL);
		await deleteAll(CREDENTIAL);
		assert.deepEqual(calls.map((call) => `${call.method} ${call.url.pathname} ${String(call.body)}`), [
			'POST /v1/visitor-chats/key {"credential":{"id":"c"}}',
			'DELETE /v1/visitor-chats/key {"credential":{"id":"c"}}',
			'DELETE /v1/visitor-chats {"credential":{"id":"c"}}'
		]);
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		await deleteChat(CHAT.id);
		installFetch(() => envelope(null, 500, 'error', 'error'));
		await assert.rejects(deleteChat(CHAT.id));
	});

	test('an answer in another shape is refused, not guessed', async () => {
		installFetch(() => envelope('odd'));
		for (const read of [loadKey(fetch), loadSummaries(fetch), searchChats(fetch, { chat: '', day: '', words: '' })]) await assert.rejects(read);
	});

	const show = async () => render(Page as never, { props: { data: await open({ user: USER, owner: true }) } as never }).body;

	test('the page: the state, the summary with its numbered suggestions, and the chats', async () => {
		api();
		const body = await show();
		const words = text(body);
		assert.match(words, /Keeping chats On .*Since .*2 chats kept .* last one on/);
		assert.match(words, /Week 1 .*Website 42 chats 90 questions · 30 chats the week before Demo 1 chat 1 question · 0 chats the week before/);
		assert.match(words, /3 chats could not be kept\. Asked most What does it cost\? 14 chats Refused/);
		assert.match(words, /1\. Tell the assistant a fact from 14 chats Say what it costs\. 2\. Change a sentence on the website from 11 chats Now: Runs on your servers\. New: Runs on any Linux server\./);
		assert.doesNotMatch(words, /3\. |Not answered/);
		assert.match(words, /1 item was left out/);
		assert.match(words, /The summary of this week could not be made\./);
		assert.match(words, /And cats\? Refused: off topic/);
	});

	test('markup and links of a stranger stay text', async () => {
		api();
		const body = await show();
		assert.ok(body.includes('&lt;a href='));
		assert.doesNotMatch(body, /<[a-z](?:"[^"]*"|[^>"])*evil/);
	});

	test('with keeping off it says so and leads to the key on Server settings, in each language', async () => {
		installFetch((call) => envelope(call.url.pathname.endsWith('/key') ? { made_at: null, chats: 0, last_day: null } : { items: [], next_cursor: null }));
		assert.match(text(await show()), /Keeping chats Off No chat is kept\..*0 chats kept Key on Server settings .*No summary yet\..*No chat is kept right now\./);
		assert.doesNotMatch(text(await show()), /Delete all|Make a key|Remove key/);
		assert.match(await show(), /href="\/server-settings\/visitor-chats#visitor-key"/);
		await i18n.setLocale('zh-CN');
		assert.match(text(await show()), /访客问题.*保存对话.*服务器设置中的密钥.*每周总结/);
		await i18n.setLocale('zh-TW');
		assert.match(text(await show()), /訪客問題.*保存對話.*伺服器設定中的金鑰.*每週總結/);
	});
});
