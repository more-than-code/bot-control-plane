import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { i18n } from '../src/lib/i18n.ts';
import { openRequestHref, openRequestTypeLabel, parseOpenRequests } from '../src/lib/open-requests.ts';
import { actions, load } from '../src/lib/removal-page.ts';
import { agoText, parseRemovalRequest, removalTitle, removalView } from '../src/lib/removal-request.ts';
import RemovePage from '../src/routes/remove/[id]/+page.svelte';
import { envelope, fakeEvent, inFull, installFetch, SHELL, TOKEN, USER, checkAsked } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// api-v1 v1.101, docs/spec-removal-requests.md.

const ID = 'ReMoVaLrEqUeSt234567890-_abcdefghijklmnopqr';
const HOSTS = [1, 2, 3, 4, 5].map((n) => `${n}2222222-3333-4444-8555-666666666666`);
const AT = '2026-12-26T10:00:00Z';
const originalFetch = globalThis.fetch;

const hostNow = (over: object = {}) => ({
	status: 'offline', last_seen_at: '2026-12-26T02:00:00Z', enrolled_at: AT, agent_version: '0.2.26', always_on: true, projects: [], services: [], services_total: 0,
	can_run: true, reason_code: null, reason: null, ...over
});
const host = (index: number, name: string, over: object = {}, nowOver: object = {}) => ({
	kind: 'host', id: HOSTS[index], name, state: 'proposed', error_code: null, message: null, now: hostNow(nowOver), ...over
});
const ITEMS = [
	host(0, 'deploybot-alma', {}, { projects: [{ name: 'Lab', level: 'deploy' }, { name: 'Shop', level: 'metrics' }], services: ['api', 'web'], services_total: 2 }),
	host(1, 'dd-ci-runner', {}, { status: 'asleep', always_on: false }),
	host(2, 'pi4', {}, { status: 'online', can_run: false, reason_code: 'online', reason: 'is online' }),
	host(3, 'old-vps', { state: 'already' }, { status: 'revoked', can_run: false, reason_code: 'already_removed', reason: 'is already removed' }),
	host(4, 'deploybot-suse', {}, { last_seen_at: null, services: ['a', 'b', 'c', 'd', 'e', 'f'], services_total: 30 })
];

function page(over: Record<string, unknown> = {}): Record<string, unknown> {
	return { state: 'pending', org_id: SHELL.orgs[0]?.id, org_name: 'Home Lab', reason: '', created_at: AT, expires_at: '2026-12-27T10:00:00Z', done_at: null, items: ITEMS, ...over };
}

function removeEvent(input: { id?: string; form?: Record<string, string | string[]>; user?: false } = {}) {
	const id = input.id ?? ID;
	return fakeEvent({
		url: `http://console.example/remove/${id}`,
		method: input.form ? 'POST' : 'GET',
		session: input.user === false ? undefined : TOKEN,
		user: input.user === false ? null : USER,
		params: { id },
		form: input.form
	}).event as never;
}

function html(data: object, form: unknown = null): string {
	setPageUrl(`http://console.example/remove/${ID}`);
	return render(RemovePage as never, { props: { data: { ...SHELL, message: null, ...data }, form } as never }).body;
}

function text(body: string): string {
	return body.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^">])+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
}

function posted(body: string): string[] {
	const form = body.slice(body.indexOf('action="?/approve"'), body.indexOf('action="?/decline"'));
	return [...form.matchAll(/<input[^>]*name="item"[^>]*>/g)].map((m) => /value="([^"]*)"/.exec(m[0])?.[1] ?? '');
}

after(() => {
	globalThis.fetch = originalFetch;
});
afterEach(() => i18n.setLocale('en'));

