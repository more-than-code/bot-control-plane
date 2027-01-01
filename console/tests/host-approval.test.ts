import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { actions, load } from '../src/lib/host-approval-page.ts';
import { askedBy, itemFacts, itemNotes, parseHostApproval, proposedGrants, resultText, hostApprovalView } from '../src/lib/host-approval.ts';
import { i18n } from '../src/lib/i18n.ts';
import { openRequestHref, openRequestSubject, openRequestTypeLabel, parseOpenRequests } from '../src/lib/open-requests.ts';
import EnrollPage from '../src/routes/enroll/[id]/+page.svelte';
import { envelope, fakeEvent, inFull, installFetch, SHELL, TOKEN, USER, checkAsked } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// api-v1 v1.104, docs/spec-host-approval-requests.md.

const ID = 'HoStApPrOvAl1234567890-_abcdefghijklmnopqrs';
const LAB = '1aaaaaaa-3333-4444-8555-666666666666';
const SHOP = '2aaaaaaa-3333-4444-8555-666666666666';
const HOST = '3aaaaaaa-3333-4444-8555-666666666666';
const AT = '2026-12-26T10:00:00Z';
const originalFetch = globalThis.fetch;

const machine = (hostname: string, over: object = {}) => ({
	hostname, os: 'linux', arch: 'arm64', agent_version: '0.2.26', always_on: true, remote_addr: '20.5.1.9', created_at: AT, expires_at: '2026-12-26T11:00:00Z',
	new_name: hostname, name_taken: false, unlike: null, unlike_minutes: null, ...over
});
const item = (code: string, facts: object | null, over: object = {}) => ({
	code, state: 'waiting', host_id: null, name: null, error_code: null, message: null, machine: facts, can_run: facts !== null, reason_code: null, reason: null, ...over
});
const gone = (code: string, reason_code: string) => item(code, null, { reason_code, reason: 'why' });
const ITEMS = [
	item('BCDF-GHJB', machine('arm-1', { new_name: 'arm-1-2', name_taken: true })),
	item('BCDF-GHJC', machine('arm-2')),
	item('BCDF-GHJD', machine('arm-3', { remote_addr: '203.0.113.4', unlike: 'network' })),
	item('BCDF-GHJF', machine('arm-4', { unlike: 'earlier', unlike_minutes: 40 })),
	gone('BCDF-GHJG', 'expired')
];

function page(over: Record<string, unknown> = {}): Record<string, unknown> {
	return {
		state: 'pending', org_id: SHELL.orgs[0]?.id, org_name: 'Home Lab', grants: [{ project_id: LAB, level: 'deploy' }], projects: [{ id: LAB, name: 'Lab' }, { id: SHOP, name: 'Shop' }],
		asked_by: { name: 'Claude', host: 'claude.ai' }, reason: '', created_at: AT, expires_at: '2026-12-26T11:00:00Z', done_at: null, items: ITEMS, ...over
	};
}

function enrollEvent(input: { id?: string; form?: Record<string, string | string[]>; user?: false } = {}) {
	const id = input.id ?? ID;
	return fakeEvent({
		url: `http://console.example/enroll/${id}`,
		method: input.form ? 'POST' : 'GET',
		session: input.user === false ? undefined : TOKEN,
		user: input.user === false ? null : USER,
		params: { id },
		form: input.form
	}).event as never;
}

function html(data: object, form: unknown = null): string {
	setPageUrl(`http://console.example/enroll/${ID}`);
	return render(EnrollPage as never, { props: { data: { ...SHELL, message: null, hosts: [], ...data }, form } as never }).body;
}

function text(body: string): string {
	return body.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^">])+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
}

/** What the Approve form sends. */
function posted(body: string): Record<string, string[]> {
	const form = body.slice(body.indexOf('action="?/approve"'), body.indexOf('action="?/decline"'));
	const sent: Record<string, string[]> = {};
	for (const [input] of form.matchAll(/<input[^>]*>/g)) {
		const name = /name="([^"]*)"/.exec(input)?.[1] ?? '';
		(sent[name] ??= []).push(/value="([^"]*)"/.exec(input)?.[1] ?? '');
	}
	return sent;
}

