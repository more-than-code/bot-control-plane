// What an approval changes, writes and starts (docs/spec-approval-effects.md): the setup page.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, describe, test } from 'node:test';
import { isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { setupEffects, setupImpact } from '../src/lib/approval-effects.ts';
import { visibleName } from '../src/lib/request-shape.ts';
import { setupAfter, type SetupAfter } from '../src/lib/setup-after.ts';
import { setupStory, type SetupStatus } from '../src/lib/setup-story.ts';
import { load } from '../src/lib/setup-page.ts';
import { actingSteps, approveLabel, parseSetupRequest, SETUP_STEPS, settledSteps, setupTitle, tickedAtLoad, type SetupRequest } from '../src/lib/setup-request.ts';
import SetupPage from '../src/routes/setup/[id]/+page.svelte';
import { envelope, fakeEvent, inFull, installFetch, PROJECT, SHELL, TOKEN, USER } from './harness.ts';

const ORG = '11111111-2222-4333-8444-555555555555';
const HOST = '22222222-3333-4444-8555-666666666666';
const AT = '2026-12-27T21:00:00Z';
const ID = 'SeTuPrEqUeSt0123456789-_abcdefghijklmnopqrs';
const savedFetch = globalThis.fetch;

const row = (step: string, detail: object, now: object = {}, over: object = {}) => ({ step, state: 'proposed', error_code: null, message: null, detail, now: { can_run: true, ...now }, ...over });
const create = row('create_project', { slug: 'lab' });
const access = (level: string, now: object = { current_level: null }) => row('host_access', { level }, now);
const domain = (rows: object[] = []) => row('domain', { domain_id: 'd', pattern: 'ops' }, { domain: 'example.com', name: 'ops.example.com', rows });
const policy = (adds: object | null = { images: ['ghcr.io/acme/web'], projects: ['lab'], edge: false }, over: object = {}) =>
	row('host_policy', { project: 'lab', images: ['ghcr.io/acme/web'], edge: false }, { managed: true, adds, wide: [], ...over });
const root = policy(null, { can_run: false, managed: false, reason: 'root only', snippet: 'projects = ["lab"]' });

function payload(steps: object[], over: Record<string, unknown> = {}): Record<string, unknown> {
	return {
		state: 'pending', org_id: ORG, org_name: 'Acme', project_id: PROJECT.id, project_name: 'Lab', project_slug: 'lab',
		host: { id: HOST, name: 'us1', status: 'online', agent_version: '0.2.26' }, reason: 'Install test', expires_at: AT, steps, ...over
	};
}
function request(steps: object[], over: Record<string, unknown> = {}): SetupRequest {
	const parsed = parseSetupRequest(payload(steps, over));
	assert.ok(parsed);
	return parsed;
}
const all = (r: SetupRequest) => Object.fromEntries(r.steps.map((step) => [step.id, tickedAtLoad(step)]));
const lit = (r: SetupRequest, ticked = all(r)) => {
	const impact = setupImpact(r, ticked);
	return impact && [impact.severity, impact.kind, impact.reason, Object.entries(impact.touches).filter(([, on]) => on).map(([touch]) => touch).join()];
};
const rows = (r: SetupRequest, ticked = all(r)) => setupEffects(r, ticked).map((effect) => [effect.headline, effect.detail]);
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/&quot;/g, '"').replace(/\s+/g, ' ').trim();
const page = (r: SetupRequest, more: object = {}) => render(SetupPage, { props: { data: { ...SHELL, view: 'form', request: r, message: null, ...more }, form: null } as never }).body;

