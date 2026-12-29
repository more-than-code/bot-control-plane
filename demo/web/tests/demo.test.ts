import assert from 'node:assert/strict';
import { test } from 'node:test';
import { aboutMinutes, LINE_MS, waitingLine, WAITING_LINES } from '../src/lib/waiting.ts';
import { chatLinks, problemKey, toolKey } from '../src/lib/chat.ts';
import { act, actionText, appStatus, clock, endedOf, isUp, nextStep, readState, Refused, refusalKey, type Action, type Seat } from '../src/lib/demo.ts';
import en from '../src/lib/i18n/en.ts';
import zhCN from '../src/lib/i18n/zh-CN.ts';
import zhTW from '../src/lib/i18n/zh-TW.ts';
import type { Translate } from '../src/lib/i18n.ts';

/** `t()` in one language: node can't load the kit's own, which holds Svelte state. */
const say = (table: Record<string, string>): Translate => (key, values = {}) =>
	table[key].replace(/\{(\w+)\}/g, (_, name) => String(values[name]));
const t = say(en);

const seat = (over: Partial<Seat> = {}): Seat => ({
	address: 'https://s01.demo.example.com', ends_at: '2026-01-01T00:10:00Z', seconds_left: 600, container: 'missing',
	action: null, lines: [], checked_at: null, ...over
});
const did = (action: Action['action'], state: Action['state'], version?: Action['version']): Action => ({ action, state, version });

test('the console says how the visit ended, in one of two words', () => {
	const of = (query: string) => endedOf(new URLSearchParams(query));
	assert.deepEqual(['ended=time', 'ended=early', 'lang=en&ended=early', 'ended=1', 'ended=', ''].map(of), ['time', 'early', 'early', null, null, null]);
});

test('the story leads from version 1 to the recovery', () => {
	assert.deepEqual(nextStep(seat(), false).suggest, { action: 'deploy', version: 'v1' });
	assert.deepEqual(nextStep(seat({ container: 'running', version: 'v1' }), false).suggest, { action: 'deploy', version: 'v2' });
	assert.deepEqual(nextStep(seat({ container: 'running', version: 'v2' }), false).suggest, { action: 'deploy', version: 'broken' });
	assert.equal(nextStep(seat({ container: 'running', version: 'v2' }), true).suggest, null);
	assert.deepEqual(nextStep(seat({ container: 'exited', version: 'v2' }), true).suggest, { action: 'restart' });
	assert.deepEqual(nextStep(seat({ container: 'exited', version: 'broken' }), false).suggest, { action: 'deploy', version: 'v1' });
});

test('the panel says that Deploybot put the good version back by itself', () => {
	const said = actionText(seat({ container: 'running', version: 'v2', action: did('deploy', 'rolled_back', 'broken') }), t);
	assert.equal(said?.text, 'The broken version failed its health check, so Deploybot put version 2 back by itself.');
	assert.equal(said?.tone, 'success');
});

test('every action has words while it runs, when it is done and when it fails', () => {
	for (const action of ['deploy', 'restart', 'rollback', 'stop', 'remove'] as const) {
		for (const state of ['waiting', 'running', 'done', 'failed'] as const) {
			const now = seat({ version: 'v1', action: did(action, state, action === 'deploy' ? 'v1' : undefined) });
			assert.match(actionText(now, t)?.text ?? '', /^[A-Z].*\.$/, `${action} ${state}`);
			for (const table of [en, zhCN, zhTW]) assert.doesNotMatch(actionText(now, say(table))?.text ?? 'undefined', /undefined|[{}]/);
		}
	}
	assert.equal(actionText(seat(), t), null);
});

test('the status names what runs', () => {
	assert.equal(appStatus(seat()).key, 'status_not_deployed');
	assert.equal(appStatus(seat({ container: '' })).key, 'status_checking');
	assert.equal(appStatus(seat({ container: 'running', health: 'up' })).key, 'status_healthy');
	assert.equal(appStatus(seat({ container: 'running', health: 'checking' })).key, 'status_running');
	assert.equal(appStatus(seat({ container: 'running', health: 'down' })).tone, 'error');
	assert.equal(appStatus(seat({ container: 'exited' })).key, 'status_stopped');
	assert.equal(isUp(seat({ container: 'running', version: 'v1' })), true);
	assert.equal(isUp(seat({ container: 'exited', version: 'v1' })), false);
	assert.equal(isUp(seat({ container: 'running', version: 'broken' })), false);
});

test('the clock counts down and stops at zero', () => {
	assert.deepEqual([600, 65.2, 9, 0, -5].map(clock), ['10:00', '1:06', '0:09', '0:00', '0:00']);
});

test('requests carry the write header, and a refusal keeps the server code', async (t) => {
	const calls: Array<{ path: string; init?: RequestInit }> = [];
	let reply = new Response('{"error":"busy"}', { status: 409 });
	t.mock.method(globalThis, 'fetch', async (path: string, init?: RequestInit) => {
		calls.push({ path, init });
		return reply;
	});
	await assert.rejects(act('deploy', 'v2'), (error) => error instanceof Refused && error.code === 'busy');
	assert.equal(calls[0].path, '/demo/action');
	assert.equal(new Headers(calls[0].init?.headers).get('X-Deploybot-Demo'), '1');
	assert.equal(calls[0].init?.body, '{"action":"deploy","version":"v2"}');
	reply = new Response('<html>', { status: 502 });
	await assert.rejects(readState(), (error) => error instanceof Refused && error.code === 'offline');
	assert.equal(refusalKey(new Refused('busy')), 'refused_busy');
	assert.equal(refusalKey(new Refused('something_new')), 'refused_other');
});

test('the waiting room goes through every line and starts over', () => {
	const seen = WAITING_LINES.map((_, i) => waitingLine(3, i * LINE_MS));
	assert.equal(new Set(seen).size, WAITING_LINES.length);
	assert.equal(waitingLine(3, WAITING_LINES.length * LINE_MS), seen[0]);
	assert.equal(waitingLine(3, LINE_MS - 1), seen[0]);
});

test('the wait is rounded up to minutes', () => {
	assert.deepEqual([0, 60, 61, 599].map(aboutMinutes), [1, 1, 2, 10]);
});

test('every refusal with words of its own is known by its code', () => {
	const own = Object.keys(en).filter((key) => key.startsWith('refused_') && key !== 'refused_other');
	for (const key of own) assert.equal(refusalKey(new Refused(key.slice('refused_'.length))), key);
});

test('the chat has a word for each of its tools and each refusal', () => {
	for (const tool of ['deploy', 'restart', 'rollback', 'stop', 'remove', 'status', 'logs']) assert.equal(toolKey(tool), `chat_tool_${tool}`);
	assert.equal(toolKey('constructor'), undefined);
	for (const code of ['chat_limit', 'chat_resting', 'chat_full', 'rate_limited', 'no_session']) assert.equal(problemKey({ kind: 'limit', code }), `chat_problem_${code}`);
	assert.equal(problemKey({ kind: 'failed' }), undefined);
});

test('an answer may link to the site, the sign-up page and the visitor\'s own app only', () => {
	assert.deepEqual(chatLinks('https://s01.demo.example.com'), ['https://deploybot.dev', 'https://console.deploybot.dev/signup', 'https://s01.demo.example.com']);
});