test('the page data fails closed on anything unexpected', () => {
	assert.ok(parseRemovalRequest(page()));
	const one = host(0, 'a');
	const bad: Array<Record<string, unknown>> = [
		{ state: 'filled' },
		{ org_id: 'x' },
		{ org_name: '' },
		{ expires_at: 'soon' },
		{ reason: null },
		{ items: [] },
		{ items: [one, one] },
		{ items: Array.from({ length: 21 }, (_, i) => ({ ...one, id: `${String(i).padStart(8, '0')}-3333-4444-8555-666666666666` })) },
		{ items: [{ ...one, kind: 'org' }] },
		{ items: [{ ...one, state: 'gone' }] },
		{ items: [{ ...one, error_code: 'other' }] },
		{ items: [{ ...one, now: undefined }] },
		{ items: [host(0, 'a', {}, { can_run: false })] },
		{ items: [host(0, 'a', {}, { reason_code: 'online' })] },
		{ items: [host(0, 'a', {}, { can_run: false, reason_code: 'toString' })] },
		{ items: [host(0, 'a', {}, { last_seen_at: 'soon' })] },
		{ items: [host(0, 'a', {}, { projects: [{ name: 'Lab' }] })] }
	];
	for (const over of bad) assert.equal(parseRemovalRequest(page(over)), null, JSON.stringify(over).slice(0, 120));
	assert.equal(parseRemovalRequest(null), null);
});

test('how long ago, in the unit that fits', () => {
	const now = Date.parse(AT);
	const ago = (iso: string) => agoText(iso, now);
	assert.deepEqual([ago('2026-12-26T07:00:00Z'), ago('2026-12-26T09:58:30Z'), ago('2026-12-20T10:00:00Z')], ['3 hours ago', '1 minute ago', '6 days ago']);
	// The host's clock may be a little ahead.
	assert.equal(ago('2026-12-26T10:00:05Z'), ago(AT));
});

describe('the removal page', () => {
	test('signed out goes to sign-in and back to the same page', async () => {
		const calls = installFetch(() => assert.fail('no API call when signed out'));
		await assert.rejects(
			async () => load(removeEvent({ user: false })),
			(err: unknown) => isRedirect(err) && err.location === `/signin?next=${encodeURIComponent(`/remove/${ID}`)}`
		);
		assert.equal(calls.length, 0);
	});

	test('a pending request says what each host is, ticks only the plainly dead ones, and warns before the button', async () => {
		const calls = installFetch(() => envelope(page({ reason: '<a href="https://evil.test">x</a>' })));
		const loaded = await load(removeEvent());
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname]), [['GET', `/v1/removal-requests/${ID}/page`]]);
		assert.equal(loaded.view, 'form');
		const body = inFull(() => html(loaded));
		const said = text(body);
		assert.match(said, /^Remove 5 hosts from “Home Lab” /);
		assert.match(said, /Approving for Home Lab Organization Who it affects Every project that uses these hosts\. You approve as Owner of “Home Lab”/);
		assert.match(said, /deploybot-alma offline · last seen .+ ago \(.+\) Agent 0\.2\.26 · Used by: Lab \(deploy\), Shop \(metrics\) Last reported: api, web /);
		assert.match(said, /dd-ci-runner This host is set to sleep, so being offline is normal for it\. asleep · /);
		assert.match(said, /pi4 Online again\. Remove it on its own page\. /);
		assert.match(said, /old-vps Already removed /);
		assert.match(said, /deploybot-suse offline · never seen .*No project uses it Last reported: a, b, c, d, e and 25 more/);
		assert.match(said, /^.* High · Host removal Cannot be undone here .* 2 hosts are removed Their agents can no longer connect.* Remove 2 hosts Decline/);
		assert.equal(body.includes('<a href="https://evil.test"'), false);
		// The sleeping host, the online one and the removed one start unticked.
		assert.deepEqual(posted(body), [HOSTS[0], HOSTS[4]]);
	});

	test('with nothing ticked the button is off', () => {
		const request = parseRemovalRequest(page({ items: [ITEMS[1]] }));
		const body = html({ view: 'form', request });
		assert.match(body, /<button(?=[^>]*type="submit")(?=[^>]*\sdisabled)[^>]*>(?:<!--.*?-->)*Remove 0 hosts/);
		assert.equal(removalTitle(request!), 'Remove 1 host from “Home Lab”');
	});

	test('after Approve every host shows its result, and nothing can be sent again', () => {
		const items = [
			host(0, 'a', { state: 'done' }, { status: 'revoked', can_run: false, reason_code: 'already_removed' }),
			host(1, 'b', { state: 'skipped' }),
			host(2, 'c', { state: 'refused', error_code: 'online', message: 'c is online' }),
			host(3, 'd', { state: 'already' }, { can_run: false, reason_code: 'already_removed' })
		];
		const show = (over: object) => html({ view: 'approved', request: parseRemovalRequest(page({ state: 'approved', ...over })) }, { approved: true });
		const body = show({ items });
		assert.match(text(body), /Done\. 1 host was removed\. a Removed b Kept c Not removed\. Online again\. Remove it on its own page\. d Already removed /);
		assert.doesNotMatch(body, /<form|approval-who|checkbox/);
		assert.match(text(show({ items: items.slice(1) })), /No host was removed\./);
	});

	test('a link that is over shows one sentence and no hosts', async () => {
		const said = (view: string, request: unknown = parseRemovalRequest(page({ state: view }))) => text(html({ view, request }));
		assert.match(said('expired'), /This link has expired\. Ask the agent for a new one\./);
		assert.match(said('declined'), /This request was declined\. Ask the agent for a new link\./);
		assert.match(said('withdrawn'), /Your AI agent took this link back\. Nothing was changed/);
		assert.match(said('missing', null), /This request was not found\. Only the person whose agent asked can open it/);
		for (const view of ['expired', 'declined', 'withdrawn']) assert.doesNotMatch(said(view), /deploybot-alma|Decline /);
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		assert.equal((await load(removeEvent())).view, 'missing');
		installFetch(() => assert.fail('a bad id never reaches the API'));
		assert.equal((await load(removeEvent({ id: 'short' }))).view, 'invalid');
		installFetch(() => envelope({ state: 'pending' }));
		assert.equal((await load(removeEvent())).view, 'error');
	});

	test('in both Chinese scripts', async () => {
		const request = parseRemovalRequest(page());
		await i18n.setLocale('zh-CN');
		assert.match(text(html({ view: 'form', request })), /从“Home Lab”移除 5 台主机 .*离线 · 最近在线：.*使用它的项目：Lab \(部署\), Shop \(监控\)/);
		assert.match(text(html({ view: 'form', request })), /移除 2 台主机 拒绝/);
		await i18n.setLocale('zh-TW');
		assert.match(text(html({ view: 'form', request })), /從「Home Lab」移除 5 台主機 .*移除 2 台主機 拒絕/);
	});
});