after(() => {
	globalThis.fetch = originalFetch;
});
afterEach(() => i18n.setLocale('en'));

test('the page data fails closed on anything unexpected', () => {
	assert.ok(parseHostApproval(page()));
	const one = ITEMS[1];
	const bad: Array<Record<string, unknown>> = [
		{ state: 'filled' },
		{ org_id: 'x' },
		{ org_name: '' },
		{ expires_at: 'soon' },
		{ reason: null },
		{ grants: null },
		{ grants: [{ project_id: LAB, level: 'root' }] },
		{ grants: [{ project_id: 'x', level: 'deploy' }] },
		{ grants: [{ project_id: LAB, level: 'deploy' }, { project_id: LAB, level: 'metrics' }] },
		{ projects: null },
		{ projects: [{ id: 'x', name: 'Lab' }] },
		{ asked_by: { name: '', host: 'claude.ai' } },
		{ items: [] },
		{ items: [one, one] },
		{ items: [{ ...one, code: 'bcdfghjk' }] },
		{ items: [{ ...one, state: 'gone' }] },
		{ items: [{ ...one, error_code: 'other' }] },
		{ items: [{ ...one, reason_code: 'toString' }] },
		{ items: [{ ...one, machine: null }] },
		{ items: [{ ...one, state: 'skipped' }] },
		{ items: [{ ...one, reason_code: 'expired' }] },
		{ items: [{ ...one, state: 'enrolled', can_run: false }] },
		{ items: [item('BCDF-GHJC', machine('a', { remote_addr: '' }))] },
		{ items: [item('BCDF-GHJC', machine('a', { created_at: 'soon' }))] },
		{ items: [item('BCDF-GHJC', machine('a', { unlike: 'other' }))] },
		{ items: [item('BCDF-GHJC', machine('a', { unlike: 'later' }))] }
	];
	for (const over of bad) assert.equal(parseHostApproval(page(over)), null, JSON.stringify(over).slice(0, 120));
	assert.equal(parseHostApproval(null), null);
});

test('what a machine row says', () => {
	const now = Date.parse('2026-12-26T10:04:00Z');
	const request = parseHostApproval(page())!;
	assert.deepEqual(itemFacts(request.items[0], now), ['Connected from 20.5.1.9, asked 4 minutes ago', 'As the machine reports: arm-1, linux arm64, agent 0.2.26']);
	assert.deepEqual(request.items.map(itemNotes), [
		['A host named arm-1 already exists here; this one becomes arm-1-2.'],
		[],
		['Connected from a different network than the others'],
		['Asked 40 minutes before the others'],
		['Expired: run the enrol command on it again.']
	]);
	const twin = parseHostApproval(page({ items: [item('BCDF-GHJB', machine('arm', { new_name: 'arm-2', unlike: 'later', unlike_minutes: 31 }))] }))!;
	assert.deepEqual(itemNotes(twin.items[0]), ['Asked 31 minutes after the others', 'Another machine in this list is also called arm; one of them gets a number after its name.']);
	assert.deepEqual([askedBy(request), askedBy(parseHostApproval(page({ asked_by: null }))!)], ['Claude (claude.ai)', 'unknown']);
	const skipped = (over: object) => resultText(parseHostApproval(page({ items: [{ ...gone('BCDF-GHJG', 'denied'), state: 'skipped', ...over }] }))!.items[0]);
	assert.deepEqual([skipped({}), skipped({ reason_code: 'already' }), skipped({ reason_code: null })], ['Not added. Denied.', 'Already added', 'Not added. Its own link works until it expires.']);
	assert.deepEqual(proposedGrants(parseHostApproval(page({ projects: [] }))!), []);
});

