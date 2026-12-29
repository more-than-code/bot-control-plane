// One setup link for several hosts (api-v1 v1.105, docs/spec-setup-several-hosts.md): the page.
import assert from 'node:assert/strict';
import { after, describe, test } from 'node:test';
import { render } from 'svelte/server';
import { setupEffects, setupImpact } from '../src/lib/approval-effects.ts';
import { setupAfter, type SetupAfter } from '../src/lib/setup-after.ts';
import { hostFacts, passkeyCause, startsTicked, unlikeOthers } from '../src/lib/setup-hosts.ts';
import { load, tickedSteps } from '../src/lib/setup-page.ts';
import { actingSteps, approveLabel, isStepId, parseSetupRequest, rootSteps, setupTitle, type SetupRequest } from '../src/lib/setup-request.ts';
import { setupStory } from '../src/lib/setup-story.ts';
import SetupPage from '../src/routes/setup/[id]/+page.svelte';
import { envelope, fakeEvent, installFetch, PROJECT, SHELL, TOKEN, USER } from './harness.ts';

const ID = 'SeTuPrEqUeSt0123456789-_abcdefghijklmnopqrs';
const ORG = '11111111-2222-4333-8444-555555555555';
const savedFetch = globalThis.fetch;
const hostId = (n: number) => `22222222-3333-4444-8555-66666666666${n}`;
const used = (n: number, over: object = {}) => ({ project_id: `33333333-4444-4555-8666-77777777777${n}`, name: `web${n}`, level: 'deploy', protected: false, ...over });

type Raw = Record<string, any>;
const host = (n: number, over: Raw = {}): Raw => ({ host_id: hostId(n), name: `arm-${n}`, asked_name: `arm-${n}`, status: 'online', agent_version: '0.2.26', projects: [], guarded: null, ...over });
const step = (kind: string, n: number, detail: object, now: object, over: Raw = {}): Raw => ({
	id: `${kind}@${hostId(n)}`, step: kind, project: kind === 'host_policy' ? null : 'lab', host: hostId(n), state: 'proposed', error_code: null, message: null, detail, now: { can_run: true, ...now }, ...over
});
const access = (n: number, over: Raw = {}, level = 'deploy') => step('host_access', n, { level }, { current_level: null }, over);
const adds = { images: ['docker.io/library/nginx'], projects: ['lab'], edge: false };
const policy = (n: number, over: Raw = {}, more: object = {}) =>
	step('host_policy', n, { project: 'lab', images: adds.images, edge: false }, { managed: true, adds: { ...adds, ...more }, wide: [] }, over);
const rootPolicy = (n: number) => policy(n, { now: { can_run: false, managed: false, adds: null, wide: [], reason: 'root only', snippet: 'projects = ["lab"]' } });

function payload(hosts: Raw[], steps: Raw[], over: Raw = {}): Raw {
	return {
		state: 'pending', org_id: ORG, org_name: 'Acme', project_id: PROJECT.id, project_name: 'Lab', project_slug: 'lab', projects: [{ key: 'lab', project_id: PROJECT.id, name: 'Lab', slug: 'lab' }],
		host_id: null, host: null, hosts, reason: 'Install test', created_at: '2026-12-26T21:54:00Z', expires_at: '2026-12-27T22:00:00Z', steps, ...over
	};
}
function request(hosts: Raw[], steps: Raw[], over: Raw = {}): SetupRequest {
	const parsed = parseSetupRequest(payload(hosts, steps, over));
	assert.ok(parsed);
	return parsed;
}
const four = (change: Raw = {}, steps = [1, 2, 3, 4].map((n) => access(n))) => request([1, 2, 3, 4].map((n) => host(n, change[n])), steps);
const start = (r: SetupRequest) => Object.fromEntries(r.steps.map((item) => [item.id, startsTicked(item, r)]));
const say = (r: SetupRequest, ticked = start(r)) => {
	const acting = actingSteps(r, ticked);
	return [setupTitle(acting, r, rootSteps(r, ticked)), approveLabel(acting, r)];
};
const page = (r: SetupRequest, more: object = {}) => render(SetupPage, { props: { data: { ...SHELL, view: 'form', request: r, message: null, ...more }, form: null } as never }).body;
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();
const sent = (html: string) => [...html.matchAll(/<input[^>]*name="step"[^>]*>/g)].map((found) => /value="([^"]*)"/.exec(found[0])?.[1]);

