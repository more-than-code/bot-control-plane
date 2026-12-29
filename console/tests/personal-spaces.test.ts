import assert from 'node:assert/strict';
import { afterEach, describe, test } from 'node:test';
import { render } from 'svelte/server';
import type { Member, OrgMember } from '../src/lib/api-types.ts';
import { bellRows } from '../src/lib/bell-rows.ts';
import { copyState, groupCopies } from '../src/lib/catalog-copies.ts';
import { headerNav } from '../src/lib/header-nav.ts';
import { i18n } from '../src/lib/i18n.ts';
import { leavingProjects } from '../src/lib/leaving-projects.ts';
import { byOrg, orgName, projectOrgName } from '../src/lib/org-name.ts';
import { load as orgLoad } from '../src/lib/org-page.ts';
import { load as projectLoad } from '../src/lib/project-page.ts';
import { ApiError } from '../src/lib/api-envelope.ts';
import { parseCandidate, projectPeople, refusalText } from '../src/lib/project-people.ts';
import { parseMember, parseOrg, parseOrgMember, parseProject } from '../src/lib/shape.ts';
import { parseViewedCopy, parseViewedDeploy, parseViewedEntry, parseViewedHost, parseViewedRoute, viewedRuntime } from '../src/lib/viewed-project.ts';
import OrgPage from '../src/routes/orgs/[id]/+page.svelte';
import ProjectPage from '../src/routes/projects/[id]/+page.svelte';
import { envelope, fakeEvent, installFetch, ORG, PROJECT, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// The account, organization members first and project visibility (api-v1 v1.126, docs/spec-personal-spaces.md).

const AT = '2026-12-28T10:00:00Z';
const id = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`;
const ACCOUNT = { ...ORG, id: id(500), name: "Ada's org", personal: true };
const plain = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ');
const pageData = (value: unknown) => value as any;

const realFetch = globalThis.fetch;
afterEach(async () => {
	globalThis.fetch = realFetch;
	await i18n.setLocale('en');
});

describe('the account', () => {
	test('is "Your account" everywhere, first in lists, and the API\'s name for it never shows', () => {
		assert.equal(orgName(ACCOUNT), 'Your account');
		assert.equal(projectOrgName({ org_id: ACCOUNT.id, org_name: ACCOUNT.name }, [ACCOUNT]), 'Your account');
		assert.equal(projectOrgName({ org_id: id(9), org_name: 'Acme' }, [ACCOUNT]), 'Acme', 'an organization the person is not in');
		assert.deepEqual([{ name: 'Acme' }, ACCOUNT].sort(byOrg).map((org) => org.name), [ACCOUNT.name, 'Acme']);
		const nav = headerNav({ path: `/orgs/${ACCOUNT.id}`, orgs: [ORG, ACCOUNT], projects: [] });
		assert.equal(nav.org?.name, 'Your account');
		assert.equal(nav.orgPage?.label, 'Account settings');
		assert.deepEqual(nav.orgs.map((org) => org.name), ['Your account', ORG.name]);
		assert.equal(JSON.stringify(nav).includes(ACCOUNT.name), false);
	});

	test('its page has no members, rename or delete, and offers to turn it into an organization', async () => {
		const calls = installFetch((call) => envelope(call.url.pathname === `/v1/orgs/${ACCOUNT.id}` ? ACCOUNT : { items: [], next_cursor: null }));
		const loaded = pageData(
			await orgLoad(fakeEvent({ url: `http://console.example/orgs/${ACCOUNT.id}?tab=members`, session: TOKEN, user: USER, orgs: [ACCOUNT], params: { id: ACCOUNT.id } }).event as never)
		);
		assert.equal(loaded.tab, 'settings');
		assert.equal(calls.some((call) => call.url.pathname.endsWith('/members')), false);
		setPageUrl(`http://console.example/orgs/${ACCOUNT.id}?tab=settings`);
		const html = render(OrgPage, { props: { data: loaded, form: null } as never }).body;
		assert.match(plain(html), /Your account .*Only you can be in it/);
		assert.equal(html.includes('?tab=members'), false);
		assert.doesNotMatch(plain(html), /Delete organization|Rename organization|Ada's org/);
		assert.doesNotMatch(plain(html), /[Tt]his organization/, 'every card speaks of the account');
		assert.match(plain(html), /every project in your account/);
		assert.match(plain(html), /[Tt]urn .*into an organization/);
	});
});

