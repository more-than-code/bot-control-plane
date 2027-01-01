// A terminal that the person types in (api-v1 v1.155, docs/spec-ssh-terminal.md): who is offered one, the tab that has
// its key, and what every other tab sees. What goes over its connection is in terminal-connection.test.ts.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { afterEach, describe, test } from 'node:test';
import { render } from 'svelte/server';
import { signoutActions } from '../src/lib/actions/session.ts';
import { parseSessionPage, parseSshAccess, sessionWhy } from '../src/lib/ssh-access.ts';
import { forgetTab, switchAccount } from '../src/lib/switch-account.ts';
import { DRAW_PIECE, drawOn } from '../src/lib/terminal-connection.ts';
import { forgetTerminal, rememberTerminal, requestTerminal, terminalKey, terminalLengths } from '../src/lib/terminal-key.ts';
import SessionPage from '../src/routes/host-session/[id]/+page.svelte';
import SshAccessTab from '../src/routes/hosts/[id]/SshAccessTab.svelte';
import SshOpenNotice from '../src/routes/hosts/[id]/SshOpenNotice.svelte';
import { ORG, runClientAction, SHELL } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const AT = '2026-12-31T08:00:00Z';
const HOST = '22222222-3333-4444-8555-666666666666';
const SESSION = '77777777-7777-4777-8777-777777777777';
const APPROVE = 'https://approve.example.com';
const relay = { state: 'awake', last_seen_at: AT, url: 'https://console.cloud.google.com/compute/instances?project=demo-project' };
const session = {
	session_id: SESSION, kind: 'terminal', host_id: HOST, host_name: 'web-1', state: 'pending', failure: '', code: 'ABCD-EFGH', reason: 'Terminal', minutes: 30,
	created_at: AT, expires_at: AT, opened_at: null, ends_at: null, ended_at: null, end_reason: ''
};
const OPEN = { state: 'open', opened_at: AT, ends_at: AT };
const answer = {
	...session, commands: [], since: AT, now: AT, away_until: null, more: false, org_id: ORG.id, org_name: 'Home Lab', address: '203.0.113.7:22', blocked: '', relay, approve_at: APPROVE, projects: [], client: null
};
const access = {
	state: 'on', since: AT, address: '203.0.113.7:22', fingerprint: 'SHA256:abc', relay_address: '198.51.100.7', last_login_at: null, relay, problem: '', turn_on: null, removal: '',
	terminal: { allowed: true, blocked: '', minutes: 25 }, sessions: [], one_command: false, commands: []
};
const row = (over: object = {}) => ({ ...session, user_name: 'Ada', client_name: '', ...over });

const draw = (component: unknown, props: object) => {
	setPageUrl(`http://console.example/host-session/${SESSION}`);
	return render(component as never, { props: props as never }).body;
};
const page = (over: object = {}) => {
	const parsed = parseSessionPage({ ...answer, ...over });
	assert.ok(parsed);
	return draw(SessionPage, { data: { ...SHELL, view: 'ok', message: null, session: parsed } });
};
const tab = (over: object = {}) => draw(SshAccessTab, { ssh: parseSshAccess({ ...access, ...over }), hostId: HOST, hostName: 'web-1' });
const opener = (html: string) => /<button(?:(?!<button)[\s\S])*?Open terminal/.exec(html)?.[0] ?? '';
const disabled = (button: string) => /\sdisabled(?:[\s=>]|$)/.test(button.split('>')[0]);

const kept = new Map<string, string>();
const globals = globalThis as { sessionStorage?: unknown };
const real = Object.getOwnPropertyDescriptor(globalThis, 'sessionStorage');
const store = (value: unknown) => Object.defineProperty(globalThis, 'sessionStorage', { configurable: true, writable: true, value });
const withStorage = () => store({ get length() { return kept.size; }, key: (i: number) => [...kept.keys()][i] ?? null, getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) });

