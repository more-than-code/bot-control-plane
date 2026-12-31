// Protected projects in the console (api-v1 v1.103, docs/spec-protected-projects.md): the passkey question any page may
// raise, the Protection section, the open unlock on a project's page, the unlock page and the bell. The passkeys page and
// Sign-in methods have their own test files.
import assert from 'node:assert/strict';
import { after, afterEach, beforeEach, describe, test } from 'node:test';
import { isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import type { Changer, Notification, Project } from '../src/lib/api-types.ts';
import { apiCall, ApiError } from '../src/lib/api.ts';
import { bellIcon, bellRows } from '../src/lib/bell-rows.ts';
import { headerNav } from '../src/lib/header-nav.ts';
import { i18n } from '../src/lib/i18n.ts';
import { parseNotification } from '../src/lib/notification-shape.ts';
import { confirmStep, explainStepUp, provideGate, stepUp } from '../src/lib/passkey-gate.ts';
import { PasskeyPrompt } from '../src/lib/passkey-step.svelte.ts';
import { prepareAssertion, preparePrompt } from '../src/lib/passkey.ts';
import { changerRole, parseRevokes, revokeLines } from '../src/lib/protection.ts';
import { parseChangers, parseProject } from '../src/lib/shape.ts';
import { load } from '../src/lib/unlock-page.ts';
import { parseUnlockRequest, unlockTitle } from '../src/lib/unlock-request.ts';
import ProtectionCard from '../src/routes/projects/[id]/ProtectionCard.svelte';
import UnlockLine from '../src/routes/projects/[id]/UnlockLine.svelte';
import UnlockPage from '../src/routes/unlock/[id]/+page.svelte';
import { envelope, fakeEvent, inFull, installFetch, PROJECT, SHELL, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const ID = 'UnLoCkReQuEsT1234567890-_abcdefghijklmnopqr';
const KEY = '0f8f1c2e-6a7b-4c3d-9e1f-2a3b4c5d6e7f';
const LATER = '2099-01-01T10:42:00Z';
const savedFetch = globalThis.fetch;
const saved = (['navigator', 'window'] as const).map((name) => [name, Object.getOwnPropertyDescriptor(globalThis, name)] as const);

const text = (body: string) => body.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^">])+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
const refused = () => envelope(null, 403, 'step_up_required', 'confirm with your passkey');
const credential = {
	id: 'AQID',
	rawId: new Uint8Array([1, 2, 3]).buffer,
	type: 'public-key',
	response: { clientDataJSON: new Uint8Array([4]).buffer, authenticatorData: new Uint8Array([5]).buffer, signature: new Uint8Array([6]).buffer }
};
const passkeys = (count: number) => ({
	passkeys: Array.from({ length: count }, (_, i) => ({ id: KEY.replace(/^0/, String(i)), name: `Key ${i}`, created_at: '2026-12-01T00:00:00Z', last_used_at: null })),
	events: [],
	checked_until: LATER,
	can_add: 'check',
	removal: null
});

/** A browser with passkeys whose prompt answers with `get`. */
function browser(get: () => Promise<unknown> = async () => credential) {
	Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { credentials: { get } } });
	Object.defineProperty(globalThis, 'window', { configurable: true, value: { isSecureContext: true, PublicKeyCredential: function () {} } });
}

after(() => {
	globalThis.fetch = savedFetch;
	for (const [name, was] of saved) {
		if (was) Object.defineProperty(globalThis, name, was);
		else delete (globalThis as Record<string, unknown>)[name];
	}
});
afterEach(async () => {
	delete (globalThis as { window?: unknown }).window;
	await i18n.setLocale('en');
});

