import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { render } from 'svelte/server';
import { load as enrollLoad } from '../src/lib/enroll-page.ts';
import { load as requestLoad } from '../src/lib/host-approval-page.ts';
import { i18n } from '../src/lib/i18n.ts';
import { formGrants, grantPasskeyCause, grantProjects, grantValue, missingRules, pickGrants, rulesUnknown, sameGrants, type Grant } from '../src/lib/project-grants.ts';
import EnrollPage from '../src/routes/enroll/+page.svelte';
import RequestPage from '../src/routes/enroll/[id]/+page.svelte';
import { envelope, fakeEvent, installFetch, ORG, SHELL, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// api-v1 v1.146, docs/spec-approve-several-projects.md.

const originalFetch = globalThis.fetch;
const [SHOP, BLOG, STATS] = ['1', '2', '3'].map((n) => `${n}aaaaaaa-3333-4444-8555-666666666666`);
const HOST = '4aaaaaaa-3333-4444-8555-666666666666';
const AT = '2026-12-30T10:00:00Z';
const PROJECTS = [
	{ id: SHOP, name: 'Shop', slug: 'shop', protected: false },
	{ id: BLOG, name: 'Blog', slug: 'blog', protected: true },
	{ id: STATS, name: 'Stats', slug: 'stats', protected: false }
];
const DATA = { ...SHELL, projects: PROJECTS.map((project) => ({ ...SHELL.projects[0], ...project, org_id: ORG.id })) };
const deploy = (project_id: string): Grant => ({ project_id, level: 'deploy' });
const metrics = (project_id: string): Grant => ({ project_id, level: 'metrics' });

/** The host as `/v1/hosts/{id}` answers an org admin; `rules` null until its agent has reported them. */
const host = (rules: string[] | null) => ({
	id: HOST, org_id: ORG.id, name: 'syd1', node_type: 'vm', os: 'linux', arch: 'amd64', always_on: true, agent_version: '0.2.30', status: 'online', last_seen_at: AT, enrolled_at: AT, revoked_at: null,
	access: [{ project_id: SHOP, project_name: 'Shop', level: 'deploy' }, { project_id: BLOG, project_name: 'Blog', level: 'deploy' }, { project_id: STATS, project_name: 'Stats', level: 'metrics' }],
	programs: rules && { enabled: true, allow_shell: false, run_as: [], projects: rules, policy_hash: 'h1' }
});
const enrolled = { user_code: 'BCDF-GHJK', status: 'consumed', expires_at: AT, org_id: ORG.id, host_id: HOST };
const item = { code: 'BCDF-GHJB', state: 'enrolled', host_id: HOST, name: 'syd1', error_code: null, machine: null, can_run: false, reason_code: 'already' };
const request = {
	state: 'approved', org_id: ORG.id, org_name: ORG.name, grants: [deploy(SHOP), deploy(BLOG), metrics(STATS)], projects: PROJECTS.map(({ id, name }) => ({ id, name })),
	asked_by: null, reason: '', expires_at: AT, items: [item]
};

const event = (url: string, params = {}) => fakeEvent({ url, session: TOKEN, user: USER, params }).event as never;
const plain = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
function draw(page: unknown, data: object): string {
	setPageUrl('http://console.example/enroll');
	return render(page as never, { props: { data: { ...DATA, code: '', message: null, hosts: [], ...data }, form: null } as never }).body;
}

after(() => {
	globalThis.fetch = originalFetch;
});
afterEach(() => i18n.setLocale('en'));

test('ticking keeps the list order and each level, and a new project gets Deploy', () => {
	const one = pickGrants(PROJECTS, [STATS], []);
	assert.deepEqual(one, [deploy(STATS)]);
	assert.deepEqual(pickGrants(PROJECTS, [STATS, SHOP], [metrics(STATS)]), [deploy(SHOP), metrics(STATS)]);
	assert.deepEqual(pickGrants(PROJECTS, [SHOP], [deploy(SHOP), metrics(STATS)]), [deploy(SHOP)]);
	assert.equal(sameGrants([deploy(SHOP), metrics(STATS)], [metrics(STATS), deploy(SHOP)]), true);
	assert.equal(sameGrants([deploy(SHOP)], [metrics(SHOP)]), false);
	assert.equal(sameGrants([deploy(SHOP)], [deploy(SHOP), deploy(BLOG)]), false);
});

test('the form carries every project, and a broken or repeated one refuses them all', () => {
	const read = (...values: string[]) => {
		const form = new FormData();
		for (const value of values) form.append('grant', value);
		return formGrants(form);
	};
	assert.deepEqual(read(), []);
	assert.deepEqual(read(grantValue(deploy(SHOP)), grantValue(metrics(BLOG))), [deploy(SHOP), metrics(BLOG)]);
	for (const bad of ['', SHOP, `${SHOP}:root`, `x:deploy`, `${SHOP}:deploy:more`]) assert.equal(read(grantValue(deploy(BLOG)), bad), null, bad);
	assert.equal(read(grantValue(deploy(SHOP)), grantValue(metrics(SHOP))), null);
});

test('two projects with the same name also show their slug', () => {
	const twins = [{ id: SHOP, name: 'Web' }, { id: BLOG, name: 'Web' }, { id: STATS, name: 'Stats' }];
	assert.deepEqual(grantProjects(twins, PROJECTS).map(({ name }) => name), ['Web (shop)', 'Web (blog)', 'Stats']);
});

test('the passkey question names the protected projects, and nothing else', () => {
	assert.equal(grantPasskeyCause([deploy(SHOP), metrics(BLOG)], PROJECTS, PROJECTS), 'The project “Blog” is protected.');
	assert.equal(grantPasskeyCause([deploy(SHOP)], PROJECTS, PROJECTS), null);
});

test('only Deploy needs the host’s own rules, and unknown rules claim nothing', () => {
	const known = (rules: string[] | null) => host(rules) as never;
	assert.deepEqual(missingRules(known(['shop']), PROJECTS), [{ name: 'Blog', slug: 'blog' }]);
	assert.deepEqual(missingRules(known(null), PROJECTS), []);
	assert.deepEqual([rulesUnknown(known(null)), rulesUnknown(known([])), rulesUnknown(null)], [true, false, false]);
});

describe('the pages', () => {
	test('one host: after it joined, the page names what its rules lack and links to the Policy tab', async () => {
		const answer = (rules: string[] | null) => installFetch((call) => envelope(call.url.pathname === `/v1/hosts/${HOST}` ? host(rules) : enrolled));
		answer(['shop']);
		const html = draw(EnrollPage, await enrollLoad(event('http://console.example/enroll?code=BCDFGHJK')));
		assert.match(plain(html), /This host is enrolled\. “Blog” can't deploy to it yet: the host's own rules don't list this project\. Open syd1's Policy tab Open the host/);
		assert.ok(html.replace(/&amp;/g, '&').includes(`href="/hosts/${HOST}?tab=policy&policy.add_project=blog"`));
		answer([]);
		const both = draw(EnrollPage, await enrollLoad(event('http://console.example/enroll?code=BCDFGHJK')));
		assert.match(plain(both), /“Shop”, “Blog” can't deploy to it yet: the host's own rules don't list these projects\./);
		assert.ok(both.replace(/&amp;/g, '&').includes('policy.add_project=shop&policy.add_project=blog'));
		for (const rules of [['shop', 'blog'], null]) {
			answer(rules);
			assert.doesNotMatch(plain(draw(EnrollPage, await enrollLoad(event('http://console.example/enroll?code=BCDFGHJK')))), /Policy tab/);
		}
	});

	test('one host: a read of the host that fails leaves the page as it was', async () => {
		installFetch((call) => (call.url.pathname.startsWith('/v1/hosts/') ? envelope(null, 404, 'not_found', 'not found') : envelope(enrolled)));
		const loaded = (await enrollLoad(event('http://console.example/enroll?code=BCDFGHJK')))!;
		assert.deepEqual([loaded.message, loaded.host], [null, null]);
		assert.match(plain(draw(EnrollPage, loaded)), /This host is enrolled\. Open the host/);
	});

	test('one host: nothing is picked in advance', () => {
		const pending = { ...enrolled, status: 'pending', org_id: null, host_id: null, hostname: 'syd1', os: 'linux', arch: 'amd64', remote_addr: '203.0.113.9', created_at: AT };
		const html = draw(EnrollPage, { request: pending, host: null });
		assert.match(plain(html), /No project gets access\..*Project access \(optional\) No project Approve host/);
		assert.doesNotMatch(html, /name="grant"/);
	});

	test('several hosts: each joined one says what its own rules lack', async () => {
		const id = 'a'.repeat(43);
		const calls = installFetch((call) => envelope(call.url.pathname.endsWith('/hosts') ? { items: [host(['shop']), { ...host([]), id: SHOP, name: 'stranger' }], next_cursor: null } : request));
		const loaded = await requestLoad(event(`http://console.example/enroll/${id}`, { id }));
		assert.deepEqual(calls.map((call) => call.url.pathname), [`/v1/host-approval-requests/${id}/page`, `/v1/orgs/${ORG.id}/hosts`]);
		const said = plain(draw(RequestPage, loaded!));
		assert.match(said, /syd1 BCDF-GHJB Added “Blog” can't deploy to it yet: .* Open syd1's Policy tab/);
		assert.doesNotMatch(said, /stranger/);
	});

	test('several hosts: every proposed project has its row, and all of them are named in full', async () => {
		const machine = { hostname: 'syd1', os: 'linux', arch: 'amd64', agent_version: '0.2.30', remote_addr: '203.0.113.9', created_at: AT, new_name: 'syd1', name_taken: false, unlike: null, unlike_minutes: null };
		installFetch(() => envelope({ ...request, state: 'pending', items: [{ ...item, state: 'waiting', host_id: null, name: null, machine, can_run: true, reason_code: null }] }));
		const id = 'a'.repeat(43);
		const loaded = (await requestLoad(event(`http://console.example/enroll/${id}`, { id })))!;
		assert.deepEqual(loaded.hosts, []);
		const html = draw(RequestPage, loaded);
		const said = plain(html);
		assert.match(said, /Everyone in “Shop”, “Blog”, “Stats”\./);
		assert.match(said, /Projects “Shop”, “Blog” get Deploy access: .* Project “Stats” gets Metrics access:/);
		assert.match(said, /Project access \(optional\) 3 projects Shop deploy Blog deploy Stats metrics Proposed by the agent\. You can change it\. Deploys of the projects with deploy access/);
		assert.equal(html.match(/<input[^>]*name="grant"[^>]*>/g)?.length, 3);
		assert.match(html, /aria-label="Access level of Stats"/);
		for (const [locale, words] of [['zh-CN', /“Shop”、“Blog”、“Stats”中的所有人。.*3 个项目/], ['zh-TW', /「Shop」、「Blog」、「Stats」中的所有人。.*3 個專案/]] as const) {
			await i18n.setLocale(locale);
			assert.match(plain(draw(RequestPage, loaded)), words);
		}
	});
});