describe('the page', () => {
	test('signed out goes to sign-in and back to the same page', async () => {
		const calls = installFetch(() => assert.fail('no API call when signed out'));
		await assert.rejects(
			async () => load(enrollEvent({ user: false })),
			(err: unknown) => isRedirect(err) && err.location === `/signin?next=${encodeURIComponent(`/enroll/${ID}`)}`
		);
		assert.equal(calls.length, 0);
	});

	test('a pending request shows who asked, the access and every machine, and ticks only the plain ones', async () => {
		const calls = installFetch(() => envelope(page({ reason: '<a href="https://evil.test">x</a>' })));
		const loaded = await load(enrollEvent());
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname]), [['GET', `/v1/host-approval-requests/${ID}/page`]]);
		assert.equal(loaded.view, 'form');
		const body = inFull(() => html(loaded));
		const said = text(body);
		assert.match(said, /^Add 5 hosts to “Home Lab” /);
		assert.match(said, /Approving for Home Lab Organization Who it affects Everyone in “Lab”\. You approve as Owner of “Home Lab”/);
		assert.match(said, /Asked by Claude \(claude\.ai\) Expires /);
		assert.match(said, /Project access \(optional\) Lab Lab deploy Proposed by the agent\. You can change it\. This project's deploys, with their secrets, can go to these machines\./);
		assert.match(said, /arm-1-2 BCDF-GHJB A host named arm-1 already exists here; this one becomes arm-1-2\. Connected from 20\.5\.1\.9, asked .+ ago As the machine reports: arm-1, linux arm64, agent 0\.2\.26 arm-2 BCDF-GHJC /);
		assert.match(said, /BCDF-GHJG Expired: run the enrol command on it again\. Approve only machines you or your agent set up in the last hour\. Check each address and name\. Approve 2 hosts Decline/);
		assert.equal(body.includes('<a href="https://evil.test"'), false);
		assert.deepEqual(posted(body), { item: ['BCDF-GHJB', 'BCDF-GHJC'], grant: [`${LAB}:deploy`] });
	});

	test('without a project nothing is granted, and with nothing ticked the button is off', () => {
		const body = html({ view: 'form', request: parseHostApproval(page({ grants: [], items: [ITEMS[2]] })) });
		assert.match(text(body), /^Add 1 host to “Home Lab” .*Who it affects No project yet\. .*Project access \(optional\) No project /);
		assert.doesNotMatch(text(body), /deploy|Proposed by|with their secrets/);
		assert.deepEqual(posted(body), {});
		assert.match(body, /<button(?=[^>]*type="submit")(?=[^>]*\sdisabled)[^>]*>(?:<!--.*?-->)*Approve 0 hosts/);
	});

	test('after Approve every machine shows its result, and an arrived one links to its host', () => {
		const items = [
			item('BCDF-GHJB', machine('arm-1'), { state: 'enrolled', host_id: HOST, name: 'arm-1-2', can_run: false, reason_code: 'already' }),
			item('BCDF-GHJC', machine('arm-2'), { state: 'approved', can_run: false, reason_code: 'already' }),
			item('BCDF-GHJD', machine('arm-3'), { state: 'skipped', can_run: false }),
			item('BCDF-GHJF', null, { state: 'refused', error_code: 'approved_elsewhere', message: 'm', reason_code: 'approved_elsewhere' })
		];
		const show = (over: object) => html({ view: 'approved', request: parseHostApproval(page({ state: 'approved', ...over })) }, { approved: true });
		const body = show({ items });
		assert.match(text(body), /Done\. 2 hosts were approved\. They join within a few seconds\. arm-1-2 BCDF-GHJB Added arm-2 BCDF-GHJC Approved\. It joins within a few seconds\. arm-3 BCDF-GHJD Not added\. Its own link works until it expires\. BCDF-GHJF Not added\. Approved by someone else into another organization\. /);
		assert.ok(body.includes(`href="/hosts/${HOST}"`));
		assert.doesNotMatch(body, /<form|approval-who|checkbox/);
		assert.match(text(show({ items: items.slice(2) })), /No host was added\./);
	});

	test('a link that is over shows one sentence and no machines', async () => {
		const said = (view: string, request: unknown = parseHostApproval(page({ state: view }))) => text(html({ view, request }));
		assert.match(said('expired'), /This link has expired\. Ask the agent for a new one\./);
		assert.match(said('declined'), /This request was declined\. Ask the agent for a new link\./);
		assert.match(said('withdrawn'), /Your AI agent took this link back\. Nothing was changed/);
		assert.match(said('missing', null), /This request was not found\. Only the person whose agent asked can open it/);
		for (const view of ['expired', 'declined', 'withdrawn']) assert.doesNotMatch(said(view), /arm-2|Decline /);
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		assert.equal((await load(enrollEvent())).view, 'missing');
		installFetch(() => assert.fail('a bad id never reaches the API'));
		assert.equal((await load(enrollEvent({ id: 'short' }))).view, 'invalid');
		installFetch(() => envelope({ state: 'pending' }));
		assert.equal((await load(enrollEvent())).view, 'error');
	});

	test('in both Chinese scripts', async () => {
		const request = parseHostApproval(page());
		await i18n.setLocale('zh-CN');
		assert.match(text(html({ view: 'form', request })), /将 5 台主机加入“Home Lab” .*从 20\.5\.1\.9 连接，.+发起请求 .*比其他机器早 40 分钟发起请求.*批准 2 台主机 拒绝/);
		await i18n.setLocale('zh-TW');
		assert.match(text(html({ view: 'form', request })), /將 5 台主機加入「Home Lab」 .*核准 2 台主機 拒絕/);
	});
});

