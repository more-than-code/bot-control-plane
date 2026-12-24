import assert from 'node:assert/strict';
import { after, describe, test } from 'node:test';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { isSetupRequestId, parseSetupRequest, setupView, stepResult, stepSentence, tickedAtLoad, needsRoot, wideWarning } from '../src/lib/setup-request.ts';
import { actions, load, tickedSteps } from '../src/lib/setup-page.ts';
import { openRequestHref, openRequestTypeLabel, parseOpenRequests } from '../src/lib/open-requests.ts';
import SetupPage from '../src/routes/setup/[id]/+page.svelte';
import { envelope, fakeEvent, installFetch, PROJECT, SHELL, TOKEN, USER } from './harness.ts';

// api-v1 v1.76, docs/spec-setup-requests.md.

const ID = 'SeTuPrEqUeSt0123456789-_abcdefghijklmnopqrs';
const ORG = '11111111-2222-4333-8444-555555555555';
const HOST = '22222222-3333-4444-8555-666666666666';
const DOMAIN = '33333333-4444-4555-8666-777777777777';
const SNIPPET = '[project.tutored-ops]\nimages = ["ghcr.io/acme/ops"]';
const originalFetch = globalThis.fetch;

function steps(): unknown[] {
	return [
		{ step: 'create_project', state: 'proposed', error_code: null, message: null, detail: { slug: 'tutored-ops' }, now: { can_run: true } },
		{ step: 'host_access', state: 'proposed', error_code: null, message: null, detail: { level: 'deploy' }, now: { can_run: true, current_level: null } },
		{
			step: 'domain',
			state: 'proposed',
			error_code: null,
			message: null,
			detail: { domain_id: DOMAIN, pattern: 'ops' },
			now: { can_run: true, domain: 'example.com', name: 'ops.example.com', rows: [{ project_name: 'Site', pattern: 'www' }] }
		},
		{
			step: 'host_policy',
			state: 'proposed',
			error_code: null,
			message: null,
			detail: { project: 'tutored-ops', images: ['ghcr.io/acme/*'], edge: false },
			now: { can_run: true, managed: true, adds: { images: ['ghcr.io/acme/*'], projects: ['tutored-ops'], edge: false }, wide: ['ghcr.io/acme/*'] }
		}
	];
}

function page(overrides: Record<string, unknown> = {}): Record<string, unknown> {
	return {
		state: 'pending',
		org_id: ORG,
		org_name: 'Acme',
		project_id: null,
		project_name: 'Tutored Ops',
		project_slug: 'tutored-ops',
		host_id: HOST,
		host: { id: HOST, name: 'bot-ops-vm', status: 'online', agent_version: '0.2.23' },
		reason: 'Deploy Tutored Ops',
		created_at: '2026-12-13T10:00:00Z',
		expires_at: '2026-12-14T10:00:00Z',
		done_at: null,
		steps: steps(),
		...overrides
	};
}

function setupEvent(input: { id?: string; user?: boolean; form?: Record<string, string | readonly string[]> } = {}) {
	const id = input.id ?? ID;
	return fakeEvent({
		url: `http://console.example/setup/${id}`,
		session: input.user === false ? undefined : TOKEN,
		user: input.user === false ? null : USER,
		projects: [PROJECT],
		params: { id },
		form: input.form
	});
}

function data<T>(value: T): Exclude<T, void | undefined | null> {
	if (value == null) assert.fail('missing data');
	return value as Exclude<T, void | undefined | null>;
}

function htmlOf(loaded: unknown, form: unknown = null): string {
	return render(SetupPage, { props: { data: { ...SHELL, ...(loaded as object) }, form } as never }).body;
}

function approveForm(html: string): string {
	const match = html.match(/<form[^>]*action="\?\/approve"[^>]*>([\s\S]*?)<\/form>/);
	assert.ok(match, 'approve form');
	return match[1];
}