afterEach(() => {
	kept.clear();
	if (real) Object.defineProperty(globalThis, 'sessionStorage', real);
	else delete globals.sessionStorage;
});

describe('the way to a terminal, on the host’s SSH tab', () => {
	test('it offers one above the sessions, with the server’s own length', () => {
		const html = tab();
		assert.equal(disabled(opener(html)), false);
		assert.match(html, /25 minutes/);
		assert.ok(html.indexOf('Open terminal') < html.indexOf('No session yet'));
		assert.deepEqual([terminalLengths(25), terminalLengths(30)], [[15, 25, 30, 60, 120], [15, 30, 60, 120]]);
	});

	test('a relay that is not there or too old: the button waits and the tab says why', () => {
		const asleep = tab({ relay: { ...relay, state: 'asleep' }, terminal: { allowed: true, blocked: 'no relay', minutes: 25 } });
		assert.equal(disabled(opener(asleep)), true);
		assert.match(asleep, /href="https:\/\/console\.cloud\.google\.com\//);
		assert.doesNotMatch(asleep, /no relay/);
		const old = tab({ terminal: { allowed: true, blocked: 'it needs its new version', minutes: 25 } });
		assert.equal(disabled(opener(old)), true);
		assert.match(old, /it needs its new version/);
	});

	test('none where the host can’t have one, its access is off, or the API is older', () => {
		for (const over of [{ terminal: { allowed: false, blocked: '', minutes: 25 } }, { state: 'off' }, { state: 'not_set_up' }, { terminal: undefined }, { terminal: { allowed: true, blocked: '', minutes: 'x' } }]) assert.equal(opener(tab(over)), '', JSON.stringify(over));
	});

	test('the list names the person and no agent, and has no log of it', () => {
		const html = tab({ sessions: [row({ state: 'ended', opened_at: AT, ended_at: AT, end_reason: 'exit' })] });
		assert.match(html, /<bdi>Ada<\/bdi>/);
		assert.match(html, /The shell was closed/);
		assert.doesNotMatch(html, /AI agent of|an AI agent|Log of the session/);
	});

	test('while it is open, every tab of the host says whose it is, with End now', () => {
		const html = draw(SshOpenNotice, { ssh: parseSshAccess({ ...access, sessions: [row(OPEN)] }), hostName: 'web-1' });
		assert.match(html, /Ada has a terminal open on this host, as root[\s\S]*End now/);
		assert.doesNotMatch(html, /can run commands/);
	});

	test('its own tab has a way back to it, in the notice and in the list', () => {
		withStorage();
		rememberTerminal(SESSION, 'k');
		const back = new RegExp(`<a[^>]*href="/host-session/${SESSION}"`);
		const notice = (over: object = {}) => draw(SshOpenNotice, { ssh: parseSshAccess({ ...access, sessions: [row({ ...OPEN, ...over })] }), hostName: 'web-1' });
		assert.match(notice(), back);
		assert.match(notice(), /Back to the terminal/);
		assert.doesNotMatch(notice(), /Only the browser tab/);
		for (const over of [OPEN, { state: 'opening' }, {}]) assert.match(tab({ sessions: [row(over)] }), back, JSON.stringify(over));
		assert.doesNotMatch(tab({ sessions: [row({ state: 'ended', opened_at: AT, ended_at: AT, end_reason: 'exit' })] }), back);
		assert.doesNotMatch(notice({ kind: 'agent' }), /Back to the terminal|Only the browser tab/);
	});

	test('the list starts with the newest three, and one that is open always shows', () => {
		const ended = (n: number) => row({ session_id: `77777777-7777-4777-8777-77777777777${n}`, user_name: `P${n}`, state: 'ended', opened_at: AT, ended_at: AT, end_reason: 'exit' });
		const shows = (html: string) => [...html.matchAll(/<bdi>(P\d)<\/bdi>/g)].map((m) => m[1]);
		const five = [1, 2, 3, 4, 5].map(ended);
		assert.deepEqual(shows(tab({ sessions: five })), ['P1', 'P2', 'P3']);
		assert.match(tab({ sessions: five }), /Show 2 more/);
		assert.deepEqual(shows(tab({ sessions: [...five.slice(0, 4), { ...five[4], ...OPEN, ended_at: null, end_reason: '' }] })), ['P1', 'P2', 'P3', 'P5']);
		assert.doesNotMatch(tab({ sessions: five.slice(0, 3) }), /Show \d+ more|Show all/);
	});

	test('another tab has no way in, and the notice says why and what to do', () => {
		withStorage();
		rememberTerminal(HOST, 'k');
		const html = draw(SshOpenNotice, { ssh: parseSshAccess({ ...access, sessions: [row(OPEN)] }), hostName: 'web-1' });
		assert.match(html, /Only the browser tab that opened it can use it[\s\S]*End now/);
		assert.doesNotMatch(html + tab({ sessions: [row(OPEN)] }), /href="\/host-session\//);
	});
});

describe('the key stays in the tab that asked', () => {
	const answers = (asked: Array<[string, string | null]>, url: unknown) =>
		(async (path: string, init?: RequestInit) => {
			asked.push([`${init?.method} ${path} ${init?.body ?? ''}`, new Headers(init?.headers).get('x-session-key')]);
			const payload = path.endsWith('/terminals') ? { request_id: 'req-1', session_key: 'secret-key', minutes: 30, expires_at: AT } : path.endsWith('/page') ? answer : { terms: '{}', url };
			return Response.json({ code: 'ok', msg: '', payload });
		}) as unknown as typeof fetch;

	test('it asks, keeps the key for the session, and goes to the approval page only', async () => {
		withStorage();
		const asked: Array<[string, string | null]> = [];
		assert.equal(await requestTerminal(answers(asked, `${APPROVE}/#abc`), HOST, 30), `${APPROVE}/#abc`);
		assert.deepEqual(asked, [
			[`POST /v1/hosts/${HOST}/terminals {"minutes":30}`, null],
			['GET /v1/host-sessions/req-1/page ', null],
			['POST /v1/host-sessions/req-1/terms {}', 'secret-key']
		]);
		assert.equal(terminalKey(SESSION), 'secret-key');
		assert.equal(terminalKey(HOST), null);
		forgetTerminal();
		assert.equal(terminalKey(SESSION), null);
		assert.equal(await requestTerminal(answers([], 'https://evil.example/#abc'), HOST, 30), null);
	});

	test('asking for another does not lose the key of the one that is open', () => {
		withStorage();
		rememberTerminal(SESSION, 'open');
		rememberTerminal(HOST, 'next');
		assert.deepEqual([terminalKey(SESSION), terminalKey(HOST)], ['open', 'next']);
		forgetTerminal(HOST);
		assert.deepEqual([terminalKey(SESSION), terminalKey(HOST)], ['open', null]);
		for (let i = 0; i < 9; i++) rememberTerminal(`later-${i}`, 'k');
		assert.equal(terminalKey(SESSION), null);
		forgetTerminal();
		assert.equal(terminalKey('later-8'), null);
	});

	test('every way to sign out forgets them all', async () => {
		const ended = (async () => Response.json({ code: 'ok', msg: '', payload: null })) as typeof fetch;
		const before = globalThis.fetch;
		globalThis.fetch = ended;
		try {
			for (const signOut of [forgetTab, () => switchAccount(ended, new URL('http://console.example/host-session/x')), () => runClientAction(signoutActions, 'default', { url: 'http://console.example/signout' })]) {
				withStorage();
				rememberTerminal(SESSION, 'k');
				await signOut();
				assert.equal(terminalKey(SESSION), null);
			}
		} finally {
			globalThis.fetch = before;
		}
		// Signing out everywhere leaves from the page itself.
		assert.match(readFileSync(new URL('../src/routes/account/passkeys/+page.svelte', import.meta.url), 'utf8'), /signout-all[\s\S]{0,200}if \(result\.ok\) \{\s*forgetTab\(\);/);
	});

	test('a browser that keeps nothing gets none', async () => {
		store({ getItem: () => null, setItem: () => { throw new Error('blocked'); }, removeItem: () => {} });
		assert.equal(rememberTerminal(SESSION, 'k'), false);
		const asked: Array<[string, string | null]> = [];
		assert.equal(await requestTerminal(answers(asked, `${APPROVE}/#abc`), HOST, 30), null);
		assert.equal(asked.length, 2);
	});
});

describe('the terminal’s page', () => {
	test('in the tab with the key it can go to the approval page again; it names no agent', () => {
		withStorage();
		rememberTerminal(SESSION, 'k');
		const html = page();
		assert.match(html, /Terminal on web-1[\s\S]*Review and approve[\s\S]*Decline/);
		assert.doesNotMatch(html, /AI agent|another browser tab|ABCD-EFGH/);
	});

	test('another tab can decline or end it, and never use it', () => {
		withStorage();
		rememberTerminal(HOST, 'k');
		const waiting = page();
		assert.match(waiting, /asked for in another browser tab[\s\S]*Decline/);
		assert.doesNotMatch(waiting, /Review and approve/);
		const open = page({ ...OPEN, away_until: AT });
		assert.match(open, /opened in another browser tab[\s\S]*Nobody is at its page now[\s\S]*End now/);
		assert.doesNotMatch(open, /data-terminal-page|data-slot="live-output"/);
	});

	test('open in its own tab it is the terminal, with the time left and End now', () => {
		withStorage();
		rememberTerminal(SESSION, 'k');
		const html = page(OPEN);
		assert.match(html, /data-terminal-page[\s\S]*root on web-1[\s\S]*End now[\s\S]*data-slot="terminal"/);
		assert.match(html, /Don't type passwords of other systems here/);
	});

	test('each way it can end is told', () => {
		const why = (end_reason: string) => sessionWhy({ state: 'ended', failure: '', end_reason });
		assert.deepEqual(['exit', 'away', 'signout'].map(why).filter((text) => text === ''), []);
		assert.match(sessionWhy({ state: 'failed', failure: 'no_terminal', end_reason: '' }), /bash/);
	});

	test('a session of a kind this console does not know is not shown as an agent’s', () => {
		assert.equal(parseSessionPage({ ...answer, kind: 'robot' }), null);
		assert.equal(parseSessionPage({ ...answer, kind: undefined })?.kind, 'agent');
	});
});

test('the kit draws in order, and old output is marked as old', () => {
	const drew: string[] = [];
	const { screen, drawn } = drawOn({ reset: () => drew.push('reset'), write: (bytes, { old }) => drew.push(`${bytes.length} ${old}`) });
	screen.reset();
	screen.replaying(true);
	screen.write(new Uint8Array(1), () => drew.push('first'));
	screen.replaying(false);
	screen.write(new Uint8Array(2), () => drew.push('second'));
	drawn();
	drawn();
	drawn();
	assert.deepEqual(drew, ['reset', '1 true', '2 false', 'first', 'second']);
});

test('much output is drawn in small pieces, and counts as drawn after the last one', () => {
	const sizes: number[] = [];
	let done = 0;
	const { screen, drawn } = drawOn({ reset: () => {}, write: (bytes) => sizes.push(bytes.length) });
	screen.write(new Uint8Array(2 * DRAW_PIECE + 5), () => done++);
	assert.deepEqual(sizes, [DRAW_PIECE, DRAW_PIECE, 5]);
	drawn();
	drawn();
	assert.equal(done, 0);
	drawn();
	assert.equal(done, 1);
});