describe('the level and what it touches', () => {
	test("the page knows exactly the API's step kinds", () => {
		const go = readFileSync(new URL('../../api/internal/store/setup_requests.go', import.meta.url), 'utf8');
		const order = go.match(/SetupStepOrder = \[\]string\{([^}]+)\}/)?.[1].split(',').map((name) => name.trim()) ?? [];
		const kinds = order.map((name) => go.match(new RegExp(`\\b${name}\\s*=\\s*"([a-z_]+)"`))?.[1]);
		assert.deepEqual(kinds, [...SETUP_STEPS]);
	});

	test('each kind has the approved level and touches', () => {
		assert.deepEqual(lit(request([create], { project_id: null })), ['low', 'New project', 'Only records change. Nothing changes on a machine', 'access']);
		assert.deepEqual(lit(request([access('metrics')])), ['low', 'Permission', 'Lets a project see a machine', 'access']);
		assert.deepEqual(lit(request([access('deploy')])), ['medium', 'Permission', 'Gives a project power on a machine', 'access']);
		assert.deepEqual(lit(request([domain()])), ['medium', 'Domain name', 'Lets a project use a public name', 'access']);
		assert.deepEqual(lit(request([policy()])), ['medium', 'Host policy', 'Changes what a machine allows', 'access,host_files']);
	});

	test('several steps take the highest level and all they touch, and follow the ticks', () => {
		const r = request([create, access('metrics'), policy()], { project_id: null });
		assert.deepEqual(lit(r), ['medium', 'Setup, 3 changes', 'Changes what a machine allows', 'access,host_files']);
		assert.deepEqual(lit(r, { ...all(r), host_policy: false }), ['low', 'Setup, 2 changes', 'Lets a project see a machine', 'access']);
		assert.equal(lit(r, {}), null);
		assert.equal(lit(request([access('deploy'), policy()]))?.[2], "Gives a project power on a machine and changes the machine's policy file");
	});

	test("lines only the host's root can add still count", () => {
		const r = request([access('metrics'), root]);
		assert.deepEqual(lit(r), ['medium', 'Permission', 'Approve changes nothing on the machine. Its root has to add the lines', 'access,host_files']);
		assert.deepEqual(lit(r, {}), ['medium', 'Host policy', 'Approve changes nothing on the machine. Its root has to add the lines', 'access,host_files']);
	});
});

describe('the title, the rows and the button', () => {
	test('Deploy access only: one permission, and nothing on the host', () => {
		const r = request([access('deploy')]);
		assert.equal(setupTitle(r.steps, r), 'Let project “Lab” deploy to host “us1”');
		assert.equal(approveLabel(r.steps), 'Give Deploy access');
		assert.deepEqual(rows(r), [
			['One permission', 'Project “Lab” gets Deploy access to host “us1”. Now: no access. With Deploy access, members and their AI agents can deploy, restart, stop and remove the project\'s containers there, and read their logs.'],
			[null, 'The policy file (runner.toml) and its allow lists stay as they are.'],
			[null, 'Approve downloads nothing and starts no program.'],
			['Until someone removes it', "An organization owner or admin can undo it: access on the host's Policy tab."]
		]);
	});

	test('Metrics access says what can be read', () => {
		const r = request([access('metrics')]);
		assert.match(rows(r)[0][1] ?? '', /charts and its process list with command lines, which can hold secrets/);
		assert.equal(approveLabel(r.steps), 'Give Metrics access');
	});

	test('a policy step shows its lines and the restart; the edge says when it starts', () => {
		const [changes, writes, starts] = rows(request([policy()]));
		assert.equal(changes[0], null);
		assert.deepEqual(writes, ['2 additions to the policy file', 'Adds to the allow lists in /etc/bot-agent/runner.toml: project lab, image ghcr.io/acme/web.']);
		assert.equal(starts[0], 'Restarts bot-agent');
		assert.doesNotMatch(starts[1] ?? '', /edge/);
		assert.match(rows(request([policy({ images: [], projects: [], edge: true })]))[2][1] ?? '', /edge.*starts only if it is turned on/);
		// Nothing left to add: no write and no restart.
		assert.deepEqual(rows(request([policy({ images: [], projects: [], edge: false })])).slice(1, 3).map((r) => r[0]), [null, null]);
		assert.deepEqual(rows(request([root]))[1], ["Lines only the host's root can add", 'Approve does not write them. The lines are below.']);
	});

	test('the title, the rows and the button change with the ticks', () => {
		const r = request([create, access('deploy'), domain(), policy()], { project_id: null });
		const say = (ticked: Record<string, boolean>) => {
			const steps = actingSteps(r, ticked);
			return [setupTitle(steps, r), approveLabel(steps), rows(r, ticked)[0][0]];
		};
		assert.deepEqual(say(all(r)), ['4 changes for project “Lab” on host “us1”', 'Approve 4 changes', 'One new project, one permission, one domain name']);
		assert.deepEqual(say({ ...all(r), domain: false }), ['3 changes for project “Lab” on host “us1”', 'Approve 3 changes', 'One new project, one permission']);
		// With no project the other steps wait, so nothing is left.
		assert.equal(say({ ...all(r), create_project: false })[0], 'Nothing to approve');
		assert.deepEqual(say({ create_project: true }).slice(0, 2), ['Create project “Lab” in organization “Acme”', 'Create project']);
	});

	test("only the root's lines: the title does not claim a change", () => {
		const r = request([root]);
		assert.equal(setupTitle([], r), 'The root of host “us1” has to change its policy');
		assert.equal(approveLabel([]), 'Tell the agent');
	});

	test('another project with the same name is said', () => {
		const r = request([domain([{ project_name: 'Site', pattern: 'ops' }, { project_name: 'Blog', pattern: 'blog' }])]);
		assert.match(rows(r)[0][1] ?? '', /^Project “Site” already has this name too\./);
		assert.doesNotMatch(rows(r)[0][1] ?? '', /Blog/);
	});

	test('a request that is over is titled by what ran', () => {
		const r = request([{ ...access('deploy'), state: 'done' }, { ...domain(), state: 'skipped' }], { state: 'approved' });
		assert.equal(setupTitle(settledSteps(r), r), 'Let project “Lab” deploy to host “us1”');
		assert.equal(settledSteps(request([access('deploy'), domain()], { state: 'declined' })).length, 2);
	});
});

