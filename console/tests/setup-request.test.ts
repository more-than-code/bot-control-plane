import assert from 'node:assert/strict';
import { after, describe, test } from 'node:test';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { WITHDRAWN_MESSAGE } from '../src/lib/request-shape.ts';
import { foldsRows, groupSentence, isSetupRequestId, parseSetupRequest, projectsToBe, rowSentence, setupTitle, setupView, stepGroups, stepResult, stepSentence, tickedAtLoad, needsRoot, waitsForProject, wideWarning } from '../src/lib/setup-request.ts';
import { actions, load, tickedSteps } from '../src/lib/setup-page.ts';
import { openRequestHref, openRequestTypeLabel, parseOpenRequests } from '../src/lib/open-requests.ts';
import SetupPage from '../src/routes/setup/[id]/+page.svelte';
import { envelope, fakeEvent, inFull, installFetch, PROJECT, SHELL, TOKEN, USER, checkAsked } from './harness.ts';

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

/** A request for n new projects, api-v1 v1.100. */
function severalPage(n: number): Record<string, unknown> {
	const projects = Array.from({ length: n }, (_, i) => ({ project_id: null, name: `Demo S${i + 1}`, slug: `demo-s${i + 1}` }));
	const row = (step: string, slug: string, detail: object, now: object) => ({ id: `${step}:${slug}`, step, project: slug, state: 'proposed', error_code: null, message: null, detail, now: { can_run: true, ...now } });
	const slugs = projects.map((project) => project.slug);
	const images = ['ghcr.io/acme/*'];
	return page({
		project_name: '',
		project_slug: '',
		projects,
		steps: [
			...slugs.map((slug) => row('create_project', slug, { slug }, {})),
			...slugs.map((slug) => row('host_access', slug, { level: 'deploy' }, { current_level: null })),
			...slugs.map((slug, i) => row('domain', slug, { domain_id: DOMAIN, pattern: `s${i + 1}` }, { domain: 'demo.example.com', name: `s${i + 1}.demo.example.com`, rows: [] })),
			{ id: 'host_policy', step: 'host_policy', project: null, state: 'proposed', error_code: null, message: null, detail: { project: null, projects: slugs, images, edge: true }, now: { can_run: true, managed: true, adds: { images, projects: slugs, edge: true }, wide: images } }
		]
	});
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
		assert.deepEqual(parsed.projects, [{ key: 'tutored-ops', project_id: null, name: 'Tutored Ops', slug: 'tutored-ops' }]);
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
			['Create project “Tutored Ops” in organization “Acme”', 'Let project “Tutored Ops” deploy to host “bot-ops-vm”', 'Assign the name ops.example.com to project “Tutored Ops”', 'Change the policy of host “bot-ops-vm”']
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
			// Besides the request, the page reads the host's policy for "After that".
			if (call.url.pathname === `/v1/orgs/${ORG}/hosts/${HOST}/policy`) return envelope(null, 500, 'error', 'down');
			assert.equal(call.url.pathname, `/v1/setup-requests/${ID}/page`);
			return envelope(page({ reason }));
		});
		const loaded = data(await load(setupEvent().event as never));
		assert.equal(loaded.view, 'form');
		assert.equal(calls.length, 2);
		const html = inFull(() => htmlOf(loaded));
		assert.match(html, /4 changes for project “Tutored Ops” on host “bot-ops-vm”/);
		assert.match(html, /Create project “Tutored Ops” in organization “Acme”/);
		assert.match(html, /Assign the name ops\.example\.com to project “Tutored Ops”/);
		assert.match(html, /Approve 4 changes</);
		assert.doesNotMatch(html, /Set up /);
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

	test('a link the agent took back: nothing changed, or the steps an earlier Approve did stay', async () => {
		installFetch(() => envelope(page({ state: 'withdrawn' })));
		const untouched = htmlOf(data(await load(setupEvent().event as never)));
		assert.match(untouched, /Your AI agent took this link back\. Nothing was changed/);
		assert.doesNotMatch(untouched, /<form|ops\.example\.com to project/);

		const list = (steps() as Array<Record<string, unknown>>).map((step, index) => ({ ...step, state: index === 0 ? 'done' : index === 1 ? 'failed' : 'proposed', message: index === 1 ? 'host offline' : null }));
		installFetch(() => envelope(page({ state: 'withdrawn', steps: list })));
		const partly = htmlOf(data(await load(setupEvent().event as never)));
		assert.match(partly, /The steps below that were already done stay as they are/);
		assert.doesNotMatch(partly, /Nothing was changed|<form/);
		assert.match(partly, /Failed: host offline/);

		// The page was open: the API's words would say that nothing was changed.
		installFetch(() => envelope(page({ steps: list })));
		const open = data(await load(setupEvent().event as never));
		assert.doesNotMatch(htmlOf(open, { message: WITHDRAWN_MESSAGE, closed: true }), /nothing was changed|<form/i);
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

	test('several projects show in groups, and approve posts step ids', async () => {
		const several = severalPage(12);
		const parsed = data(parseSetupRequest(several));
		assert.equal(parsed.steps.length, 37);
		assert.equal(setupTitle(parsed.steps, parsed), '37 changes for 12 projects on host “bot-ops-vm”');
		assert.deepEqual(
			stepGroups(parsed.steps).map((group) => groupSentence(group, parsed)),
			['Create 12 projects in organization “Acme”', 'Let 12 projects deploy to host “bot-ops-vm”', 'Assign 12 names on demo.example.com', 'Change the policy of host “bot-ops-vm”']
		);
		installFetch(() => envelope(several));
		const loaded = data(await load(setupEvent().event as never));
		const html = htmlOf(loaded);
		// Every project, name and policy line is in the page: 12 of a kind are one line that opens to them.
		for (let n = 1; n <= 12; n++) {
			const slug = `demo-s${n}`;
			assert.ok(html.includes(`Project “Demo S${n}” (${slug})`), slug);
			assert.ok(html.includes(`s${n}.demo.example.com for project “Demo S${n}” (${slug})`), slug);
			assert.ok(html.includes(`project ${slug}<`), slug);
		}
		assert.equal(html.match(/Show all 12\s*</g)?.length, 3);
		assert.match(html, /Show the 13 lines/);
		// The warning about a pattern is outside every fold.
		assert.match(html.replace(/<details[\s\S]*?<\/details>/g, ''), /has a wildcard/);
		assert.match(html, /edge = true/);
		assert.match(html, /Everyone in these 12 projects, on bot-ops-vm\./);
		const approve = approveForm(html);
		assert.equal(approve.match(/name="step"/g)?.length, 37);
		assert.ok(approve.includes('value="host_access:demo-s12"'));
		assert.ok(approve.includes('value="host_policy"'));

		const form = new FormData();
		for (const v of ['host_policy', 'host_access:demo-s2', 'create_project:demo-s2', 'host_access:../x', 'drop:demo-s2']) form.append('step', v);
		assert.deepEqual(tickedSteps(form), ['create_project:demo-s2', 'host_access:demo-s2', 'host_policy']);
	});

	test('rows fold only when there are many and all are alike', () => {
		const access = (change: (rows: Array<Record<string, any>>) => void, n = 12) => {
			const several = severalPage(n);
			change((several.steps as Array<Record<string, any>>).filter((step) => step.step !== 'create_project'));
			const parsed = parseSetupRequest(several);
			assert.ok(parsed);
			return stepGroups(parsed.steps).slice(1, 3).map((group) => foldsRows(group.steps));
		};
		assert.deepEqual(access(() => {}), [true, true]);
		assert.deepEqual(access(() => {}, 3), [false, false]);
		assert.deepEqual(access((rows) => (rows[4].detail.level = 'metrics')), [false, true]);
		assert.deepEqual(access((rows) => (rows[4].now = { can_run: false, reason: 'gone', current_level: null })), [false, true]);
		assert.deepEqual(access((rows) => (rows[4].now.current_level = 'metrics')), [false, true]);
		assert.deepEqual(access((rows) => (rows[14].now.domain = 'other.example.com')), [true, false]);
		assert.deepEqual(access((rows) => (rows[14].now.rows = [{ project_name: 'Site', pattern: 's3' }])), [true, false]);
	});

	test('leaving a project out takes its steps and its policy line with it', () => {
		const parsed = data(parseSetupRequest(severalPage(2)));
		const ticked = Object.fromEntries(parsed.steps.map((step) => [step.id, step.id !== 'create_project:demo-s1']));
		assert.deepEqual(projectsToBe(parsed, ticked).map((project) => project.slug), ['demo-s2']);
		assert.deepEqual(parsed.steps.filter((step) => waitsForProject(step, parsed, ticked)).map((step) => step.id), ['host_access:demo-s1', 'domain:demo-s1']);
		const none = Object.fromEntries(parsed.steps.map((step) => [step.id, step.step !== 'create_project']));
		assert.equal(waitsForProject(parsed.steps[6], parsed, none), true);
	});

	test('a page for several projects that does not fit together fails closed', () => {
		const twice = severalPage(2);
		(twice.steps as Array<Record<string, unknown>>)[1].id = 'create_project:demo-s1';
		assert.equal(parseSetupRequest(twice), null);
		const stranger = severalPage(2);
		(stranger.steps as Array<Record<string, unknown>>)[0].project = 'other';
		assert.equal(parseSetupRequest(stranger), null);
		assert.equal(parseSetupRequest(severalPage(17)), null);
		const wrongId = severalPage(2);
		(wrongId.steps as Array<Record<string, unknown>>)[0].id = 'host_access:demo-s1';
		assert.equal(parseSetupRequest(wrongId), null);
	});

	test('two projects with the same slug for a moment stay two, by their keys', async () => {
		// Creating Demo S1 gave it the slug that Demo S2 would get, and then a step failed.
		const several = severalPage(2);
		several.projects = [
			{ key: 'demo-s1', project_id: PROJECT.id, name: 'Demo S1', slug: 'demo-s2' },
			{ key: 'demo-s2', project_id: null, name: 'Demo S2', slug: 'demo-s2' }
		];
		(several.steps as Array<Record<string, unknown>>)[0].state = 'done';
		(several.steps as Array<Record<string, unknown>>)[1].state = 'failed';
		const parsed = parseSetupRequest(several);
		assert.ok(parsed);
		assert.equal(rowSentence(parsed.steps[2], parsed), 'Project “Demo S1” (demo-s2)');
		assert.deepEqual(projectsToBe(parsed, {}).map((project) => project.key), ['demo-s1']);
		assert.equal(waitsForProject(parsed.steps[2], parsed, {}), false);
		assert.equal(waitsForProject(parsed.steps[3], parsed, {}), true);
		installFetch(() => envelope(several));
		assert.ok(approveForm(htmlOf(data(await load(setupEvent().event as never)))));
		const twice = structuredClone(several);
		(twice.projects as Array<Record<string, unknown>>)[1].key = 'demo-s1';
		assert.equal(parseSetupRequest(twice), null);
	});

	test('results of several projects show per row, with a link to each project', async () => {
		const several = severalPage(2);
		several.state = 'approved';
		several.projects = [
			{ project_id: PROJECT.id, name: 'Demo S1', slug: 'demo-s1' },
			{ project_id: null, name: 'Demo S2', slug: 'demo-s2' }
		];
		several.steps = (several.steps as Array<Record<string, unknown>>).map((step) => ({ ...step, state: step.project === 'demo-s2' ? 'skipped' : 'done' }));
		installFetch(() => envelope(several));
		const html = htmlOf(data(await load(setupEvent().event as never)));
		assert.ok(html.includes(`href="/projects/${PROJECT.id}"`));
		assert.ok(html.includes('Open Demo S1<'));
		assert.equal(html.includes('Open Demo S2<'), false);
		assert.equal(html.match(/>Skipped</g)?.length, 3);
		assert.equal(html.includes('type="checkbox"'), false);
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
		// Sixteen long names in one request still list.
		const names = Array.from({ length: 16 }, () => 'x'.repeat(80)).join(', ');
		const long = parseOpenRequests({ items: [{ type: 'setup', handle, project_id: null, project_name: names, subject: 'h', expires_at: '2026-12-14T10:00:00Z', created_at: '2026-12-13T10:00:00Z' }] });
		assert.equal(long?.length, 1);
	});
});

test("the assistant's request names the assistant, in every state", () =>
	checkAsked((over, form) => {
		const request = parseSetupRequest(page(over));
		assert.ok(request);
		return htmlOf({ view: setupView(request.state), request, message: null, after: null }, form);
	}));