describe('the passkey question, in one place for every call', { concurrency: false }, () => {
	let asked = 0;
	let answer = true;
	let causes: Array<string | null> = [];
	let leave = () => {};
	beforeEach(() => {
		asked = 0;
		answer = true;
		causes = [];
		leave = provideGate({
			check: async (cause) => {
				asked += 1;
				causes.push(cause);
				await new Promise((done) => setTimeout(done, 5));
				return answer;
			},
			step: async () => null
		});
	});
	afterEach(() => leave());

	/** Refuses each path once, as the API does until the check is made. */
	const once = () => {
		const seen = new Set<string>();
		return installFetch((call) => (seen.has(call.url.pathname) ? envelope({ ok: 1 }) : (seen.add(call.url.pathname), refused())));
	};

	test('a refused call asks once, then runs again with the same body', async () => {
		const calls = once();
		assert.deepEqual(await apiCall(fetch, '/v1/projects/x/services', { method: 'POST', body: { name: 'a' } }), { ok: 1 });
		assert.equal(asked, 1);
		assert.deepEqual(calls.map((call) => [call.method, call.body]), [['POST', '{"name":"a"}'], ['POST', '{"name":"a"}']]);
	});

	test('calls refused together share one question', async () => {
		once();
		await Promise.all(['/v1/a', '/v1/b', '/v1/c'].map((path) => apiCall(fetch, path, { method: 'POST', body: {} })));
		assert.equal(asked, 1);
	});

	test('a no, or a second refusal, is the refusal itself', async () => {
		answer = false;
		let calls = installFetch(refused);
		const same = (err: unknown) => err instanceof ApiError && err.code === 'step_up_required';
		await assert.rejects(apiCall(fetch, '/v1/a', { method: 'POST' }), same);
		assert.equal(calls.length, 1);
		answer = true;
		calls = installFetch(refused);
		await assert.rejects(apiCall(fetch, '/v1/a', { method: 'POST' }), same);
		assert.equal(calls.length, 2);
	});

	test('the question names the cause a page gave, and only while that page is open', async () => {
		once();
		const first = explainStepUp('Host “a” runs the protected project “X”.');
		await apiCall(fetch, '/v1/a', { method: 'POST' });
		const second = explainStepUp('Another cause.');
		first();
		await apiCall(fetch, '/v1/b', { method: 'POST' });
		second();
		await apiCall(fetch, '/v1/c', { method: 'POST' });
		assert.deepEqual(causes, ['Host “a” runs the protected project “X”.', 'Another cause.', null]);
	});

	test('steps with their own prompt are never asked for twice', async () => {
		installFetch(refused);
		await assert.rejects(apiCall(fetch, '/v1/me/passkeys/x', { method: 'DELETE', body: {} }));
		await assert.rejects(apiCall(fetch, '/v1/projects/x/env-sets/y/reveal', { method: 'POST', body: {} }));
		await assert.rejects(apiCall(fetch, '/v1/projects/x/protection', { method: 'PUT', body: { protected: false, credential: {} } }));
		assert.equal(asked, 0);
	});

	test('Lock now and removing a passkey answer 204, which is not an error', async () => {
		installFetch(() => new Response(null, { status: 204 }));
		assert.equal(await apiCall(fetch, '/v1/projects/x/unlock', { method: 'DELETE' }), null);
	});

	test('before the layout is on the page there is nobody to ask', async () => {
		leave();
		assert.equal(await stepUp(), false);
		assert.equal(await confirmStep({ title: '', message: '', confirmLabel: '', prepare: () => assert.fail('asked') }), null);
	});
});

describe('a step that asks for the passkey each time', { concurrency: false }, () => {
	const api = (count: number) => installFetch((call) => envelope(call.url.pathname === '/v1/me/passkeys' ? passkeys(count) : { options: { challenge: 'AQID' } }));

	test('an earlier check does not count, and the answer goes with the step', async () => {
		browser();
		const calls = api(1);
		const prompt = new PasskeyPrompt(() => preparePrompt('remove_passkey', KEY));
		await prompt.start();
		assert.deepEqual([prompt.need, prompt.ready, prompt.passkeys], ['check', true, 1]);
		assert.equal((await prompt.ask())?.id, 'AQID');
		assert.deepEqual(calls.filter((call) => call.method === 'POST').map((call) => [call.url.pathname, call.body]), [
			['/v1/me/passkey-prompt', JSON.stringify({ action: 'remove_passkey', target: KEY })]
		]);
	});

	test('a closed browser prompt says so and gets a new challenge; without a passkey one is added first', async () => {
		browser(async () => Promise.reject(new DOMException('no', 'NotAllowedError')));
		const calls = api(1);
		const prompt = new PasskeyPrompt(() => prepareAssertion('/v1/x/challenge'));
		await prompt.start();
		assert.equal(await prompt.ask(), null);
		assert.match(prompt.error, /closed or timed out/);
		await new Promise((done) => setTimeout(done, 5));
		assert.equal(calls.filter((call) => call.url.pathname === '/v1/x/challenge').length, 2);
		api(0);
		const first = new PasskeyPrompt(() => assert.fail('no challenge without a passkey'));
		await first.start();
		assert.deepEqual([first.need, first.ready], ['add', false]);
	});
});

