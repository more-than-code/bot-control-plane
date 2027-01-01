// The long tabs of a host, a project and an organization list their sections (product-kit README, "Long pages"). The
// kit's guard does not look into tabs, so this compares each list with the sections drawn beside it.
import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import { parseHostCheck } from '../src/lib/host-check.ts';
import HostPage from '../src/routes/hosts/[id]/+page.svelte';
import OrgPage from '../src/routes/orgs/[id]/+page.svelte';
import RelayPage from '../src/routes/orgs/[id]/relay/+page.svelte';
import ProjectPage from '../src/routes/projects/[id]/+page.svelte';
import { ORG, PROJECT, SHELL } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const HOST = {
	id: '00000000-0000-4000-8000-0000000000aa',
	org_id: PROJECT.org_id,
	name: 'pi1',
	node_type: 'pi',
	os: 'linux',
	arch: 'arm64',
	always_on: true,
	agent_version: '1.2.0',
	status: 'online',
	last_seen_at: '2026-10-14T00:00:00Z',
	enrolled_at: '2026-10-13T00:00:00Z',
	revoked_at: null,
	access_level: 'deploy',
	access: null
};
const LIST = { items: [], omitted: 0, truncated: false, message: null };

function draw(component: unknown, path: string, data: object, form: object | null = null): string {
	setPageUrl(`http://console.example${path}`);
	return render(component as never, { props: { data: { ...SHELL, message: null, ...data }, form } as never }).body;
}

/** The sidebar's entries, each proven to lead to one element of the tab, in the page's order. Null without a sidebar. */
function listed(html: string): string[] | null {
	const from = html.indexOf('data-slot="section-nav-sidebar"');
	if (from < 0) return null;
	const start = html.indexOf('data-slot="section-nav-content"');
	assert.doesNotMatch(html.slice(0, from), /data-slot="section-nav-content"/, 'the tabs stay outside the list');
	const entries = [...html.slice(from, start).matchAll(/<a\b[^>]*href="#([\w-]+)"/g)].map((match) => match[1]);
	const drawn = [...html.slice(start).matchAll(/\sid="([\w-]+)"/g)].map((match) => match[1]);
	assert.deepEqual(drawn.filter((id) => entries.includes(id)), entries);
	return entries;
}

const host = (tab: string, more: object = {}, form: object | null = null) =>
	draw(HostPage, `/hosts/${HOST.id}?tab=${tab}`, { host: HOST, org: ORG, range: '1h', processSort: 'cpu', tab, metrics: [], canManageAccess: true, ...more }, form);

describe('the sections of a host’s tabs', () => {
	test('Overview: the charts are one section, and a snapshot is listed while it shows', () => {
		const alerts = { alertsMessage: 'x' };
		assert.deepEqual(listed(host('overview', alerts)), ['specs', 'disk-usage', 'charts', 'alerts']);
		const snapshot = { sampled_at: '2026-12-29T08:00:00Z', cpu_percent: 1, mem: null, load: null, temp_celsius: null, uptime_sec: 1, disks: [], top: [] };
		assert.deepEqual(listed(host('overview', alerts, { snapshot })), ['specs', 'snapshot', 'disk-usage', 'charts', 'alerts']);
	});

	test('Policy', () => {
		const policy = { policy: { policy: null, message: 'x' }, edgeMessage: 'x', accessMessage: 'x' };
		assert.deepEqual(listed(host('policy', policy)), ['policy', 'edge', 'access']);
	});

	test('Check: only once there is a report, with Docker’s lists under its name', () => {
		assert.equal(listed(host('check')), null);
		const report = (over: object = {}) =>
			parseHostCheck({ at: '2026-12-24T18:00:00Z', sampled_at: null, items: [], docker: { images_unused: 0, reclaimable: 0, containers_stopped: 0 }, image_cleanup: { state: 'on', more: false, error: null }, ...over });
		const check = (over?: object) => host('check', {}, { hostCheck: report(over) });
		const lists = ['check-look-heading', 'check-outside-heading', 'check-programs-heading'];
		assert.deepEqual(listed(check()), [...lists, 'check-images-heading', 'check-stopped-heading']);
		assert.deepEqual(listed(check({ docker: { error: 'timeout' } })), [...lists, 'check-images-heading']);
		assert.deepEqual(listed(check({ docker: { error: 'timeout' }, image_cleanup: { state: 'on', more: false, error: 'timeout' } })), [...lists, 'check-docker-heading']);
	});

	test('a short tab has no list', () => {
		assert.equal(listed(host('processes', { processes: null, processesMessage: null, serviceLinks: {} })), null);
		assert.equal(listed(host('ssh')), null);
	});
});

test('a project’s Settings list what this person sees', () => {
	const settings = (may: object) => draw(ProjectPage, `/projects/${PROJECT.id}?tab=settings`, { project: PROJECT, tab: 'settings', hosts: [], members: [], ...may });
	const kept = ['env-sets', 'files', 'registries', 'networks'];
	assert.deepEqual(listed(settings({ canOwner: true, canAdmin: true })), ['protection', 'log-limit', 'settings-name', 'settings-delete', ...kept]);
	assert.deepEqual(listed(settings({ canOwner: false, canAdmin: true })), ['protection', 'log-limit', ...kept]);
});

test('an organization’s Settings list what this person sees', () => {
	const settings = (org: object, canOwner = true) =>
		draw(OrgPage, `/orgs/${ORG.id}?tab=settings`, { org: { ...ORG, ...org }, tab: 'settings', canAdmin: true, canOwner, projects: LIST, hosts: LIST, members: LIST, domains: LIST, storage: null, storageMessage: null });
	const named = ['domains', 'backup-storage', 'settings-name', 'settings-handle', 'metrics-retention'];
	assert.deepEqual(listed(settings({})), [...named, 'settings-delete']);
	assert.deepEqual(listed(settings({}, false)), named);
	assert.deepEqual(listed(settings({ personal: true })), ['domains', 'backup-storage', 'metrics-retention']);
	assert.deepEqual(listed(settings({ personal: true, account: { name: 'ann-dev', github: true } })), ['domains', 'backup-storage', 'settings-handle', 'metrics-retention']);
});

test('an organization’s SSH tab has its list once the relay is set up', () => {
	const relay = { state: 'awake', last_seen_at: null, url: null, hosts: [], fingerprint: 'SHA256:abc', google_project: 'demo-project', set_by: { name: 'Ann', email: '', owner: true } };
	const setup = (held: object | null, left_hosts: object[]) => ({ left_hosts, relay: held, api: 'https://api.example.com', approve_at: 'https://approve.example.com', scripts: { host_setup: '', host_remove: '', server_start: '' } });
	const ssh = (held: object | null, left: object[] = []) => draw(RelayPage, `/orgs/${ORG.id}/relay`, { org: ORG, owner: true, hosts: [], setup: setup(held, left) });
	assert.equal(listed(ssh(null)), null);
	assert.deepEqual(listed(ssh(relay)), ['relay-list', 'relay-old', 'relay-remove']);
	assert.deepEqual(listed(ssh(relay, [{ host_id: ORG.id, name: 'db-1', left_at: '2027-01-01T00:00:00Z' }])), ['relay-left', 'relay-list', 'relay-old', 'relay-remove']);
	assert.equal(listed(ssh({ ...relay, google_project: 'deploybot-relay-abcdefgh' })), null);
});
