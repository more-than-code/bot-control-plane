import assert from 'node:assert/strict';
import { test } from 'node:test';
import { aboutText, LINE_MS, waitingLine, WAITING_LINES } from '../src/lib/waiting.ts';
import { chatLinks, problemText, STARTERS, CHAT_MAX_LENGTH, toolText } from '../src/lib/chat.ts';
import { act, actionText, appStatus, clock, isUp, nextStep, readState, Refused, refusalText, type Action, type Seat } from '../src/lib/demo.ts';

const seat = (over: Partial<Seat> = {}): Seat => ({
	address: 'https://s01.demo.example.com', ends_at: '2026-01-01T00:10:00Z', seconds_left: 600, container: 'missing',
	action: null, lines: [], checked_at: null, ...over
});
const did = (action: Action['action'], state: Action['state'], version?: Action['version']): Action => ({ action, state, version });

test('the story leads from version 1 to the recovery', () => {
	assert.deepEqual(nextStep(seat(), false).suggest, { action: 'deploy', version: 'v1' });
	assert.deepEqual(nextStep(seat({ container: 'running', version: 'v1' }), false).suggest, { action: 'deploy', version: 'v2' });
	assert.deepEqual(nextStep(seat({ container: 'running', version: 'v2' }), false).suggest, { action: 'deploy', version: 'broken' });
	assert.equal(nextStep(seat({ container: 'running', version: 'v2' }), true).suggest, null);
	assert.deepEqual(nextStep(seat({ container: 'exited', version: 'v2' }), true).suggest, { action: 'restart' });
	assert.deepEqual(nextStep(seat({ container: 'exited', version: 'broken' }), false).suggest, { action: 'deploy', version: 'v1' });
});

test('the panel says that Deploybot put the good version back by itself', () => {
	const said = actionText(seat({ container: 'running', version: 'v2', action: did('deploy', 'rolled_back', 'broken') }));
	assert.equal(said?.text, 'The broken version failed its health check, so Deploybot put version 2 back by itself.');
	assert.equal(said?.tone, 'success');
});

test('every action has words while it runs, when it is done and when it fails', () => {
	for (const action of ['deploy', 'restart', 'rollback', 'stop', 'remove'] as const) {
		for (const state of ['waiting', 'running', 'done', 'failed'] as const) {
			const said = actionText(seat({ version: 'v1', action: did(action, state, action === 'deploy' ? 'v1' : undefined) }));
			assert.match(said?.text ?? '', /^[A-Z].*\.$/, `${action} ${state}`);
			assert.doesNotMatch(said?.text ?? '', /undefined/);
		}
	}
	assert.equal(actionText(seat()), null);
});

test('the status names what runs', () => {
	assert.equal(appStatus(seat()).text, 'Not deployed');
	assert.equal(appStatus(seat({ container: '' })).text, 'Checking');
	assert.equal(appStatus(seat({ container: 'running', health: 'up' })).text, 'Healthy');
	assert.equal(appStatus(seat({ container: 'running', health: 'checking' })).text, 'Running');
	assert.equal(appStatus(seat({ container: 'running', health: 'down' })).tone, 'error');
	assert.equal(appStatus(seat({ container: 'exited' })).text, 'Stopped');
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
	assert.equal(refusalText(new Refused('busy')), 'Deploybot is still working on your last action.');
	assert.match(refusalText(new Refused('something_new')), /did not work/);
});

test('the waiting room goes through every line and starts over', () => {
	const seen = WAITING_LINES.map((_, i) => waitingLine(3, i * LINE_MS));
	assert.equal(new Set(seen).size, WAITING_LINES.length);
	assert.equal(waitingLine(3, WAITING_LINES.length * LINE_MS), seen[0]);
	assert.equal(waitingLine(3, LINE_MS - 1), seen[0]);
});

test('the wait is rounded up to minutes', () => {
	assert.deepEqual([0, 60, 61, 599].map(aboutText), ['About a minute to go.', 'About a minute to go.', 'About 2 minutes to go.', 'About 10 minutes to go.']);
});

test('the refusals of the line have words of their own', () => {
	assert.match(refusalText(new Refused('line_full')), /full/);
	assert.match(refusalText(new Refused('no_place')), /Join the line again/);
});

test('the chat has a word for each of its tools and each refusal', () => {
	for (const tool of ['deploy', 'restart', 'rollback', 'stop', 'remove', 'status', 'logs']) assert.ok(toolText(tool), tool);
	assert.equal(toolText('constructor'), undefined);
	for (const code of ['chat_limit', 'chat_resting', 'chat_full', 'rate_limited', 'no_session']) assert.match(problemText({ kind: 'limit', code }) ?? '', /\.$/, code);
	assert.equal(problemText({ kind: 'failed' }), undefined);
	assert.ok(STARTERS.every((text) => text.length <= CHAT_MAX_LENGTH));
});

test('an answer may link to the site, the sign-up page and the visitor\'s own app only', () => {
	assert.deepEqual(chatLinks('https://s01.demo.example.com'), ['https://deploybot.dev', 'https://console.deploybot.dev/signup', 'https://s01.demo.example.com']);
});