describe('Protection in Settings', () => {
	const person = (n: number, over: Partial<Changer> = {}): Changer => ({ user_id: KEY.replace(/^0/, String(n)), email: `p${n}@example.com`, name: `P${n}`, role: 'owner', org: false, has_passkey: true, ...over });
	const project = (over: Partial<Project> = {}) => ({ ...PROJECT, ...over });
	const card = (props: object) => render(ProtectionCard, { props: { project: project(), canProtect: true, changers: [], ...props } }).body;

	test('off and on, for an owner: the switch and who can change the project, marking those without a passkey', () => {
		const off = card({ changers: [person(1), person(2, { role: 'admin', org: true, has_passkey: false })] });
		assert.match(off, /role="switch"[^>]*aria-checked="false"|aria-checked="false"[^>]*role="switch"/);
		assert.match(text(off), /Who can change this project p1@example\.com owner p2@example\.com admin of the organization No passkey Ask anyone without a passkey/);
		const on = card({ project: project({ protected: true }), changers: [person(1)] });
		assert.match(on, /aria-checked="true"/);
		assert.doesNotMatch(text(on), /No passkey|Ask anyone/);
	});

	test('an admin sees the state, not the switch working, nor the list', () => {
		const body = card({ canProtect: false, project: project({ protected: true }), changers: null });
		assert.match(body, /<button(?=[^>]*role="switch")(?=[^>]*\sdisabled)/);
		assert.match(text(body), /Only the owner of the project or of its organization/);
		assert.doesNotMatch(text(body), /Who can change/);
		assert.match(text(card({ changers: null })), /The list of people could not be loaded/);
	});

	test('what turning it on cancels: only what there is, and nothing guessed', () => {
		assert.deepEqual(revokeLines(parseRevokes({ options: {}, revokes: { invites: 2, join_tokens: 1, confirmations: 0 } })!), ['2 open invite links', '1 join token for a new host']);
		assert.deepEqual(revokeLines(parseRevokes({ revokes: { invites: 'x' } })!), []);
		assert.equal(parseRevokes({ options: {} }), null);
	});

	test('the list holds members who can change it and organization owners and admins, each once', () => {
		const member = (n: number, over: object) => ({ user_id: person(n).user_id, email: `p${n}@example.com`, name: '', role: 'admin', created_at: LATER, added_at: LATER, has_passkey: true, can_change: true, ...over });
		const list = parseChangers({
			items: [member(1, {}), member(2, { role: 'viewer', can_change: false }), member(3, { has_passkey: false })],
			next_cursor: null,
			org_admins: [
				{ user_id: person(1).user_id, email: 'p1@example.com', name: '', org_role: 'owner', has_passkey: true },
				{ user_id: person(2).user_id, email: 'p2@example.com', name: '', org_role: 'owner', has_passkey: false }
			]
		});
		assert.deepEqual(list?.map((row) => [row.email, changerRole(row), row.has_passkey]), [
			['p1@example.com', 'admin', true],
			['p3@example.com', 'admin', false],
			['p2@example.com', 'owner of the organization', false]
		]);
		assert.equal(parseChangers({ items: [], next_cursor: null }), null, 'an answer without org_admins is not a full list');
	});

	test('in both Chinese scripts', async () => {
		await i18n.setLocale('zh-CN');
		assert.match(text(card({})), /保护/);
		await i18n.setLocale('zh-TW');
		assert.match(text(card({})), /保護/);
	});
});

