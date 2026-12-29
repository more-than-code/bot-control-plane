import assert from 'node:assert/strict';
import { test } from 'node:test';
import { askFetch, askLink, ASK_PATH, askStopPath, problemKey, START_PATH } from '../src/lib/ask/ask.ts';
import en from '../src/lib/ask/en.ts';
import zhCN from '../src/lib/ask/zh-CN.ts';
import zhTW from '../src/lib/ask/zh-TW.ts';
import { CHAT_MAX_LENGTH } from '../src/lib/chat.ts';

/** A server that answers from a list, and what it was asked. */
function server(...answers: [number, unknown][]) {
	const asked: { path: string; body: unknown }[] = [];
	const send = (async (path: string, init?: RequestInit) => {
		asked.push({ path, body: init?.body ? JSON.parse(String(init.body)) : null });
		const [status, body] = answers.shift() ?? [200, {}];
		return Response.json(body, { status });
	}) as typeof fetch;
	return { send, asked, paths: () => asked.map((a) => a.path) };
}
const none = () => ({});
const question = { method: 'POST', body: '{"text":"Hi"}' };

test('the first question waits for the human check, the next ones do not', async () => {
	const s = server();
	let checks = 0;
	const send = askFetch(s.send, async () => `token-${++checks}`, none);
	await send(ASK_PATH, question);
	await send(ASK_PATH, question);
	assert.deepEqual(s.paths(), [START_PATH, ASK_PATH, ASK_PATH]);
	assert.deepEqual(s.asked[0].body, { turnstile: 'token-1' });
	assert.equal(checks, 1);
});

test('a page that comes back while the first answer is being written asks for no new check', async () => {
	const s = server([200, { messages: [], running: { turn_id: 'x', text: 'Hi' } }]);
	const send = askFetch(s.send, () => assert.fail('a second check'), none);
	await send(`${ASK_PATH}/conversation`);
	await send(ASK_PATH, question);
	assert.deepEqual(s.paths(), [`${ASK_PATH}/conversation`, ASK_PATH]);
});

test('no question goes out when the check did not pass or did not load', async () => {
	const s = server([403, { error: 'check_failed' }], [429, { error: 'rate_limited' }]);
	const send = askFetch(s.send, async () => 'token', none);
	assert.deepEqual(await (await send(ASK_PATH, question)).json(), { error: 'check_failed' });
	assert.equal((await send(ASK_PATH, question)).status, 429);
	assert.deepEqual(s.paths(), [START_PATH, START_PATH]);

	const blocked = server();
	const refused = await askFetch(blocked.send, () => Promise.reject(new Error('blocked')), none)(ASK_PATH, question);
	assert.deepEqual(await refused.json(), { error: 'check_missing' });
	assert.deepEqual(blocked.paths(), []);
});

test('Stop during the check ends the question', async () => {
	const s = server();
	const stop = new AbortController();
	const send = askFetch(s.send, () => {
		stop.abort();
		return Promise.reject(new Error('stopped'));
	}, none);
	await assert.rejects(() => send(ASK_PATH, { ...question, signal: stop.signal }) as Promise<Response>);
	await send(askStopPath('x'), { method: 'POST' });
	assert.deepEqual(s.paths(), [askStopPath('x')]);
});

test('a conversation that has ended starts again with a new check', async () => {
	const s = server([200, {}], [401, { error: 'no_session' }]);
	let checks = 0;
	const send = askFetch(s.send, async () => `token-${++checks}`, none);
	assert.equal((await send(ASK_PATH, question)).status, 401);
	assert.equal((await send(ASK_PATH, question)).status, 200);
	assert.equal(checks, 2);
});

test('a conversation read back goes on without a new check, an empty one does not', async () => {
	for (const [messages, paths] of [
		[[{ id: '1', role: 'user', parts: [] }], [ASK_PATH]],
		[[], [START_PATH, ASK_PATH]]
	] as const) {
		const s = server([200, { messages, keep: 'off' }]);
		const send = askFetch(s.send, async () => 'token', none);
		const read = await send(`${ASK_PATH}/conversation`);
		assert.deepEqual(await read.json(), { messages, keep: 'off' });
		await send(ASK_PATH, question);
		assert.deepEqual(s.paths().slice(1), paths);
	}
});

test('the start says what the page showed and what the visitor chose about keeping', async () => {
	const s = server();
	let keep = true;
	const send = askFetch(s.send, async () => 'token', () => ({ keep, language: 'en' }));
	keep = false;
	await send(ASK_PATH, question);
	assert.deepEqual(s.asked[0], { path: START_PATH, body: { turnstile: 'token', keep: false, language: 'en' } });
});

test('an answer links only to our own pages, and never into the frame', () => {
	const here = 'https://demo.deploybot.dev/ask?lang=zh-CN';
	for (const ok of ['https://deploybot.dev/docs', 'https://console.deploybot.dev/signup', 'https://demo.deploybot.dev', 'mailto:support@deploybot.dev'])
		assert.equal(askLink(ok, here), 'external', ok);
	for (const no of [
		'https://evil.example.com', 'http://deploybot.dev', 'https://deploybot.dev.evil.example', 'https://demo.deploybot.dev/demo/connect',
		'https://s01.demo.deploybot.dev', '/ask', 'docs', 'mailto:other@example.com', 'mailto:support@deploybot.dev?bcc=x@example.com', 'javascript:alert(1)', 'https://'
	])
		assert.equal(askLink(no, here), 'text', no);
});

test('every refusal has words, in three languages', () => {
	assert.equal(problemKey('something_new'), undefined);
	assert.equal(problemKey(undefined), undefined);
	const problems = Object.keys(en).filter((key) => key.startsWith('problem_'));
	for (const key of problems) assert.equal(problemKey(key.slice('problem_'.length)), key);
	for (const table of [en, zhCN, zhTW] as Record<string, string>[]) {
		assert.deepEqual(Object.keys(table), Object.keys(en));
		for (const [key, text] of Object.entries(table)) {
			assert.ok(text.trim(), key);
			if (key.startsWith('starter_')) assert.ok(text.length <= CHAT_MAX_LENGTH);
		}
	}
	for (const table of [zhCN, zhTW]) assert.ok(Object.values(table).every((text) => /\p{Script=Han}/u.test(text)));
});
