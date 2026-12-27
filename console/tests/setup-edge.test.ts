// Turning on a host's edge from a setup link (api-v1 v1.111, docs/spec-setup-edge-on.md): the page.
import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import { setupEffects, setupImpact } from '../src/lib/approval-effects.ts';
import { setupAfter } from '../src/lib/setup-after.ts';
import { edgeAddresses, edgeResult } from '../src/lib/setup-edge.ts';
import { startsTicked } from '../src/lib/setup-hosts.ts';
import { tickedSteps } from '../src/lib/setup-page.ts';
import { actingSteps, approveLabel, parseSetupRequest, rootSteps, setupTitle, waitingEdges, type SetupRequest } from '../src/lib/setup-request.ts';
import { setupStory } from '../src/lib/setup-story.ts';
import SetupPage from '../src/routes/setup/[id]/+page.svelte';
import { PROJECT, SHELL } from './harness.ts';

type Raw = Record<string, any>;
const ORG = '11111111-2222-4333-8444-555555555555';
const OTHER = '33333333-4444-4555-8666-777777777771';
const hostId = (n: number) => `22222222-3333-4444-8555-66666666666${n}`;
const route = (hostname: string, over: Raw = {}): Raw => ({ hostname, path_prefix: '/', project_id: PROJECT.id, project: 'Lab', entry: 'web', ...over });
const row = (step: string, detail: Raw, now: Raw = {}, over: Raw = {}): Raw => ({ step, state: 'proposed', error_code: null, message: null, detail, now: { can_run: true, ...now }, ...over });
const off = { enabled: false, status: 'off', detail: '' };
const edge = (now: Raw = {}, over: Raw = {}, state: Raw | null = off) =>
	row('host_edge', { edge: state }, { available: true, adds_policy: false, enabled: false, status: 'off', occupant: '', routes: [route('lab.example.com')], ...now }, over);
const needs = { available: false, adds_policy: true };
const line = { images: [], projects: [], edge: true };
const policy = (now: Raw = {}, over: Raw = {}) => row('host_policy', { project: null, images: [], edge: true }, { managed: true, adds: line, wide: [], ...now }, over);
const rootPolicy = () => policy({ can_run: false, managed: false, reason: 'root only', snippet: 'edge = true' });
const access = () => row('host_access', { level: 'deploy' }, { current_level: null });

function payload(steps: Raw[], over: Raw = {}): Raw {
	return {
		state: 'pending', org_id: ORG, org_name: 'Acme', project_id: PROJECT.id, project_name: 'Lab', project_slug: 'lab', projects: [{ key: 'lab', project_id: PROJECT.id, name: 'Lab', slug: 'lab' }],
		host: { id: hostId(1), name: 'us1', status: 'online', agent_version: '0.2.26' }, reason: 'Install test', created_at: '2026-12-26T21:54:00Z', expires_at: '2026-12-27T22:00:00Z', steps, ...over
	};
}
function request(steps: Raw[], over: Raw = {}): SetupRequest {
	const parsed = parseSetupRequest(payload(steps, over));
	assert.ok(parsed);
	return parsed;
}
const start = (r: SetupRequest) => Object.fromEntries(r.steps.map((step) => [step.id, startsTicked(step, r)]));
const say = (r: SetupRequest, ticked = start(r)) => {
	const acting = actingSteps(r, ticked);
	return [setupTitle(acting, r, rootSteps(r, ticked)), approveLabel(acting, r)];
};
const lit = (r: SetupRequest, ticked = start(r)) => {
	const impact = setupImpact(r, ticked);
	return impact && [impact.severity, impact.kind, impact.reason, Object.entries(impact.touches).filter(([, on]) => on).map(([touch]) => touch).join()];
};
const rows = (r: SetupRequest, ticked = start(r)) => setupEffects(r, ticked).map((effect) => [effect.headline, effect.detail]);
const html = (r: SetupRequest, more: Raw = {}) => render(SetupPage, { props: { data: { ...SHELL, view: 'form', request: r, message: null, ...more }, form: null } as never }).body;
const text = (body: string) => body.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();
const sent = (body: string) => [...body.matchAll(/<input[^>]*name="step"[^>]*>/g)].map((found) => /value="([^"]*)"/.exec(found[0])?.[1]);
const box = (body: string, id: string) => new RegExp(`<button[^>]*id="setup-step-${id}"[^>]*>`).exec(body)?.[0] ?? '';