describe('answers of the API', () => {
	test('an older API has neither account nor visibility; an unknown visibility is private', () => {
		const { via: _via, ...older } = PROJECT;
		assert.equal(parseOrg(ORG)?.personal, false);
		assert.equal(parseProject(older)?.visibility, 'private');
		assert.equal(parseProject({ ...PROJECT, visibility: 'public' })?.visibility, 'private');
		assert.equal(parseProject({ ...PROJECT, via: 'visibility', visibility: 'org_view' })?.via, 'visibility');
		assert.equal(parseProject({ ...PROJECT, via: 'anything' }), null);
	});

	test('people whose email the API leaves out are still listed; an odd one is not', () => {
		const row = { user_id: id(1), name: 'Bo', role: 'viewer', created_at: AT };
		assert.equal(parseMember({ ...row, email: null })?.email, null);
		assert.equal(parseMember(row)?.outside, false);
		assert.equal(parseMember({ ...row, outside: true })?.outside, true);
		assert.equal(parseMember({ ...row, email: 5 }), null);
		assert.equal(parseOrgMember({ ...row, role: 'member', added_at: AT, email: null })?.name, 'Bo');
		assert.deepEqual(parseCandidate({ user_id: id(1), name: 'Bo', email: 'bo@example.com' }), { user_id: id(1), name: 'Bo', avatar_url: null });
		assert.equal(parseCandidate({ user_id: 'x', name: 'Bo' }), null);
	});
});

test('the people of a project: roles, who comes with the organization, and who is from outside', () => {
	const member = (n: number, role: Member['role'], extra: Partial<Member> = {}): Member => ({ user_id: id(n), name: `P${n}`, email: null, role, created_at: AT, ...extra });
	const orgMember = (n: number, role: OrgMember['role']): OrgMember => ({ user_id: id(n), name: `P${n}`, email: null, role, added_at: AT });
	const people = projectPeople(
		[member(1, 'owner'), member(2, 'viewer'), member(3, 'viewer'), member(4, 'admin', { outside: true })],
		[orgMember(1, 'member'), orgMember(2, 'member'), orgMember(3, 'admin'), orgMember(5, 'owner'), orgMember(6, 'member')],
		id(2),
		'Owner'
	);
	assert.deepEqual(
		people.map((person) => [person.name, person.role, person.source, person.own, person.fixedRole ?? null, person.you === true]),
		[
			['P1', 'admin', 'project', 'admin', 'Owner', false],
			['P2', 'viewer', 'project', 'viewer', null, true],
			['P3', 'admin', 'org', 'viewer', null, false],
			['P4', 'admin', 'outside', 'admin', null, false],
			['P5', 'admin', 'org', null, null, false]
		]
	);
});

test('a refusal the kit has no words for is worded on the page', () => {
	const missing = new ApiError(404, 'not_found', 'not found');
	assert.match(refusalText(missing, true) ?? '', /account yet/);
	assert.equal(refusalText(missing), null, 'a project that is gone is the kit\'s sentence');
	assert.equal(refusalText(new ApiError(400, 'bad_request', 'invalid email'), true), 'Enter an email address.');
	assert.equal(refusalText(new ApiError(409, 'already_project_member', 'x'), true), null);
	assert.equal(refusalText(new ApiError(503, 'unavailable', 'x')), null);
	assert.equal(refusalText(new ApiError(403, 'step_up_required', 'Confirm with your passkey.')), 'Confirm with your passkey.');
});

test('leaving an organization names the projects lost and passed on, and says when it could not read them all', async () => {
	const projects = [1, 2, 3, 4].map((n) => ({ ...PROJECT, id: id(n), name: `Web ${n}` }));
	const role: Record<string, string> = { [id(1)]: 'owner', [id(2)]: 'viewer', [id(3)]: 'admin' };
	let broken = false;
	installFetch((call) => {
		if (call.url.pathname.endsWith('/projects')) return envelope({ items: projects, next_cursor: null });
		const project = call.url.pathname.split('/')[3];
		if (broken && project === id(4)) return envelope(null, 500, 'error', 'x');
		return envelope({ items: role[project] ? [{ user_id: id(77), name: 'Bo', email: null, role: role[project], created_at: AT }] : [], next_cursor: null });
	});
	assert.deepEqual(await leavingProjects(fetch, ORG.id, id(77)), { loses: ['Web 2', 'Web 3'], passes: ['Web 1'], whole: true });
	broken = true;
	assert.equal((await leavingProjects(fetch, ORG.id, id(77))).whole, false);
	installFetch(() => envelope(null, 503, 'unavailable', 'x'));
	assert.deepEqual(await leavingProjects(fetch, ORG.id, id(77)), { loses: [], passes: [], whole: false });
});

test('the bell says that a project changed hands, in each language', async () => {
	const row = (kind: string) => bellRows([{ id: 'n', kind, project: 'Web', href: '/projects', created_at: AT } as never])[0];
	assert.match(row('project_received').title, /Web/);
	assert.notEqual(row('project_received').title, row('project_passed').title);
	const english = row('project_passed').title;
	for (const locale of ['zh-CN', 'zh-TW'] as const) {
		await i18n.setLocale(locale);
		assert.match(row('project_passed').title, /Web/);
		assert.notEqual(row('project_passed').title, english);
	}
});