describe('the request', () => {
	test('a page that does not fit together fails closed', () => {
		const good = () => payload([host(1), host(2)], [access(1), access(2)]);
		assert.ok(parseSetupRequest(good()));
		const bad = (change: (p: Raw) => void) => {
			const p = good();
			change(p);
			return parseSetupRequest(p);
		};
		const cases: Array<(p: Raw) => void> = [
			(p) => (p.hosts = [host(1)]),
			(p) => (p.hosts = [host(1), host(1)]),
			(p) => (p.hosts = Array.from({ length: 17 }, () => host(1))),
			(p) => (p.hosts[0].projects = undefined),
			(p) => (p.hosts[0].projects = [used(1, { level: 'root' })]),
			(p) => (p.hosts[0].asked_name = 7),
			(p) => (p.host = { id: hostId(1), name: 'arm-1', status: 'online', agent_version: '' }),
			(p) => (p.steps[0].host = hostId(2)),
			(p) => (p.steps[0].host = undefined),
			(p) => (p.steps[0] = access(3)),
			(p) => (p.steps[0] = { ...access(1), id: 'host_access', host: null }),
			(p) => (p.hosts = undefined)
		];
		for (const [n, change] of cases.entries()) assert.equal(bad(change), null, String(n));
	});

	test('approve posts ids with a host, and nothing else', () => {
		assert.equal(isStepId(`host_access:lab@${hostId(1)}`), true);
		for (const id of ['host_access@', 'host_access@arm-1', `drop@${hostId(1)}`, `host_access@${hostId(1)}x`]) assert.equal(isStepId(id), false, id);
		const form = new FormData();
		for (const id of [`host_policy@${hostId(1)}`, `host_access@${hostId(2)}`, 'create_project']) form.append('step', id);
		assert.deepEqual(tickedSteps(form), ['create_project', `host_access@${hostId(2)}`, `host_policy@${hostId(1)}`]);
	});
});

describe('the title and the button', () => {
	test('one kind of step names the act; a mix counts', () => {
		assert.deepEqual(say(four()), ['Let project “Lab” deploy to 4 hosts', 'Give Deploy access to 4 hosts']);
		assert.deepEqual(say(four({}, [1, 2, 3, 4].map((n) => access(n, {}, 'metrics')))), ['Let project “Lab” see 4 hosts', 'Give Metrics access to 4 hosts']);
		assert.deepEqual(say(four({}, [1, 2, 3, 4].map((n) => policy(n)))), ['Change the policy of 4 hosts', 'Change the policy of 4 hosts']);
		const both = four({}, [access(1), access(2), access(3), access(4), policy(1), policy(2), policy(3), policy(4)]);
		assert.deepEqual(say(both), ['8 changes for project “Lab” on 4 hosts', 'Approve 8 changes']);
	});

	test('they follow the ticks down to one host', () => {
		const r = four();
		const only = (...on: number[]) => say(r, Object.fromEntries(on.map((n) => [`host_access@${hostId(n)}`, true])));
		assert.deepEqual(only(2, 3), ['Let project “Lab” deploy to 2 hosts', 'Give Deploy access to 2 hosts']);
		assert.deepEqual(only(3), ['Let project “Lab” deploy to host “arm-3”', 'Give Deploy access']);
		assert.equal(only()[0], 'Nothing to approve');
	});

	test('several projects: every project on every host, or a count', () => {
		const projects = ['lab', 'shop'].map((slug) => ({ key: slug, project_id: null, name: slug, slug }));
		const steps = [1, 2].flatMap((n) => projects.map(({ slug }) => access(n, { id: `host_access:${slug}@${hostId(n)}`, project: slug })));
		const create = projects.map(({ slug }) => ({ id: `create_project:${slug}`, step: 'create_project', project: slug, state: 'already', detail: { slug }, now: {} }));
		const r = request([host(1), host(2)], [...create, ...steps], { project_id: null, project_name: '', projects: projects.map((p, n) => ({ ...p, project_id: used(n).project_id })) });
		assert.deepEqual(say(r), ['Let 2 projects deploy to 2 hosts', 'Give Deploy access to 2 hosts']);
		const left = { ...start(r), [`host_access:shop@${hostId(2)}`]: false };
		assert.deepEqual(say(r, left), ['3 changes for 2 projects on 2 hosts', 'Approve 3 changes']);
		const html = page(r);
		assert.equal(html.match(/data-setup-host=/g)?.length, 2);
		assert.equal(text(html).match(/Project “shop” \(shop\)/g)?.length, 3); // its create row, and one on each host
	});
});