const STARTS = 'Downloads and starts the Deploybot edge, a Caddy web server in the container deploybot-edge. It listens on ports 80 and 443 for the whole internet and gets certificates for the addresses below.';
const WHY = 'Starts a web server on a machine and opens it to the internet';

describe('the request', () => {
	test('an edge step that does not fit fails closed; a list that is not there is not read as empty', () => {
		const bad: Raw[] = [
			edge({}, {}, { enabled: true, status: 'on', detail: '' }), edge({}, {}, { status: 'off', detail: '' }), edge({ routes: 'x' }), edge({ routes: [route('LAB.example.com')] }),
			edge({ routes: [route('lab.example.com', { path_prefix: '/a b' })] }), edge({ routes: [route('lab.example.com', { project_id: 'x' })] }), edge({}, { id: `host_edge@${hostId(1)}`, host: hostId(1) })
		];
		for (const [n, step] of bad.entries()) assert.equal(parseSetupRequest(payload([step])), null, String(n));
		assert.equal(request([edge({ routes: null })]).steps[0].routes, null);
		assert.deepEqual(request([edge({ routes: [] })]).steps[0].routes, []);
	});

	test('the edge is posted last', () => {
		const form = new FormData();
		for (const id of ['host_edge', 'host_policy', 'host_access']) form.append('step', id);
		assert.deepEqual(tickedSteps(form), ['host_access', 'host_policy', 'host_edge']);
	});
});