const HOST = { id: id(20), name: 'pi4', status: 'online', limited: true };
const ENTRY = { id: id(30), name: 'web', kind: 'image', image: 'ghcr.io/acme/web:1', my_actions: ['status', 'logs'], last_deployed_at: AT, limited: true };
const COPY = {
	id: id(40), project_id: PROJECT.id, catalog_entry: 'web', kind: 'container', host_id: HOST.id, host_name: 'pi4', host_status: 'online',
	health: { status: 'down' }, last_seen_at: AT, gone_at: null, limited: true
};

describe('a project that is only open to the organization', () => {
	test('its short answers are read, and a wrong one is left out', () => {
		assert.deepEqual(parseViewedHost(HOST), { id: HOST.id, name: 'pi4', status: 'online' });
		assert.equal(parseViewedHost({ ...HOST, status: 'gone' }), null);
		assert.equal(parseViewedEntry(ENTRY)?.logs, true);
		assert.equal(parseViewedEntry({ ...ENTRY, my_actions: ['status'] })?.logs, false);
		assert.equal(parseViewedEntry({ ...ENTRY, my_actions: null }), null);
		assert.deepEqual(parseViewedRoute({ entry: 'web', hostname: 'a.example.com', path_prefix: '/' }), { entry: 'web', hostname: 'a.example.com', path_prefix: '/' });
		assert.equal(parseViewedDeploy({ id: id(50), host_id: HOST.id, digest: null, outcome: 'nonsense', started_at: AT, finished_at: null }), null);
		assert.equal(viewedRuntime({ state: 'running', limited: true })?.state, 'running');
		assert.equal(viewedRuntime({ state: 'running' }), null);
		const copy = parseViewedCopy(COPY)!;
		assert.deepEqual(groupCopies([copy], PROJECT.id, [{ name: 'web' }]), { web: [copy] });
		assert.equal(copyState(copy, { state: 'running' }), 'unhealthy');
		assert.equal(copyState(parseViewedCopy({ ...COPY, gone_at: AT })!, undefined), 'stopped');
		assert.equal(parseViewedCopy({ ...COPY, catalog_entry: null }), null);
		assert.equal(parseViewedCopy({ ...COPY, limited: undefined }), null);
	});

	test('the page asks only for what is open, shows what runs where and offers no change', async () => {
		const viewed = { ...PROJECT, org_name: ORG.name, role: 'viewer', via: 'visibility', visibility: 'org_view' };
		const calls = installFetch((call) => {
			const path = call.url.pathname.slice(`/v1/projects/${PROJECT.id}`.length);
			if (path === '') return envelope(viewed);
			if (path === '/hosts') return envelope({ items: [HOST], next_cursor: null });
			if (path === '/catalog') return envelope({ items: [ENTRY], next_cursor: null });
			if (path === '/routes') return envelope({ items: [{ entry: 'web', hostname: 'a.example.com', path_prefix: '', limited: true }], next_cursor: null });
			if (path === '/services') return envelope({ items: [COPY], total: 1, next_cursor: null, prev_cursor: null });
			if (path === '/catalog/web/status') return envelope({ state: 'running', started_at: AT, limited: true });
			return envelope(null, 403, 'forbidden', 'x');
		});
		const event = (tab: string) =>
			fakeEvent({ url: `http://console.example/projects/${PROJECT.id}?tab=${tab}`, session: TOKEN, user: USER, projects: [viewed as never], orgs: [{ ...ORG, role: 'member' }], params: { id: PROJECT.id } }).event as never;
		const loaded = pageData(await projectLoad(event('catalog')));
		assert.deepEqual(await loaded.serviceStates, { [COPY.id]: { state: 'running', restarts: null } });
		assert.deepEqual(
			[...new Set(calls.map((call) => call.url.pathname.slice(`/v1/projects/${PROJECT.id}`.length)))].sort(),
			['', '/catalog', '/catalog/web/status', '/hosts', '/routes', '/services']
		);
		setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=catalog`);
		const html = render(ProjectPage, { props: { data: { ...loaded, orgs: [{ ...ORG, role: 'member' }] }, form: null } as never }).body;
		const words = plain(html);
		assert.match(words, /because it is open to everyone in Home Lab/);
		assert.match(words, /web ghcr\.io\/acme\/web:1 .*pi4 .*a\.example\.com/);
		assert.doesNotMatch(html, /\?tab=(settings|databases)/);
		assert.doesNotMatch(words, /\b(Deploy|Restart|Stop|Edit|Delete|New app|Add people)\b/);
		assert.doesNotMatch(html, new RegExp(`href="/hosts/${HOST.id}`), 'the host page is closed to them');
		for (const tab of ['settings', 'databases']) assert.equal(pageData(await projectLoad(event(tab))).tab, 'hosts', tab);
	});
});