describe('a host unlike the others', () => {
	test('a guarded host starts unticked and marked; ticking it names the cause of the passkey', () => {
		const r = four({ 4: { name: 'arm-prod', projects: [used(1, { name: 'Deploybot', protected: true })], guarded: 'Deploybot' } });
		assert.deepEqual(Object.values(start(r)), [true, true, true, false]);
		assert.equal(unlikeOthers(r.hosts[3], r), 'Runs the protected project “Deploybot”.');
		assert.deepEqual(say(r), ['Let project “Lab” deploy to 3 hosts', 'Give Deploy access to 3 hosts']);
		assert.equal(passkeyCause(actingSteps(r, start(r)), r), null);
		assert.equal(passkeyCause(r.steps, r), 'Host “arm-prod” runs the protected project “Deploybot”.');
		const html = page(r);
		assert.equal(html.match(/data-unlike=/g)?.length, 1);
		assert.deepEqual(sent(html), [1, 2, 3].map((n) => `host_access@${hostId(n)}`));
		assert.equal(html.includes('data-passkey-cause'), false);
		assert.match(text(html), /Used by: “Deploybot” \(Deploy, protected\)\./);
		assert.match(text(html), /Everyone in project “Lab”, on 3 hosts\./);
	});

	test('a used host among at least two empty ones starts unticked; among one it does not', () => {
		const busy = { projects: [used(1), used(2, { level: 'metrics' })] };
		const r = four({ 2: busy });
		assert.deepEqual(Object.values(start(r)), [true, false, true, true]);
		assert.equal(unlikeOthers(r.hosts[1], r), 'Already used by 2 other projects, unlike other hosts here.');
		assert.deepEqual(hostFacts(r.hosts[1]), ['Status: online.', 'Used by: “web1” (Deploy), “web2” (Metrics).']);
		assert.deepEqual(Object.values(start(four({ 1: busy, 2: busy, 3: busy }))), [true, true, true, true]);
		// The request's own project is not another one.
		assert.deepEqual(Object.values(start(four({ 2: { projects: [used(1, { project_id: PROJECT.id })] } }))), [true, true, true, true]);
	});

	test("its lines for the host's root are left out with it, and have a box", () => {
		const r = request([host(1), host(2, { guarded: 'Deploybot' })], [rootPolicy(1), rootPolicy(2)]);
		assert.deepEqual(Object.values(start(r)), [true, false]);
		assert.deepEqual(say(r), ['The root of host “arm-1” has to change its policy', 'Tell the agent']);
		const html = page(r);
		assert.deepEqual(sent(html), [`host_policy@${hostId(1)}`]);
		assert.equal(html.match(/role="checkbox"/g)?.length, 2);
	});
});