describe('the actions', () => {
	test('Approve sends the ticked machines once each with the access; Decline sends nothing', async () => {
		const calls = installFetch(() => envelope(page({ state: 'approved' })));
		assert.deepEqual(await actions.approve(enrollEvent({ form: { item: ['BCDF-GHJB', 'BCDF-GHJC', 'BCDF-GHJB'], grant: [`${SHOP}:metrics`, `${LAB}:deploy`] } })), { approved: true });
		assert.deepEqual(await actions.approve(enrollEvent({ form: { item: 'BCDF-GHJB' } })), { approved: true });
		assert.deepEqual(await actions.decline(enrollEvent({ form: {} })), { declined: true });
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname, call.body]), [
			['POST', `/v1/host-approval-requests/${ID}/approve`, JSON.stringify({ codes: ['BCDF-GHJB', 'BCDF-GHJC'], grants: [{ project_id: SHOP, level: 'metrics' }, { project_id: LAB, level: 'deploy' }] })],
			['POST', `/v1/host-approval-requests/${ID}/approve`, JSON.stringify({ codes: ['BCDF-GHJB'], grants: [] })],
			['POST', `/v1/host-approval-requests/${ID}/decline`, '{}']
		]);
	});

	test('a broken access is refused here, and a request answered elsewhere loads the page again', async () => {
		installFetch(() => assert.fail('a broken access never reaches the API'));
		assert.ok(isActionFailure(await actions.approve(enrollEvent({ form: { item: 'BCDF-GHJB', grant: `${SHOP}:root` } }))));
		installFetch(() => envelope(null, 409, 'conflict', 'this request was already approved'));
		const refused = await actions.approve(enrollEvent({ form: { item: 'BCDF-GHJB' } }));
		assert.ok(isActionFailure(refused));
		assert.equal((refused.data as unknown as { stale: boolean }).stale, true);
	});
});

test('the Requests page lists it under the organization, with how many machines wait', () => {
	const handle = 'c'.repeat(64);
	const row = { type: 'host_approval', handle, project_id: null, project_name: 'Home Lab', subject: '4', expires_at: AT, created_at: AT };
	const parsed = parseOpenRequests({ items: [row] });
	assert.equal(parsed?.length, 1);
	assert.deepEqual([openRequestHref(parsed[0]), openRequestTypeLabel('host_approval'), openRequestSubject(parsed[0])], [`/enroll/h-${handle}`, 'Approve hosts', '4 machines']);
	assert.equal(parseOpenRequests({ items: [{ ...row, subject: 'arm-1' }] })?.length, 0);
});

test("the assistant's request names the assistant, in every state", () =>
	checkAsked((over, form) => {
		const request = parseHostApproval(page(over));
		assert.ok(request);
		return html({ view: hostApprovalView(request.state), request }, form);
	}));