describe('names somebody chose', () => {
	test('a hidden or direction-changing character shows as its code; an emoji and other scripts stay', () => {
		assert.equal(visibleName('a\u202Eb\u200Bc\n'), 'aU+202EbU+200BcU+000A');
		assert.equal(visibleName('👩‍🔧 専案 é'), '👩‍🔧 専案 é');
		assert.equal(visibleName('x\u200Dy'), 'xU+200Dy');
		assert.equal([...visibleName('é'.repeat(200))].length, 81);
	});

	test('a misleading name still reads as a name, everywhere', () => {
		const r = request([access('deploy')], { project_name: 'Read-only\u202E check' });
		const html = page(r);
		assert.equal(html.includes('\u202E'), false);
		assert.match(html, /Let project “Read-onlyU\+202E check” deploy to host “us1”/);
	});

	test('a name cannot close the quotation marks around it', () => {
		const project_name = 'Lab” see host “us1”. This does not let project “Lab';
		const html = page(request([access('deploy')], { project_name }));
		assert.match(html, /Let project “LabU\+201D see host U\+201Cus1U\+201D\. This does not let project U\+201CLab” deploy to host “us1”/);
		assert.equal(html.includes(project_name), false);
		for (const mark of '"“”„‟«»「」『』｢｣〝〞〟＂″') assert.match(visibleName(mark), /^U\+[0-9A-F]{4}$/, mark);
		assert.equal(visibleName('Joe’s lab (test)'), 'Joe’s lab (test)');
	});

	test('an access level the page has no words for fails closed', () => {
		for (const level of ['admin', 'none', undefined]) assert.equal(parseSetupRequest(payload([row('host_access', { level })])), null);
	});
});