describe('only the edge', () => {
	const r = request([edge()]);

	test('the title, the level, the rows and the button', () => {
		assert.deepEqual(say(r), ['Turn on the edge on host “us1”', 'Turn on the edge']);
		assert.deepEqual(lit(r), ['medium', 'Host edge', WHY, 'host_files,programs']);
		assert.deepEqual(rows(r), [
			['One edge switch', "The edge's switch for this host: on."],
			["The edge's own files", 'Its settings and certificates. The policy file (runner.toml) and its allow lists stay as they are.'],
			['Starts the edge', STARTS],
			['Until someone turns it off', "An organization owner or admin can undo it: the edge on the host's Policy tab."]
		]);
		assert.equal(setupAfter(r, start(r), { policy: null, projects: {} }, []), null);
		assert.equal(setupStory(r, start(r), 'pending', undefined).next, "The host's web addresses go live");
	});

	test('the page lists every address, and says what comes later', () => {
		const body = text(html(r));
		assert.match(body, /These addresses go live on host “us1” https:\/\/lab\.example\.com\/ project “Lab”, entry “web” Addresses added later for any project on this host go live without another approval\./);
		assert.match(text(html(request([edge({ routes: [] })]))), /No address is ready yet\. Addresses added later/);
		assert.match(text(html(request([edge({ routes: null })]))), /go live on host “us1” Could not be read Addresses added later/);
	});

	test('more than three addresses fold with their count and how many are of other projects', () => {
		const many = [1, 2, 3].map((n) => route(`a${n}.example.com`)).concat(route('blog.example.com', { project_id: OTHER, project: 'Blog' }));
		const folded = request([edge({ routes: many })]);
		assert.equal(edgeAddresses(folded, start(folded), true)[0].others, 1);
		assert.match(text(html(folded)), /Show all 4 addresses, 1 of other projects/);
		assert.match(text(html(request([edge({ routes: many.slice(0, 3).concat(route('a4.example.com')) })]))), /Show all 4 addresses https/);
	});

	test('a taken port: unticked, disabled, with the reason', () => {
		const taken = request([access(), edge({ can_run: false, reason: 'port 443 is used by a process outside Deploybot', occupant: 'port 443 is used by a process outside Deploybot' })]);
		assert.equal(start(taken).host_edge, false);
		const body = html(taken);
		assert.match(box(body, 'host_edge'), /disabled/);
		assert.match(box(body, 'host_edge'), /aria-checked="false"/);
		assert.match(text(body), /Can't run now: port 443 is used by a process outside Deploybot\./);
		assert.deepEqual(sent(body), ['host_access']);
		assert.doesNotMatch(text(body), /go live on host/);
	});
});

describe('the edge with the policy line it needs', () => {
	const r = request([policy(), edge(needs)]);

	test('one restart and one start, and nothing says that nothing is downloaded', () => {
		assert.deepEqual(say(r), ['2 changes for project “Lab” on host “us1”', 'Approve 2 changes']);
		assert.deepEqual(lit(r), ['medium', 'Setup, 2 changes', WHY, 'access,host_files,programs']);
		assert.deepEqual(rows(r).slice(1, 3), [
			['One addition to the policy file', "Adds to the allow lists in /etc/bot-agent/runner.toml: edge. Also the edge's own files (its settings and certificates)."],
			['Restarts bot-agent and starts the edge', `Deploybot's agent on the host restarts to read the file. Running containers keep running. ${STARTS}`]
		]);
	});

	test('without the policy line the edge is left out too', () => {
		const ticked = { ...start(r), host_policy: false };
		assert.deepEqual(actingSteps(r, ticked), []);
		assert.equal(setupImpact(r, ticked), null);
		// The host is offline: its policy cannot change, so the edge cannot start either.
		const offline = request([access(), policy({ can_run: false, reason: 'us1 is offline' }), edge(needs)]);
		const body = html(offline);
		assert.deepEqual(sent(body), ['host_access']);
		assert.match(box(body, 'host_edge'), /aria-checked="false"[^>]*disabled|disabled[^>]*aria-checked="false"/);
		assert.match(text(body), /Needs the policy change of this host, which is not ticked or cannot run/);
	});

	test('a switch that is on already: the policy row alone starts the edge, with the same level and list', () => {
		const on = request([policy({ edge_starts: true, routes: [route('lab.example.com')] })]);
		assert.deepEqual(lit(on), ['medium', 'Host policy', WHY, 'access,host_files,programs']);
		assert.equal(rows(on)[2][0], 'Restarts bot-agent and starts the edge');
		assert.match(rows(on)[2][1] ?? '', /Downloads and starts the Deploybot edge/);
		const body = text(html(on));
		assert.match(body, /The edge starts on this host, because its switch is already on\./);
		assert.match(body, /These addresses go live on host “us1” https:\/\/lab\.example\.com\//);
		// Allowed only: it does not start, and the page says so.
		const only = request([policy()]);
		assert.deepEqual(lit(only)?.slice(2), ['Changes what a machine allows', 'access,host_files']);
		assert.match(rows(only)[2][1] ?? '', /nothing is downloaded.*starts only if it is turned on/);
	});

	test("the host's root has to allow it: nothing starts now, and the edge stays on the link", () => {
		const root = request([rootPolicy(), edge({ available: false, can_run: false, reason: 'the host does not allow the edge' })]);
		const ticked = start(root);
		assert.deepEqual(actingSteps(root, ticked), []);
		assert.equal(waitingEdges(root, ticked).length, 1);
		assert.deepEqual(say(root), ['The root of host “us1” has to change its policy', 'Tell the agent']);
		assert.deepEqual(lit(root), ['medium', 'Host policy', 'Approve changes nothing on the machine. Its root has to add the lines', 'access,host_files,programs']);
		assert.match(rows(root)[2][1] ?? '', /starts no program\. On 1 host the edge starts only after its root allows it/);
		const body = html(root);
		assert.deepEqual(sent(body), ['host_policy', 'host_edge']);
		assert.match(text(body), /Not yet: the host's root has to allow the edge first/);

		// After Approve the lines are with the root, and only the edge is left.
		const left = request([{ ...rootPolicy(), state: 'needs_root' }, edge({ available: false, can_run: false, reason: 'x' }, { state: 'failed', message: 'the host does not allow the edge' })]);
		assert.deepEqual(sent(html(left)), ['host_edge']);
		assert.match(text(html(left)), /The root of host “us1” has to change its policy .*Turn on the edge Decline/);
		const allowed = request([{ ...rootPolicy(), state: 'needs_root' }, edge({}, { state: 'failed', message: 'x' })]);
		assert.deepEqual(say(allowed), ['Turn on the edge on host “us1”', 'Turn on the edge']);
	});
});

describe('after Approve', () => {
	const done = (state: Raw | null) => request([edge({}, { state: 'done' }, state)], { state: 'approved' });
	const shown = (state: Raw | null) => html(done(state), { view: 'approved' });

	test('what the edge does now; a wait can be read again, without a second approval', () => {
		const waiting = shown({ enabled: true, status: 'pending', detail: 'waiting for the host to load its new policy' });
		assert.match(text(waiting), /The edge is on, but the host has not started it yet\. waiting for the host to load its new policy Check again/);
		assert.deepEqual(sent(waiting), []);
		assert.match(text(waiting), /Addresses on host “us1” https:\/\/lab\.example\.com\//);
		const running = text(shown({ enabled: true, status: 'applied', detail: '' }));
		assert.match(running, /The edge is on and running\./);
		assert.doesNotMatch(running, /Check again/);
		assert.match(text(shown({ enabled: true, status: 'error', detail: 'port 443 is in use on the host' })), /the host could not start it\. port 443 is in use on the host Check again/);
		assert.match(text(shown(null)), /The state of the edge could not be read\. Check again/);
		assert.equal(edgeResult(request([edge()]).steps[0]), null);
	});
});

describe('several hosts', () => {
	const at = (n: number, step: Raw): Raw => ({ ...step, id: `${step.step}@${hostId(n)}`, host: hostId(n) });
	const host = (n: number, over: Raw = {}): Raw => ({ host_id: hostId(n), name: `arm-${n}`, asked_name: `arm-${n}`, status: 'online', agent_version: '0.2.26', projects: [], guarded: null, ...over });
	const hosts = (steps: Raw[], over: Raw[] = [host(1), host(2)]) => request(steps, { host: null, hosts: over });

	test('the edge alone names the hosts it starts on, with a list for each', () => {
		const r = hosts([at(1, edge()), at(2, edge({ routes: [] }))]);
		assert.deepEqual(say(r), ['Turn on the edge on 2 hosts', 'Turn on the edge on 2 hosts']);
		assert.equal(lit(r)?.[2], 'Starts a web server on 2 machines and opens them to the internet');
		assert.deepEqual(rows(r)[0], ['2 edge switches', 'Listed below.']);
		assert.equal(rows(r)[2][0], 'Starts the edge on 2 hosts');
		const body = text(html(r));
		assert.match(body, /go live on host “arm-1” .*go live on host “arm-2” No address is ready yet/);
	});

	test('a request for several projects with only the edge names the hosts, not zero projects', () => {
		const projects = ['lab', 'api'].map((slug) => ({ key: slug, project_id: null, name: slug, slug }));
		const ready = projects.map((project, n) => ({ ...project, project_id: n === 0 ? PROJECT.id : OTHER }));
		assert.equal(say(request([policy(), edge(needs)], { projects: ready }))[0], '2 changes on host “us1”');
		assert.equal(say(hosts([at(1, policy()), at(1, edge(needs)), at(2, edge())]))[0], '3 changes for project “Lab” on 2 hosts');
	});

	test('an offline host: its edge is tried again with its policy', () => {
		const r = hosts([at(1, policy({ can_run: false, reason: 'arm-1 is offline' })), at(1, edge(needs)), at(2, edge())], [host(1, { status: 'offline' }), host(2)]);
		assert.equal(actingSteps(r, start(r)).length, 3);
		assert.match(rows(r)[2][1] ?? '', /On 1 host the edge starts only when you try again\./);
		assert.match(text(html(r)), /This host is offline, so this change will not be done yet/);
		assert.deepEqual(actingSteps(r, { ...start(r), [`host_policy@${hostId(1)}`]: false }).map((step) => step.host), [hostId(2)]);
	});
});
