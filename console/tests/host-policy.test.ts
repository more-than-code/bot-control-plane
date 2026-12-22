import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, before, describe, test } from 'node:test';
import { isActionFailure } from '@sveltejs/kit';
import { render } from 'svelte/server';
import HostPage from '../src/routes/hosts/[id]/+page.svelte';
import PolicyTab from '../src/routes/hosts/[id]/PolicyTab.svelte';
import { actions as hostActions, load as hostLoad } from '../src/lib/host-page.ts';
import {
	changeIsEmpty,
	changeLines,
	imagePatternProblem,
	isImagePattern,
	parseHostPolicy,
	policyDiff,
	projectProblem,
	policyLinkQuery,
	projectsBeforeApply,
	shownApply,
	stagedFromUrl,
	withoutPolicyLink,
	type HostPolicyTab
} from '../src/lib/host-policy.ts';
import { HOST_POLICY_APPLY_WAIT_MS } from '../src/lib/actions/host-policy.ts';
import { envelope, fakeEvent, installFetch, ORG, TOKEN, USER, type FetchCall } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';
import type { Org } from '../src/lib/api-types.ts';

// api-v1 v1.51: a host's console-managed policy (spec-console-host-policy).

const HOST_ID = '00000000-0000-4000-8000-0000000000ab';
const HASH = 'a'.repeat(64);
const PATH = `/v1/orgs/${ORG.id}/hosts/${HOST_ID}/policy`;

const HOST = {
	id: HOST_ID,
	org_id: ORG.id,
	name: 'pi3',
	node_type: 'pi',
	os: 'linux',
	arch: 'arm64',
	always_on: true,
	agent_version: '0.2.15',
	status: 'online',
	last_seen_at: '2026-11-23T00:00:00Z',
	enrolled_at: '2026-11-01T00:00:00Z',
	revoked_at: null,
	access_level: 'deploy',
	access: null
};

const MANAGED = { managed: true, policy_hash: HASH, edge: false, images: ['ghcr.io/acme/*'], projects: ['web'], apply: null };
const APPLY = {
	state: 'running',
	started_at: '2026-11-23T00:00:00Z',
	ends_by: '2026-11-23T00:02:30Z',
	started_by: { id: USER.id, name: 'Joe' },
	change: { edge_from: false, edge_to: true, images_added: [], images_removed: [], projects_added: [], projects_removed: [] },
	finished_at: null
};

const ADMIN: Org[] = [ORG];
const MEMBER: Org[] = [{ ...ORG, role: 'member' }];

function handler(policy: unknown) {
	return (call: FetchCall): Response => {
		const path = call.url.pathname;
		if (path === `/v1/hosts/${HOST_ID}`) return envelope(HOST);
		if (path === PATH && call.method === 'GET') return envelope(policy);
		if (path === PATH && call.method === 'POST') return envelope(APPLY, 202);
		if (path.endsWith('/edge')) return envelope({ enabled: false, available: false, status: 'off', routes: 0, applied_at: null, detail: null, config_hash: null });
		if (path.endsWith('/access') || path.endsWith('/projects')) return envelope({ items: [] });
		return envelope(null, 500, 'error', 'unexpected');
	};
}

async function load(url: string, orgs: Org[], policy: unknown = MANAGED) {
	const calls = installFetch(handler(policy));
	const data = (await hostLoad(fakeEvent({ url, session: TOKEN, user: USER, orgs, params: { id: HOST_ID } }).event as never)) as Record<string, unknown> & {
		policy?: HostPolicyTab | null;
	};
	return { calls, data };
}

function renderPage(url: string, data: Record<string, unknown>, form: unknown = null): string {
	setPageUrl(url);
	return render(HostPage, { props: { data: data as never, form: form as never } }).body.replaceAll('&amp;', '&').replace(/<!--[\s\S]*?-->/g, '');
}