describe('what the page says about each host', () => {
	test('a new name, the status, and a host that is gone', () => {
		const r = four(
			{ 1: { name: 'arm-prod', asked_name: 'arm-1' }, 2: { status: 'asleep' }, 3: { status: 'removed' } },
			[access(1), access(2), access(3, { now: { can_run: false, reason: 'this host was removed' } }), access(4)]
		);
		assert.deepEqual(r.hosts.map(hostFacts), [
			['Was “arm-1” when the agent asked.', 'Status: online.', 'No project uses it yet.'],
			['Status: asleep.', 'No project uses it yet.'],
			['Removed from the organization.'],
			['Status: online.', 'No project uses it yet.']
		]);
		const html = text(page(r));
		assert.match(html, /Can't run now: this host was removed\./);
		assert.match(html, /Host “arm-prod”/);
		// Nothing is folded: every host is a row.
		assert.equal(page(r).includes('<details'), false);
	});

	test('a misleading name reads as a name', () => {
		const html = text(page(four({ 1: { name: 'all test hosts\u202E' } })));
		assert.match(html, /Host “all test hostsU\+202E”/);
	});
});

describe('the level and the rows', () => {
	const rows = (r: SetupRequest, ticked = start(r)) => setupEffects(r, ticked).map((row) => [row.headline, row.detail]);

	test('power is counted per host, and so are the policy files and the edge', () => {
		assert.equal(setupImpact(four(), start(four()))?.reason, 'Gives a project power on 4 machines');
		const r = request([host(1), host(2), host(3)], [access(1), access(2), access(3), policy(1, {}, { edge: true }), policy(2, {}, { edge: true }), rootPolicy(3)]);
		assert.equal(setupImpact(r, start(r))?.reason, 'Gives a project power on machines and changes 2 policy files');
		const [changes, writes, starts, lasts] = rows(r);
		assert.equal(changes[0], '3 permissions');
		assert.match(String(changes[1]), /^Listed below\. With Deploy access, members and their AI agents can deploy/);
		assert.equal(writes[0], '6 additions to 2 policy files');
		assert.match(String(writes[1]), /On 1 more host, only the root can add the lines/);
		assert.equal(starts[0], 'Restarts bot-agent on 2 hosts');
		assert.match(String(starts[1]), /becomes allowed on 2 hosts\. It starts only where it is turned on/);
		assert.match(String(lasts[1]), /Lines the host's root adds stay/);
	});

	test('one host left reads as a request for one', () => {
		const r = four();
		const one = { [`host_access@${hostId(2)}`]: true };
		assert.equal(setupImpact(r, one)?.reason, 'Gives a project power on a machine');
		assert.match(String(rows(r, one)[0][1]), /Project “Lab” gets Deploy access to host “arm-2”/);
	});
});

describe('after that, and the story', () => {
	const now = Date.parse('2026-12-26T22:00:00Z');
	const facts = (hosts: SetupAfter['hosts']): SetupAfter => ({ policy: null, hosts, projects: { [PROJECT.id]: { members: 2, entries: [] } } });
	const allows = (...projects: string[]) => ({ managed: true, images: ['docker.io/library/*'], projects });
	const each = (make: (n: number) => ReturnType<typeof allows> | null) => Object.fromEntries([1, 2, 3, 4].map((n) => [hostId(n), make(n)]));

	test('it counts the hosts and names the ones that refuse', () => {
		const r = four();
		const all = setupAfter(r, start(r), facts(each(() => allows('lab'))), [], now);
		assert.deepEqual(all?.rows.map((row) => row.key), ['run', 'who', 'catalog', 'images']);
		assert.equal(all?.rows[0].label, 'Run its catalog on these 4 hosts:');
		assert.equal(all?.rows[3].label, 'Images each of these hosts allows:');
		const some = setupAfter(r, start(r), facts(each((n) => allows(n < 3 ? 'lab' : 'other'))), [], now);
		assert.match(some?.rows.find((row) => row.key === 'blocked')?.text ?? '', /^hosts “arm-3”, “arm-4” do not allow this yet/);
		// Hosts that differ: a line each, behind one line when there are more than three.
		const mixed = setupAfter(r, start(r), facts(each((n) => (n === 1 ? null : allows('lab')))), [], now);
		assert.equal(mixed?.images.length, 4);
		assert.equal(mixed?.images[0].text, 'Could not be read');
	});

	test('it says what is possible, and only when that is known', () => {
		const r = four();
		const next = (given: SetupAfter | undefined, ticked = start(r)) => setupStory(r, ticked, 'pending', given, now).next;
		assert.equal(next(facts(each(() => allows('lab')))), 'The project can deploy to 4 hosts');
		assert.equal(next(facts(each((n) => allows(n === 1 ? 'x' : 'lab')))), 'The project has Deploy access, but not every host allows it yet');
		assert.equal(next(facts(each((n) => (n === 1 ? null : allows('lab'))))), 'The project has Deploy access to 4 hosts');
		// One host ticked: its own policy counts.
		assert.equal(next(facts(each((n) => allows(n === 1 ? 'x' : 'lab'))), { [`host_access@${hostId(2)}`]: true }), 'The project can deploy here');
	});
});

describe('another try', () => {
	const failed = { state: 'failed', error_code: 'host_offline', message: 'the host is offline' };
	const offline = { can_run: false, reason: 'arm-2 is offline', managed: true, adds, wide: [] };

	test('what is left stays ticked, also on a host that is still offline, and the button counts it', () => {
		const r = request(
			[host(1), host(2, { status: 'offline' }), host(3, { guarded: 'Deploybot' }), host(4)],
			[policy(1, { state: 'done' }), policy(2, { ...failed, now: offline }), policy(3, failed), policy(4, { state: 'skipped' })]
		);
		assert.deepEqual(Object.values(start(r)), [false, true, true, false]);
		assert.deepEqual(say(r), ['Change the policy of 2 hosts', 'Try the remaining 2 again']);
		const html = page(r);
		assert.deepEqual(sent(html), [2, 3].map((n) => `host_policy@${hostId(n)}`));
		assert.match(text(html), /Some changes did not run\./);
		assert.match(text(html), /Not done yet: this host is still offline\. When it is back, open this link and try again/);
		assert.match(text(html), /Failed: the host is offline/);
		assert.match(text(html), /Approve asks for your passkey\. Host “arm-3” runs the protected project “Deploybot”\./);
	});

	test('a host that is gone is not tried again', () => {
		const r = request([host(1), host(2, { status: 'removed' })], [access(1, { state: 'done' }), access(2, { ...failed, now: { can_run: false, reason: 'this host was removed' } })]);
		assert.deepEqual(Object.values(start(r)), [false, false]);
		assert.deepEqual(sent(page(r)), []);
	});

	test('an offline host starts ticked, says it is not done, and stays on the link', () => {
		const r = request([host(1), host(2, { status: 'offline' }), host(3)], [access(1), access(2), access(3), policy(1), policy(2, { now: offline }), policy(3)]);
		assert.ok(Object.values(start(r)).every(Boolean));
		assert.deepEqual(say(r), ['6 changes for project “Lab” on 3 hosts', 'Approve 6 changes']);
		const html = page(r);
		assert.equal(sent(html).length, 6);
		assert.equal(html.match(/data-waits=/g)?.length, 1);
		assert.match(text(html), /This host is offline, so this change will not be done yet\. Approve keeps it on this link/);
		assert.match(text(html), /1 host is offline: its file changes only when you try again\./);
		// Until then that host refuses the deploy.
		const none = { managed: true, images: [], projects: [] };
		const facts: SetupAfter = { policy: null, hosts: Object.fromEntries([1, 2, 3].map((n) => [hostId(n), none])), projects: {} };
		assert.match(setupAfter(r, start(r), facts, [])?.rows.find((row) => row.key === 'blocked')?.text ?? '', /“arm-2”/);
		assert.equal(setupStory(r, start(r), 'pending', facts).next, 'The project has Deploy access, but not every host allows it yet');
		// Unticked, it says only why it cannot run.
		const left = request([host(1), host(2, { status: 'asleep', guarded: 'Deploybot' })], [policy(1), policy(2, { now: offline })]);
		assert.deepEqual(Object.values(start(left)), [true, false]);
		assert.match(text(page(left)), /Can't run now: arm-2 is offline\./);
	});

	test('a host that cannot change for another reason starts unticked and disabled', () => {
		const r = request([host(1), host(2)], [policy(1), policy(2, { now: { ...offline, reason: 'a policy change on arm-2 is running' } })]);
		assert.deepEqual(Object.values(start(r)), [true, false]);
		assert.match(page(r), /disabled/);
	});
});

describe('the load and the end', () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});

	test('it reads the policy of every host that is still there', async () => {
		const asked: string[] = [];
		installFetch((call) => {
			const path = call.url.pathname;
			if (path.endsWith('/page')) return envelope(payload([host(1), host(2), host(3, { status: 'removed' })], [access(1), access(2), access(3)]));
			if (path.endsWith('/policy')) {
				asked.push(path);
				return path.includes(hostId(1)) ? envelope({ managed: true, policy_hash: null, edge: false, images: [], projects: ['lab'], apply: null }) : envelope(null, 500, 'error', 'down');
			}
			return envelope({ items: [], next_cursor: null });
		});
		const event = fakeEvent({ url: `http://console.example/setup/${ID}`, session: TOKEN, user: USER, projects: [PROJECT], params: { id: ID } });
		const loaded = (await load(event.event as never)) as { after?: SetupAfter };
		assert.deepEqual(asked.sort(), [1, 2].map((n) => `/v1/orgs/${ORG}/hosts/${hostId(n)}/policy`));
		assert.deepEqual(Object.keys(loaded.after?.hosts ?? {}), [hostId(1), hostId(2)]);
		assert.equal(loaded.after?.hosts?.[hostId(2)], null);
	});

	test('once approved it links the hosts that changed', () => {
		const r = request([host(1), host(2)], [access(1, { state: 'done' }), access(2, { state: 'skipped' })], { state: 'approved' });
		const html = page(r, { view: 'approved' });
		assert.ok(html.includes(`href="/hosts/${hostId(1)}"`));
		assert.equal(html.includes(`href="/hosts/${hostId(2)}"`), false);
		assert.match(text(html), /Let project “Lab” deploy to host “arm-1”/);
	});
});