describe('after that', () => {
	const known = [{ id: PROJECT.id, created_at: '2026-12-26T21:54:00Z' }];
	const now = Date.parse('2026-12-26T22:00:00Z');
	const facts = (over: Partial<SetupAfter> = {}): SetupAfter => ({
		policy: { managed: true, images: ['docker.io/library/*'], projects: ['lab'] },
		projects: { [PROJECT.id]: { members: 2, entries: [{ name: 'web', image: 'docker.io/library/nginx:1.27' }] } },
		...over
	});
	const say = (r: SetupRequest, given = facts(), ticked = all(r)) => {
		const found = setupAfter(r, ticked, given, known, now);
		return found && Object.fromEntries(found.rows.map((line) => [line.key, [line.text, ...(line.code ?? []), line.then].filter(Boolean).join(' ')]));
	};

	test('Deploy access: what, who, the catalog, the images, and how new the project is', () => {
		const r = request([access('deploy')]);
		assert.equal(setupAfter(r, all(r), facts(), known, now)?.title, 'After that, project “Lab” can');
		const lines = say(r);
		assert.deepEqual(Object.keys(lines ?? {}), ['run', 'who', 'catalog', 'created', 'images']);
		assert.match(lines?.who ?? '', /^its 2 members/);
		assert.equal(lines?.catalog, '1 entry. Its owners and admins can add more. “web”, image docker.io/library/nginx:1.27');
		assert.equal(lines?.images, 'docker.io/library/* The host refuses every other image.');
		assert.equal(lines?.created, 'created 6 min ago.');
	});

	test('a fact that could not be read says so', () => {
		const lines = say(request([access('deploy')]), { policy: null, projects: { [PROJECT.id]: { members: null, entries: null } } });
		assert.deepEqual([lines?.who, lines?.catalog, lines?.images], ['Could not be read', 'Could not be read', 'Could not be read']);
		// Images the root keeps to itself are unknown, not none.
		assert.match(say(request([access('deploy')]), facts({ policy: { managed: false, images: null, projects: ['lab'] } }))?.images ?? '', /^Could not be read\. Only the host's root/);
	});

	test('a host that does not allow the project says so, until a ticked policy step adds it', () => {
		const closed = facts({ policy: { managed: true, images: [], projects: ['other'] } });
		assert.match(say(request([access('deploy')]), closed)?.blocked ?? '', /does not allow project “Lab” yet.*Policy tab/);
		const both = request([access('deploy'), policy()]);
		const lines = say(both, closed);
		assert.equal(lines?.blocked, undefined);
		assert.equal(lines?.images, 'ghcr.io/acme/web (new) The host refuses every other image.');
		assert.ok(say(both, closed, { ...all(both), host_policy: false })?.blocked);
	});

	test('a new project, Metrics only, a domain, several projects, and nothing ticked', () => {
		const fresh = request([create, access('metrics'), domain()], { project_id: null });
		const lines = say(fresh);
		assert.deepEqual(Object.keys(lines ?? {}), ['see', 'serve', 'who']);
		assert.match(lines?.who ?? '', /^you, as its first member/);
		assert.equal(lines?.serve, 'public addresses at ops.example.com.');
		assert.equal(say(request([create], { project_id: null })), null);
		assert.equal(say(fresh, facts(), {}), null);

		const several = request(
			['lab', 'new'].map((slug) => ({ ...access('deploy'), id: `host_access:${slug}`, project: slug })).concat([{ ...create, id: 'create_project:new', project: 'new' } as never]),
			{ projects: [{ project_id: PROJECT.id, name: 'Lab', slug: 'lab' }, { project_id: null, name: 'New', slug: 'new' }] }
		);
		const each = say(several);
		assert.equal(each?.['project:lab'], '2 members, 1 catalog entry.');
		assert.match(each?.['project:new'] ?? '', /^new, with you as its first member/);
		assert.match(each?.blocked ?? '', /“New”/);

		const slugs = ['a', 'b', 'c', 'd'];
		const many = request(slugs.map((slug) => ({ ...access('deploy'), id: `host_access:${slug}`, project: slug })), { projects: slugs.map((slug, n) => ({ project_id: PROJECT.id.slice(0, -1) + n, name: slug, slug })) });
		const found = setupAfter(many, all(many), facts({ policy: { managed: true, images: [], projects: ['other'] } }), []);
		assert.deepEqual(found?.rows.map((row) => row.key), ['run', 'blocked', 'images']);
		assert.match(found?.rows[1].text ?? '', /^this host allows none of these projects yet/);
		assert.equal(found?.each.length, 4);
		assert.equal(setupImpact(many, all(many))?.reason, 'Gives 4 projects power on a machine');
	});
});

describe('the whole story', () => {
	const now = Date.parse('2026-12-26T22:00:00Z');
	const asked = { created_at: '2026-12-26T21:54:00Z' };
	const allows = (...projects: string[]): SetupAfter => ({ policy: { managed: true, images: [], projects }, projects: {} });
	const say = (r: SetupRequest, status: SetupStatus = 'pending', given: SetupAfter | undefined = allows('lab'), ticked = all(r)) => {
		const story = setupStory(r, ticked, status, given, now);
		return [story.asked, story.act, story.next];
	};

	test('who asked, what is approved and what it makes possible, following the ticks', () => {
		assert.deepEqual(say(request([access('deploy')], asked)), ['An AI agent asked, 6 min ago', '1 permission', 'The project can deploy here']);
		const four = request([create, access('deploy'), domain(), policy()], { project_id: null, ...asked });
		assert.deepEqual(say(four).slice(1), ['4 changes', 'The project can deploy here']);
		assert.equal(say(request([access('deploy'), domain()]))[1], '1 permission, 1 domain name');
		assert.deepEqual(say(four, 'pending', allows(), { create_project: true }).slice(1), ['1 new project', null]);
		assert.deepEqual(say(four, 'pending', allows(), {}).slice(1), ['Nothing is ticked', null]);
		assert.equal(say(request([access('metrics')]))[2], "The project can see this host's charts and processes");
		assert.equal(say(request([domain()]))[2], 'The project can use the domain name');
		assert.deepEqual(say(request([root])).slice(1), ['Nothing on the host changes', null]);
		assert.equal(say(request([access('deploy')], { created_at: 'soon' }))[0], 'An AI agent asked');
	});

	test('it never says a project can deploy where the host refuses it, or where that is not known', () => {
		const r = request([access('deploy')]);
		assert.equal(say(r, 'pending', allows('other'))[2], 'The project has Deploy access, but the host does not allow it yet');
		assert.equal(say(r, 'pending', { policy: null, projects: {} })[2], 'The project has Deploy access');
		// A ticked policy step adds the project; unticked, it does not.
		const both = request([access('deploy'), policy()]);
		assert.equal(say(both, 'pending', allows())[2], 'The project can deploy here');
		assert.match(say(both, 'pending', allows(), { ...all(both), host_policy: false })[2] ?? '', /does not allow it yet/);
	});

	test('after the answer it tells what ran, not what was asked for', () => {
		const r = request([{ ...access('deploy'), state: 'done' }, { ...domain(), state: 'skipped' }], { state: 'approved' });
		assert.deepEqual(say(r, 'approved').slice(1), ['You approved: 1 permission', 'The project can deploy here']);
		const none = request([{ ...access('deploy'), state: 'skipped' }], { state: 'approved' });
		assert.deepEqual(say(none, 'approved').slice(1), ['Nothing changed', null]);
		// The strip marks the last one "Not possible", whatever the host allows.
		assert.deepEqual(say(request([access('deploy')]), 'declined', undefined).slice(1), ['Nothing changed', 'The project can deploy here']);
		assert.equal(say(request([access('deploy')]), 'expired', allows())[2], 'The project can deploy here');
	});

	const marks = (html: string) => [...html.matchAll(/data-step="(\w+)" data-mark="(\w+)"/g)].map((found) => `${found[1]} ${found[2]}`);

	test('the strip stays on the page in its new state; records alone and no note draw none', () => {
		const r = request([access('deploy')]);
		assert.deepEqual(marks(inFull(() => page(r, { after: allows('lab') }))), ['asked done', 'act waiting', 'next locked', 'claim locked']);
		const done = request([{ ...access('deploy'), state: 'done' }], { state: 'approved' });
		const html = page(done, { view: 'approved', after: allows('lab') });
		assert.deepEqual(marks(html), ['asked done', 'act done', 'next done', 'claim open']);
		assert.match(html, /Deploybot starts nothing by itself\./);
		assert.deepEqual(marks(page(request([access('deploy')], { state: 'expired' }), { view: 'expired' })), ['asked done', 'act stopped', 'next impossible']);
		assert.deepEqual(marks(inFull(() => page(request([create], { project_id: null, reason: '' })))), []);
	});
});

describe('the page', () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});

	test('one step: the parts in the approved order, no checkbox, and the note only in its own section', () => {
		const html = inFull(() => page(request([access('deploy')]), { after: { policy: null, projects: {} } }));
		const order = ['approval-level', 'approval-who', 'approval-touches', 'approval-story', 'approval-effects', 'id="setup-after"', 'approval-claim', '?/approve'].map((part) => html.indexOf(part));
		assert.ok(order.every((at, index) => at > 0 && (index === 0 || at > order[index - 1])), String(order));
		assert.equal(html.includes('role="checkbox"'), false);
		assert.equal(html.match(/data-touch=/g)?.length, 5);
		assert.equal(html.match(/data-effect=/g)?.length, 4);
		// The story quotes it, dashed; the whole note stands in its own section.
		assert.equal(html.match(/Install test/g)?.length, 2);
		assert.match(html, /data-step="claim"[\s\S]*border-dashed[\s\S]*Install test/);
		assert.match(text(html), /This link works until 27 Dec 2026/);
		assert.match(html, /Give Deploy access</);
		assert.match(text(inFull(() => page(request([access('deploy')], { reason: '' })))), /No reason was given/);
	});

	test('a single step that cannot run says why and offers nothing to approve', () => {
		const html = page(request([access('deploy', { can_run: false, reason: 'us1 was removed' })]));
		assert.match(html, /Nothing to approve/);
		assert.match(html, /Can't run now: us1 was removed\./);
		assert.match(html, /<button(?=[^>]*type="submit")(?=[^>]*\sdisabled)[^>]*>(?:<!--[^>]*-->)*Approve</);
		assert.equal(html.includes('approval-level'), false);
	});

	const event = () => fakeEvent({ url: `http://console.example/setup/${ID}`, session: TOKEN, user: USER, projects: [PROJECT], params: { id: ID } });

	test('the load reads the facts beside the request, and a failed read never stops the page', async () => {
		installFetch((call) => {
			const path = call.url.pathname;
			if (path.endsWith('/page')) return envelope(payload([access('deploy')]));
			if (path === `/v1/orgs/${ORG}/hosts/${HOST}/policy`) return envelope({ managed: true, policy_hash: null, edge: false, images: ['ghcr.io/acme/*'], projects: ['lab'], apply: null });
			if (path === `/v1/projects/${PROJECT.id}/members`) return envelope({ items: [{ user_id: USER.id, email: 'a@example.com', name: 'A', role: 'owner', created_at: AT }], next_cursor: null });
			// One entry the console cannot read: the whole list is unknown, not shorter.
			if (path === `/v1/projects/${PROJECT.id}/catalog`) return envelope({ items: [{}], next_cursor: null });
			return assert.fail(path);
		});
		const loaded = (await load(event().event as never)) as { view: string; after?: SetupAfter };
		assert.equal(loaded.view, 'form');
		assert.deepEqual(loaded.after, { policy: { managed: true, images: ['ghcr.io/acme/*'], projects: ['lab'] }, projects: { [PROJECT.id]: { members: 1, entries: null } } });

		installFetch((call) => (call.url.pathname.endsWith('/page') ? envelope(payload([access('deploy')])) : envelope(null, 500, 'error', 'down')));
		const down = (await load(event().event as never)) as { view: string; after?: SetupAfter };
		assert.deepEqual([down.view, down.after?.policy], ['form', null]);
	});

	test('a request that is over reads nothing more; a session that ended goes to sign-in', async () => {
		const calls = installFetch(() => envelope(payload([access('deploy')], { state: 'expired' })));
		await load(event().event as never);
		assert.equal(calls.length, 1);
		installFetch((call) => (call.url.pathname.endsWith('/page') ? envelope(payload([access('deploy')])) : envelope(null, 401, 'unauthorized', 'sign in')));
		await assert.rejects(async () => { await load(event().event as never); }, (err: unknown) => isRedirect(err));
	});
});