describe('setup request page', () => {
	after(() => {
		globalThis.fetch = originalFetch;
	});

	test('ids and shapes fail closed', () => {
		assert.equal(ID.length, 43);
		assert.equal(isSetupRequestId(ID), true);
		assert.equal(isSetupRequestId(`h-${'ab'.repeat(32)}`), true);
		for (const bad of ['', 'short', `${ID}x`, `${ID.slice(0, 42)}/`]) assert.equal(isSetupRequestId(bad), false, bad);
		const parsed = parseSetupRequest(page());
		assert.ok(parsed);
		assert.equal(parsed.steps.length, 4);
		assert.equal(parsed.project_id, null);
		assert.equal(parsed.host?.name, 'bot-ops-vm');
		assert.equal(parseSetupRequest(page({ state: 'done' })), null);
		assert.equal(parseSetupRequest(page({ project_id: 'nope' })), null);
		assert.equal(parseSetupRequest(page({ org_id: 'nope' })), null);
		assert.equal(parseSetupRequest(page({ steps: [{ step: 'delete_host', state: 'proposed' }] })), null);
		assert.equal(parseSetupRequest(page({ steps: [{ step: 'domain', state: 'gone' }] })), null);
		assert.equal(parseSetupRequest(page({ steps: [...steps(), ...steps()] })), null);
		assert.equal(parseSetupRequest(page({ host: { id: 'x' } })), null);
		assert.equal(parseSetupRequest([]), null);
		assert.equal(parseSetupRequest(page({ host: null }))?.host, null);
		assert.equal(setupView('pending'), 'form');
		assert.equal(setupView('approved'), 'approved');
		assert.equal(setupView('expired'), 'expired');
	});

	test('sentences come from the stored values', () => {
		const parsed = data(parseSetupRequest(page()));
		assert.deepEqual(
			parsed.steps.map((step) => stepSentence(step, parsed)),
			['Create project Tutored Ops in Acme', 'Give it Deploy access to bot-ops-vm', 'Assign ops.example.com to it', 'Allow it on bot-ops-vm']
		);
		assert.equal(parsed.steps.every(tickedAtLoad), true);
		assert.match(wideWarning('ghcr.io/acme/*'), /wildcard/);
		assert.match(wideWarning('ghcr.io/ops'), /names no owner/);
		assert.equal(stepResult({ ...parsed.steps[0], state: 'done' }), 'Done');
		assert.equal(stepResult({ ...parsed.steps[0], state: 'failed', message: 'host offline' }), 'Failed: host offline');
		assert.equal(stepResult(parsed.steps[0]), null);
	});

	test('signed out goes to sign-in and back to the same page', async () => {
		const calls = installFetch(() => assert.fail('no API call when signed out'));
		await assert.rejects(
			async () => {
				await load(setupEvent({ user: false }).event as never);
			},
			(err: unknown) => isRedirect(err) && err.status === 303 && err.location === `/signin?next=${encodeURIComponent(`/setup/${ID}`)}`
		);
		assert.equal(calls.length, 0);
	});

	test('a pending request lists every step ticked, the note as text, a warning and two buttons', async () => {
		const reason = '<a href="https://evil.test">click</a>';
		const calls = installFetch((call) => {
			assert.equal(call.method, 'GET');
			assert.equal(call.url.pathname, `/v1/setup-requests/${ID}/page`);
			return envelope(page({ reason }));
		});
		const loaded = data(await load(setupEvent().event as never));
		assert.equal(loaded.view, 'form');
		assert.equal(calls.length, 1);
		const html = htmlOf(loaded);
		assert.match(html, /Set up Tutored Ops on bot-ops-vm/);
		assert.match(html, /Create project Tutored Ops in Acme/);
		assert.match(html, /Assign ops\.example\.com to it/);
		assert.match(html, /Other names on the domain stay as they are \(1\)\./);
		assert.match(html, /has a wildcard/);
		assert.equal(html.includes('<a href="https://evil.test"'), false);
		assert.match(html, /&lt;a href="https:\/\/evil.test">click&lt;\/a>/);
		const approve = approveForm(html);
		for (const name of ['create_project', 'host_access', 'domain', 'host_policy']) assert.match(approve, new RegExp(`name="step"[^>]*value="${name}"|value="${name}"[^>]*name="step"`));
		assert.match(html, /action="\?\/decline"/);
	});

	test('a step that cannot run is not ticked, and a needs-root step shows its lines', async () => {
		const list = steps() as Array<Record<string, unknown>>;
		list[1] = { ...list[1], now: { can_run: false, reason: 'bot-ops-vm was removed' } };
		list[3] = {
			...list[3],
			now: { can_run: false, reason: "the host's root has not let the console change its policy", managed: false, adds: null, wide: [], snippet: SNIPPET }
		};
		installFetch(() => envelope(page({ steps: list })));
		const loaded = data(await load(setupEvent().event as never));
		const parsed = data(loaded.request);
		assert.equal(tickedAtLoad(parsed.steps[1]), false);
		assert.equal(needsRoot(parsed.steps[3]), true);
		const html = htmlOf(loaded);
		assert.match(html, /Can't run now: bot-ops-vm was removed\./);
		assert.match(html, /\/etc\/bot-agent\/runner\.toml/);
		assert.match(html, /\[project\.tutored-ops\]/);
		const approve = approveForm(html);
		assert.equal(approve.includes('value="host_access"'), false);
		assert.equal(approve.includes('value="host_policy"'), true);
	});

	test('approve posts only known ticked steps, in order', async () => {
		const form = new FormData();
		for (const v of ['host_policy', 'bogus', 'create_project', 'create_project']) form.append('step', v);
		assert.deepEqual(tickedSteps(form), ['create_project', 'host_policy']);
		const calls = installFetch((call) => {
			assert.equal(call.method, 'POST');
			assert.equal(call.url.pathname, `/v1/setup-requests/${ID}/approve`);
			return envelope(page({ state: 'approved' }));
		});
		const result = await actions.approve(setupEvent({ form: { step: ['domain', 'create_project'] } }).event as never);
		assert.deepEqual(result, { approved: true });
		assert.equal(calls.length, 1);
		assert.deepEqual(JSON.parse(calls[0].body ?? ''), { steps: ['create_project', 'domain'] });
	});

	test('a refused approve closes the buttons on conflict and keeps them otherwise', async () => {
		installFetch(() => envelope(null, 409, 'conflict', 'This request has expired.'));
		const closed = await actions.approve(setupEvent({ form: { step: 'domain' } }).event as never);
		assert.ok(isActionFailure(closed));
		assert.equal((closed.data as unknown as { closed: boolean }).closed, true);
		installFetch(() => envelope(null, 400, 'invalid_input', 'unknown step'));
		const open = await actions.approve(setupEvent({ form: { step: 'domain' } }).event as never);
		assert.ok(isActionFailure(open));
		assert.equal((open.data as unknown as { closed: boolean }).closed, false);
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		const gone = await actions.decline(setupEvent().event as never);
		assert.ok(isActionFailure(gone));
		assert.equal((gone.data as unknown as { closed: boolean }).closed, true);
	});

	test('an approved request shows results in place and no buttons; a missing one says so', async () => {
		const list: Array<Record<string, unknown>> = (steps() as Array<Record<string, unknown>>).map((step) => ({ ...step, state: 'done' }));
		list[2] = { ...list[2], state: 'skipped', message: 'You left this step out.' };
		installFetch(() => envelope(page({ state: 'approved', project_id: PROJECT.id, steps: list })));
		const html = htmlOf(data(await load(setupEvent().event as never)));
		assert.match(html, /Every step you approved has run/);
		assert.match(html, /You left this step out\./);
		// DD tb70: Done links to the project and the host, 44 px tall on a phone (measured at 390x844).
		assert.match(html, /<a class="inline-flex min-h-11 items-center [^"]*" href="\/projects\//);
		assert.match(html, new RegExp(`data-setup-done-links[^>]*>[\\s\\S]*?href="/projects/${PROJECT.id}"[^>]*>Open [^<]+</a>[\\s\\S]*?href="/hosts/[^"]+"[^>]*>Open [^<]+</a>`));
		assert.equal(html.includes('action="?/approve"'), false);

		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		const missing = data(await load(setupEvent().event as never));
		assert.equal(missing.view, 'missing');
		assert.match(htmlOf(missing), /This request was not found/);
		assert.equal(data(await load(setupEvent({ id: 'bad/id' }).event as never)).view, 'invalid');
	});

	test('the Requests page lists a setup request, with no project yet', () => {
		const handle = 'ab'.repeat(32);
		const parsed = parseOpenRequests({
			items: [
				{ type: 'setup', handle, project_id: null, project_name: 'Tutored Ops', subject: 'bot-ops-vm', expires_at: '2026-12-14T10:00:00Z', created_at: '2026-12-13T10:00:00Z' },
				{ type: 'setup', handle: 'cd'.repeat(32), project_id: null, project_name: 'No host', subject: '', expires_at: '2026-12-14T10:00:00Z', created_at: '2026-12-13T09:00:00Z' },
				{ type: 'value', handle: 'ef'.repeat(32), project_id: null, project_name: 'Bad', subject: 'a.B', expires_at: '2026-12-14T10:00:00Z', created_at: '2026-12-13T09:00:00Z' }
			]
		});
		assert.ok(parsed);
		assert.equal(parsed.length, 2);
		assert.equal(openRequestHref(parsed[0]), `/setup/h-${handle}`);
		assert.equal(openRequestTypeLabel('setup'), 'Set up project');
	});
});