describe('on the project page and in the header', () => {
	const line = (unlock: Project['unlock'], canLock = true) => text(render(UnlockLine, { props: { project: { ...PROJECT, protected: true, unlock }, canLock } }).body);

	test('an open unlock names the app and the time, with Lock now for those who may', () => {
		assert.match(line({ until: LATER, client_name: 'Claude' }), /^Claude can change this project until .+\. Lock now$/);
		assert.match(line({ until: LATER, client_name: '' }), /^An AI agent can change/);
		assert.doesNotMatch(line({ until: LATER, client_name: 'Claude' }, false), /Lock now/);
		assert.equal(line({ until: '2026-01-01T00:00:00Z', client_name: 'Claude' }), '');
		assert.equal(line(null), '');
	});

	test('the project parses both, and the project menu marks it', () => {
		const parsed = parseProject({ ...PROJECT, protected: true, unlock: { until: LATER, client_name: 'Claude' } });
		assert.deepEqual([parsed?.protected, parsed?.unlock], [true, { until: LATER, client_name: 'Claude' }]);
		const older = parseProject({ ...PROJECT });
		assert.deepEqual([older?.protected, older?.unlock], [false, null]);
		const nav = headerNav({ path: `/projects/${PROJECT.id}`, orgs: SHELL.orgs, projects: [{ id: PROJECT.id, name: 'Lab', org_id: SHELL.orgs[0]?.id ?? null, org_name: null, protected: true }] });
		assert.deepEqual(nav.projects.map((row) => row.protected), [true]);
	});
});

describe('the unlock page', { concurrency: false }, () => {
	const page = (over: object = {}, client: object = {}) => ({
		request_id: ID, project_id: PROJECT.id, state: 'pending', code: 'AB2C-DE3F', reason: 'Release v0.2.64', created_at: '2026-12-26T10:00:00Z', expires_at: LATER, until: null, ended_at: null,
		project_name: 'Deploybot', org_name: 'Home Lab', protected: true, can_approve: true, minutes: 30, ...over,
		client: { name: 'Claude', connected_at: '2026-11-01T00:00:00Z', last_used_at: null, new: false, ...client }
	});
	const unlockEvent = (id = ID, user = true) =>
		fakeEvent({ url: `http://console.example/unlock/${id}`, session: user ? TOKEN : undefined, user: user ? USER : null, params: { id } }).event as never;
	const html = (data: object) => {
		setPageUrl(`http://console.example/unlock/${ID}`);
		return render(UnlockPage as never, { props: { data: { ...SHELL, message: null, ...data } } as never }).body;
	};
	const shown = async (over: object = {}, client: object = {}) => {
		installFetch(() => envelope(page(over, client)));
		const loaded = await load(unlockEvent());
		return inFull(() => html(loaded));
	};

	test('the page data fails closed on anything unexpected', () => {
		assert.ok(parseUnlockRequest(page()));
		assert.equal(parseUnlockRequest({ ...page(), state: 'withdrawn' })?.state, 'withdrawn');
		for (const over of [{ state: 'open' }, { project_id: 'x' }, { code: 'ab2c-de3f' }, { reason: null }, { expires_at: 'soon' }, { minutes: 0 }, { client: null }, { can_approve: 'yes' }])
			assert.equal(parseUnlockRequest({ ...page(), ...over }), null, JSON.stringify(over));
	});

	test('a pending request shows the code, the app and its reason as plain text, and both buttons', async () => {
		const body = await shown({ reason: '<a href="https://evil.test">x</a>' });
		const said = text(body);
		assert.match(said, /^Let an AI agent change “Deploybot” for 30 minutes /);
		assert.match(said, /Code AB2C-DE3F Approve only if the chat with your AI agent shows the same code\. .*Unlock for/);
		assert.match(said, /Medium · Unlock of a project .*“Claude” can change “Deploybot” .*App Claude Connected .*What the agent says it is for .*Unlock for 30 minutes Decline/);
		assert.equal(body.includes('<a href="https://evil.test"'), false);
		// Nothing can be approved before the passkey prompt is prepared.
		assert.match(body, /<button(?=[^>]*\sdisabled)[^>]*>(?:<!--.*?-->)*Unlock for 30 minutes/);
		assert.doesNotMatch(said, /less than a day ago/);
		assert.match(text(await shown({}, { new: true })), /connected less than a day ago/);
	});

	test('someone who lost the right may only decline, and a project no longer protected needs no approval', async () => {
		const lost = text(await shown({ can_approve: false }));
		assert.match(lost, /You cannot change this project any more/);
		assert.doesNotMatch(lost, /Unlock for/);
		const open = text(await shown({ protected: false, can_approve: false }));
		assert.match(open, /not protected any more/);
		assert.doesNotMatch(open, /Unlock for/);
	});

	test('approved, ended, expired and declined say so, and offer no button', async () => {
		const cases: Array<[object, RegExp]> = [
			[{ state: 'approved', until: LATER }, /Approved\. The app can change the project until .+\. You can close this tab\. .*Now possible .*Open the project/],
			[{ state: 'ended', until: LATER }, /This approval has ended\. The project is locked again\. Open the project/],
			[{ state: 'expired' }, /expired/],
			[{ state: 'declined' }, /Declined\. The project stays locked/]
		];
		for (const [over, says] of cases) {
			const said = text(await shown(over));
			assert.match(said, says);
			assert.doesNotMatch(said, /AB2C|Unlock for|Decline /);
		}
	});

	test('another person, a bad link and a signed-out browser', async () => {
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		const missing = await load(unlockEvent());
		assert.equal(missing.view, 'missing');
		assert.match(text(html(missing)), /This request was not found/);
		const none = installFetch(() => assert.fail('no call'));
		assert.equal((await load(unlockEvent('short'))).view, 'invalid');
		assert.equal((await load(unlockEvent(`h-${'a'.repeat(64)}`))).view, 'invalid');
		await assert.rejects(async () => load(unlockEvent(ID, false)), (err) => isRedirect(err) && err.location === `/signin?next=${encodeURIComponent(`/unlock/${ID}`)}`);
		assert.equal(none.length, 0);
		installFetch(() => envelope({ state: 'pending' }));
		assert.equal((await load(unlockEvent())).view, 'error');
	});

	test('in both Chinese scripts', async () => {
		const request = parseUnlockRequest(page())!;
		await i18n.setLocale('zh-CN');
		assert.match(unlockTitle(request), /30 分钟/);
		assert.match(text(html({ view: 'form', request })), /拒绝/);
		await i18n.setLocale('zh-TW');
		assert.match(unlockTitle(request), /30 分鐘/);
		assert.match(text(html({ view: 'form', request })), /拒絕/);
	});
});