describe('host policy: helpers', () => {
	test('image patterns follow the runner.toml rule', () => {
		for (const ok of ['ghcr.io/acme/*', 'ghcr.io/acme/web', 'localhost:5000/a/*', 'docker.io/library/caddy']) assert.equal(isImagePattern(ok), true, ok);
		for (const bad of ['', 'acme', '*/acme', 'ghcr.io/', 'ghcr.io/Acme', 'ghcr.io/ac*me', 'ghcr.io/a b', 'ghcr.io/a@sha256', 'ghcr.io:0/a']) {
			assert.equal(isImagePattern(bad), false, bad);
		}
		assert.match(imagePatternProblem('ghcr.io/acme/*', ['ghcr.io/acme/*']) ?? '', /already/);
		assert.equal(projectProblem('web-2', []), null);
		assert.match(projectProblem('Web', []) ?? '', /slug/);
	});

	test('a link stages a change and drops what is not valid', () => {
		const base = { edge: false, images: ['ghcr.io/acme/*'], projects: ['web'] };
		const params = new URLSearchParams('policy.edge=on&policy.add_image=ghcr.io/beta/*&policy.add_image=ghcr.io/acme/*&policy.add_image=BAD&policy.add_project=api');
		const { values, dropped, already } = stagedFromUrl(params, base);
		assert.deepEqual(values, { edge: true, images: ['ghcr.io/acme/*', 'ghcr.io/beta/*'], projects: ['web', 'api'] });
		assert.deepEqual(dropped, ['BAD'], 'a value that is not valid is named');
		assert.deepEqual(already, ['images ghcr.io/acme/* are allowed']);
		assert.deepEqual(base.images, ['ghcr.io/acme/*'], 'the base is not changed');
		const diff = policyDiff(base, values);
		assert.deepEqual(changeLines(diff), ['Turn on the edge', 'Allow images ghcr.io/beta/*', 'Allow project api']);
		assert.equal(changeIsEmpty(policyDiff(base, base)), true);
	});

	test('the first project added and the last one removed say what they do (DD xaqw)', () => {
		const open = { edge: false, images: [], projects: [] };
		const one = { edge: false, images: [], projects: ['web'] };
		assert.deepEqual(changeLines(policyDiff(open, one), open.projects), ['Let only project web deploy here (until now every project with deploy access could)']);
		assert.deepEqual(changeLines(policyDiff(one, open), one.projects), ['Remove the project list (web): every project with deploy access may then deploy here']);
		const two = { edge: false, images: [], projects: ['web', 'api'] };
		assert.deepEqual(changeLines(policyDiff(one, two), one.projects), ['Allow project api']);
		assert.deepEqual(changeLines(policyDiff(two, one), two.projects), ['Stop allowing project api']);
		assert.deepEqual(changeLines(policyDiff(open, one)), ['Allow project web'], 'without the old list the plain line stays');
		const change = policyDiff(open, one);
		const applied = { state: 'applied' as const, started_at: '', ends_by: '', started_by: { id: '', name: '' }, change, finished_at: null };
		assert.deepEqual(projectsBeforeApply(applied, ['web']), []);
		assert.deepEqual(projectsBeforeApply({ ...applied, state: 'rolled_back' }, []), []);
		assert.equal(projectsBeforeApply({ ...applied, state: 'running' }, ['web']), null);
	});

	test('a link names what is already set and clips what it drops (DD d1ho)', () => {
		const base = { edge: true, images: [], projects: ['web'] };
		const long = 'x'.repeat(300);
		const { values, dropped, already } = stagedFromUrl(new URLSearchParams(`policy.edge=on&policy.add_project=web&policy.add_image=${long}&policy.edge=maybe`), base);
		assert.deepEqual(values, base);
		assert.deepEqual(already, ['the edge is on', 'project web is listed']);
		assert.equal(dropped.length, 1);
		assert.equal(dropped[0], `${'x'.repeat(100)}…`);
		assert.deepEqual(stagedFromUrl(new URLSearchParams('policy.edge=maybe'), base).dropped, ['policy.edge=maybe']);
		assert.equal(policyLinkQuery(new URLSearchParams('tab=policy&policy.edge=on&range=1h')), 'policy.edge=on');
		assert.equal(policyLinkQuery(new URLSearchParams('tab=policy')), '');
		assert.equal(String(withoutPolicyLink(new URL('http://c.example/hosts/1?tab=policy&policy.edge=on&policy.add_image=a'))), 'http://c.example/hosts/1?tab=policy');
	});

	test('the read is parsed strictly', () => {
		assert.deepEqual(parseHostPolicy(MANAGED), MANAGED);
		assert.equal(parseHostPolicy({ ...MANAGED, policy_hash: 'nope' }), null);
		assert.equal(parseHostPolicy({ ...MANAGED, images: 'x' }), null);
		assert.equal(parseHostPolicy({ ...MANAGED, apply: APPLY })?.apply?.state, 'running');
		assert.equal(parseHostPolicy({ ...MANAGED, apply: { ...APPLY, state: 'weird' } })?.apply?.state, 'unknown');
	});

	test('a form result the server no longer knows is not shown as running', () => {
		const managed = parseHostPolicy(MANAGED);
		const running = parseHostPolicy({ ...MANAGED, apply: APPLY })!.apply!;
		// The server's own run wins; with no read, the form's result stands.
		assert.equal(shownApply({ ...managed!, apply: running }, null), running);
		assert.equal(shownApply(null, running), running);
		// An API restart lost the run (DD v81z): the result is unknown, so the tab stops polling.
		assert.equal(shownApply({ ...managed!, apply: null }, running)?.state, 'unknown');
		assert.equal(shownApply({ ...managed!, apply: null }, null), null);
	});
});