describe('the actions', () => {
	test('Approve sends the ticked hosts once each; Decline sends nothing', async () => {
		const calls = installFetch(() => envelope(page({ state: 'approved' })));
		assert.deepEqual(await actions.approve(removeEvent({ form: { item: [HOSTS[0], HOSTS[4], HOSTS[0]] } })), { approved: true });
		assert.deepEqual(await actions.decline(removeEvent({ form: {} })), { declined: true });
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname, call.body]), [
			['POST', `/v1/removal-requests/${ID}/approve`, JSON.stringify({ items: [HOSTS[0], HOSTS[4]] })],
			['POST', `/v1/removal-requests/${ID}/decline`, '{}']
		]);
	});

	test('a request answered elsewhere loads the page again', async () => {
		installFetch(() => envelope(null, 409, 'conflict', 'this request was already approved'));
		const refused = await actions.approve(removeEvent({ form: { item: HOSTS[0] } }));
		assert.ok(isActionFailure(refused));
		assert.equal((refused.data as unknown as { stale: boolean }).stale, true);
	});
});

test('the Requests page lists it under the organization, with every host name', () => {
	const handle = 'c'.repeat(64);
	const subject = Array.from({ length: 20 }, (_, i) => `a-rather-long-host-name-${i}`).join(', ');
	const row = { type: 'removal', handle, project_id: null, project_name: 'Home Lab', subject, expires_at: AT, created_at: AT };
	const parsed = parseOpenRequests({ items: [row] });
	assert.equal(parsed?.length, 1);
	assert.equal(parsed[0].subject, subject);
	assert.equal(openRequestHref(parsed[0]), `/remove/h-${handle}`);
	assert.equal(openRequestTypeLabel('removal'), 'Remove hosts');
	assert.equal(parseOpenRequests({ items: [{ ...row, type: 'copy' }] })?.length, 0);
});

test("the assistant's request names the assistant, in every state", () =>
	checkAsked((over, form) => {
		const request = parseRemovalRequest(page(over));
		assert.ok(request);
		return html({ view: removalView(request.state), request }, form);
	}));