describe('the bell', () => {
	const item = (kind: string, over: object = {}): Notification => {
		const parsed = parseNotification({ key: `k:${kind}`, kind, title: 'API title', detail: 'API detail', href: `/projects/${PROJECT.id}`, at: '2026-12-26T10:00:00Z', read: false, project: 'Lab', person: 'ann@example.com', until: LATER, ...over });
		assert.ok(parsed, kind);
		return parsed;
	};

	test('each notice is worded here, and falls back to the API text without its parts', () => {
		const said = (kind: string, over: object = {}) => bellRows([item(kind, over)], 'UTC')[0];
		assert.deepEqual([said('project_protected')?.title, said('project_protected')?.detail], ['Lab is now protected', 'ann@example.com turned protection on. Every change now needs a passkey.']);
		assert.match(said('project_unprotected')?.detail ?? '', /^ann@example\.com turned protection off/);
		assert.match(said('project_unprotected_host', { person: undefined })?.detail ?? '', /command on the server itself/);
		assert.match(said('project_unlocked')?.title ?? '', /^An AI agent may change Lab until .*2099/);
		assert.equal(said('member_passkey_added')?.title, 'ann@example.com added a first passkey');
		assert.match(said('member_passkey_removal')?.detail ?? '', /They can change Lab\. It happens on .*2099/);
		assert.deepEqual([said('project_unlocked', { until: 'soon' })?.title, said('project_protected', { project: undefined })?.title], ['API title', 'API title']);
		assert.equal(bellIcon(item('project_protected')), bellIcon(item('project_unlocked')));
		assert.equal(parseNotification({ ...item('project_protected'), kind: 'project_other' }), null);
	});
});