describe('host policy: load, page and action', { concurrency: false }, () => {
	const originalFetch = globalThis.fetch;
	after(() => {
		globalThis.fetch = originalFetch;
	});

	test('a member never reads the policy and gets Overview', async () => {
		const { calls, data } = await load(`http://console.example/hosts/${HOST_ID}?tab=policy`, MEMBER);
		assert.equal(data.tab, 'overview');
		assert.equal(calls.some((call) => call.url.pathname === PATH), false);
		// DD i3pt: the page says the link was for an org owner or admin.
		const html = renderPage(`http://console.example/hosts/${HOST_ID}?tab=policy`, data);
		assert.match(html, /data-refused-tab[^>]*>[\s\S]*?This link opens the Policy tab of pi3, which only owners and admins of the organization can use\./);
	});

	test('Edge and Access live on Policy and Alerts on Overview, each read only there (DD 7am4)', async () => {
		const readsOf = (calls: FetchCall[]) => ({
			edge: calls.some((call) => call.url.pathname.endsWith('/edge')),
			access: calls.some((call) => call.url.pathname.endsWith('/access')),
			alerts: calls.some((call) => call.url.pathname.endsWith('/alert-settings'))
		});
		const sections = (html: string) => ({
			edge: html.includes('id="edge"'),
			access: html.includes('id="access"'),
			alerts: html.includes('id="alerts"')
		});
		const expected = {
			overview: { edge: false, access: false, alerts: true },
			processes: { edge: false, access: false, alerts: false },
			files: { edge: false, access: false, alerts: false },
			policy: { edge: true, access: true, alerts: false }
		};
		for (const [tab, want] of Object.entries(expected)) {
			const url = `http://console.example/hosts/${HOST_ID}?tab=${tab}`;
			const { calls, data } = await load(url, ADMIN);
			assert.equal(data.tab, tab);
			assert.equal(data.canManageAccess, true, tab);
			assert.deepEqual(readsOf(calls), want, `${tab} reads`);
			const html = renderPage(url, data);
			assert.deepEqual(sections(html), want, `${tab} sections`);
			// Manage access opens the Policy tab's Access section from every tab.
			assert.match(html, new RegExp(`href="${tab === 'policy' ? '' : '\\?tab=policy'}#access"[^>]*>[\\s\\S]*?Manage access`), tab);
		}
		// A member reads neither Edge nor Access and gets the Alerts card on Overview.
		const member = await load(`http://console.example/hosts/${HOST_ID}`, MEMBER);
		assert.deepEqual(readsOf(member.calls), { edge: false, access: false, alerts: true });
		assert.equal(member.data.canManageAccess, false);
	});

	test('an admin sees the tab with a staged link change', async () => {
		const url = `http://console.example/hosts/${HOST_ID}?tab=policy&policy.edge=on&policy.add_image=ghcr.io/beta/*`;
		const { data } = await load(url, ADMIN);
		assert.equal(data.tab, 'policy');
		assert.equal(data.policy?.policy?.policy_hash, HASH);
		const html = renderPage(url, data);
		assert.match(html, /data-policy-tab/);
		assert.match(html, /Turn on the edge/);
		assert.match(html, /Allow images ghcr.io\/beta\/\*/);
		assert.match(html, /aria-current="page"[^>]*>[\s\S]*?Policy/);
	});

	test('an offline host keeps Apply off and says why (DD 6201)', async () => {
		const url = `http://console.example/hosts/${HOST_ID}?tab=policy&policy.edge=on`;
		const { data } = await load(url, ADMIN);
		const online = renderPage(url, data);
		assert.doesNotMatch(online, /data-policy-offline/);
		const offlineData = { ...data, host: { ...(data.host as object), status: 'offline' } };
		const offline = renderPage(url, offlineData);
		assert.match(offline, /data-policy-offline[^>]*>pi3 is offline\. Apply comes back when its agent connects\./);
		const trigger = /<button([^>]*)>(?:(?!<\/button>)[\s\S])*Apply<\/button>/.exec(offline);
		assert.ok(trigger);
		assert.match(trigger[1], /disabled/);
	});

	test('the tab says what a link staged, and why an unmanaged host stages nothing (DD d1ho)', async () => {
		const url = `http://console.example/hosts/${HOST_ID}?tab=policy&policy.add_image=ghcr.io/beta/*&policy.add_image=ghcr.io/acme/*&policy.add_image=NOPE`;
		const { data } = await load(url, ADMIN);
		const html = renderPage(url, data);
		assert.match(html, /This link staged: Allow images ghcr.io\/beta\/\*\./);
		assert.match(html, /Already set on pi3: images ghcr.io\/acme\/\* are allowed\./);
		assert.match(html, /not valid, left out: NOPE\./);
		const plain = `http://console.example/hosts/${HOST_ID}?tab=policy`;
		assert.doesNotMatch(renderPage(plain, (await load(plain, ADMIN)).data), /data-policy-link/);
		const unmanagedUrl = `http://console.example/hosts/${HOST_ID}?tab=policy&policy.edge=on`;
		const { data: unmanaged } = await load(unmanagedUrl, ADMIN, { ...MANAGED, managed: false, policy_hash: null, images: [] });
		assert.match(renderPage(unmanagedUrl, unmanaged), /This link asked to change the policy \(Turn on the edge\), but nothing was staged: pi3 does not let the console change its policy yet\./);
	});

	test('an unmanaged host shows the one opt-in line', async () => {
		const url = `http://console.example/hosts/${HOST_ID}?tab=policy`;
		const { data } = await load(url, ADMIN, { ...MANAGED, managed: false, policy_hash: null, images: [] });
		const html = renderPage(url, data);
		assert.match(html, /data-policy-unmanaged/);
		assert.match(html, /console_policy = true/);
		assert.doesNotMatch(html, /data-policy-diff/);
	});

	test('apply posts the whole staged policy with the long wait', async () => {
		const calls = installFetch(handler(MANAGED));
		const result = await hostActions.applyPolicy(
			fakeEvent({
				url: `http://console.example/hosts/${HOST_ID}?tab=policy&/applyPolicy`,
				session: TOKEN,
				user: USER,
				orgs: ADMIN,
				params: { id: HOST_ID },
				form: { base_hash: HASH, edge: '1', image: ['ghcr.io/acme/*', 'ghcr.io/beta/*'], project: ['web'] }
			}).event as never
		);
		assert.equal(isActionFailure(result), false);
		assert.equal((result as { policyApply: { state: string } }).policyApply.state, 'running');
		const post = calls.find((call) => call.url.pathname === PATH && call.method === 'POST');
		assert.ok(post);
		assert.deepEqual(JSON.parse(post.body ?? ''), { base_hash: HASH, edge: true, images: ['ghcr.io/acme/*', 'ghcr.io/beta/*'], projects: ['web'] });
		assert.ok(HOST_POLICY_APPLY_WAIT_MS > 70_000);
	});

	test('apply refuses a bad form before calling the API, and a member', async () => {
		for (const [form, orgs] of [
			[{ base_hash: 'x', edge: '1' }, ADMIN],
			[{ base_hash: HASH, edge: '1', image: ['NOPE'] }, ADMIN],
			[{ base_hash: HASH, edge: '1' }, MEMBER]
		] as const) {
			const calls = installFetch(handler(MANAGED));
			const result = await hostActions.applyPolicy(
				fakeEvent({ url: `http://console.example/hosts/${HOST_ID}?tab=policy&/applyPolicy`, session: TOKEN, user: USER, orgs: [...orgs], params: { id: HOST_ID }, form }).event as never
			);
			assert.equal(isActionFailure(result), true);
			assert.equal(calls.some((call) => call.url.pathname === PATH && call.method === 'POST'), false);
		}
	});

	test('a refusal keeps the API text', async () => {
		installFetch((call) =>
			call.url.pathname === PATH ? envelope(null, 409, 'conflict', "the host's policy changed since this page loaded; reload and make the change again") : handler(MANAGED)(call)
		);
		const result = await hostActions.applyPolicy(
			fakeEvent({ url: `http://console.example/hosts/${HOST_ID}?tab=policy&/applyPolicy`, session: TOKEN, user: USER, orgs: ADMIN, params: { id: HOST_ID }, form: { base_hash: HASH, edge: '0' } }).event as never
		);
		assert.equal(isActionFailure(result), true);
		assert.match(String((result as { data: { policyMessage: string } }).data.policyMessage), /changed since this page loaded/);
	});
});

test('the tab strips the link after staging it and does not read it again after an apply (DD d1ho)', () => {
	const source = readFileSync(new URL('../src/routes/hosts/[id]/PolicyTab.svelte', import.meta.url), 'utf8');
	assert.match(source, /replaceState\(withoutPolicyLink\(new URL\(location\.href\)\), page\.state\)/);
	const hashEffect = source.slice(source.indexOf('let stagedFor'), source.indexOf('const apply = $derived'));
	assert.doesNotMatch(hashEffect, /stagedFromUrl|stageLink/, 'a new policy hash resets to the host values only');
});

test('each add form closes before its own list (DD btv3)', () => {
	const html = render(PolicyTab, {
		props: { hostName: 'pi3', tab: { policy: parseHostPolicy(MANAGED), message: null }, online: true, formMessage: null, formApply: null }
	}).body;
	for (const [input, list] of [
		['id="policy-add-image"', 'data-policy-images'],
		['id="policy-add-project"', 'data-policy-projects']
	] as const) {
		const at = html.indexOf(input);
		const formEnd = html.indexOf('</form>', at);
		assert.ok(at >= 0 && formEnd > at, input);
		assert.ok(html.indexOf(list) > formEnd, `${list} comes after its form`);
	}
});
