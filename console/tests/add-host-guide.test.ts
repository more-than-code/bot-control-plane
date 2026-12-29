import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { render } from 'svelte/server';
import CommandBlock from '../src/lib/components/CommandBlock.svelte';
import ProjectPage from '../src/routes/projects/[id]/+page.svelte';
import HostsSection from '../src/routes/projects/[id]/HostsSection.svelte';
import type { Host } from '../src/lib/api-types.ts';
import { PROJECT, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const HOST: Host = {
	id: '00000000-0000-4000-8000-000000000080',
	org_id: PROJECT.org_id,
	name: 'pi5',
	node_type: 'pi',
	os: 'linux',
	arch: 'arm64',
	always_on: true,
	agent_version: '0.2.18',
	status: 'online',
	last_seen_at: '2026-10-26T10:01:00Z',
	enrolled_at: '2026-10-26T10:01:00Z',
	revoked_at: null,
	access_level: 'deploy',
	access: null,
	programs: null
};

/** The project page on the Hosts tab, as the server render shows it. */
function renderHosts(hasHosts: boolean, hostsMessage: string | null = null, canAdmin = true): string {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=hosts`);
	const data = {
		project: { ...PROJECT, role: canAdmin ? 'admin' : 'viewer' },
		userId: USER.id,
		message: null,
		tab: 'hosts' as const,
		canAdmin,
		canOwner: false,
		canOrgAdmin: canAdmin,
		hosts: hasHosts ? [HOST] : [],
		hostsOmitted: 0,
		hostsTruncated: false,
		hostsMessage,
		members: []
	};
	return render(ProjectPage, { props: { data: data as never, form: null as never } }).body;
}

test('Add a host is one button beside the page title, with or without hosts', () => {
	for (const html of [renderHosts(false), renderHosts(true)]) {
		assert.equal(html.split('Add a host').length - 1, 1);
		assert.match(html, /<button[^>]*data-dialog-trigger[^>]*>[\s\S]*?Add a host[\s\S]*No hosts yet|Add a host[\s\S]*<table/);
		assert.doesNotMatch(html, /install\.sh|<details/);
	}
});

const SECTION = { omitted: 0, truncated: false, projectId: PROJECT.id, orgId: PROJECT.org_id };

test('an empty host list says so once, and tells whoever may not add a host to ask an org admin', () => {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=hosts`);
	const admin = render(HostsSection, {
		props: { ...SECTION, hosts: [], canAdmin: true, canOrgAdmin: true, message: null, hostsMessage: null }
	}).body.replace(/<!--[\s\S]*?-->/g, '');
	// The button beside the page title is the only way to add one: the list does not say it again.
	assert.match(admin, /No hosts yet\./);
	assert.doesNotMatch(admin, /Add a host/);
	assert.equal(admin.includes('Ask an org admin'), false);

	// A project admin who is not an org admin cannot add hosts any more (api-v1 v1.24).
	const projectAdmin = render(HostsSection, {
		props: { ...SECTION, hosts: [], canAdmin: true, canOrgAdmin: false, message: null, hostsMessage: null }
	}).body.replace(/<!--[\s\S]*?-->/g, '');
	// The project admin's line is persistent above the table, not only in the empty state.
	assert.match(projectAdmin, /<p class="text-muted-foreground mb-4 text-sm">Ask an org admin to add a host\.<\/p>/);
	assert.match(projectAdmin, /No hosts yet\./);

	const viewer = render(HostsSection, {
		props: { ...SECTION, hosts: [], canAdmin: false, canOrgAdmin: false, message: null, hostsMessage: null }
	}).body.replace(/<!--[\s\S]*?-->/g, '');
	assert.match(viewer, /No hosts yet\. Ask an org admin to add a host\./);
	assert.equal(viewer.includes('Add a host'), false);
	assert.equal(viewer.includes('tab=tokens'), false);
});

test('the Hosts tab offers Add a host to an org admin only, with no token button', () => {
	const admin = renderHosts(false);
	assert.match(admin, /Add a host/);
	assert.doesNotMatch(admin, /create-join-token|Create join token|createToken|name="host_name_hint"/);

	const viewer = renderHosts(false, null, false);
	assert.equal(viewer.includes('Add a host'), false);
	assert.match(viewer.replace(/<!--[\s\S]*?-->/g, ''), /No hosts yet\. Ask an org admin to add a host\./);

	const server = readFileSync(new URL('../src/lib/project-page.ts', import.meta.url), 'utf8');
	// Settings also reads the hosts, for its Networks card (spec-agent-usability-1 H2), Databases for its form, and
	// Members to say what a person added to a project with a server can see there.
	assert.match(server, /tab === 'hosts' \|\| tab === 'catalog' \|\| \(tab === 'members' && canAdmin\) \|\| \(\(tab === 'settings' \|\| tab === 'databases'\) && canAdmin\)\n/);
	assert.equal(server.includes('join-tokens'), false);
});

test('CommandBlock copies the command and wraps a long line', () => {
	const command = `sudo ./install.sh enroll --server 'wss://api.example/${'a'.repeat(180)}' --runner`;
	const html = render(CommandBlock, {
		props: { command, label: 'Copy enrol command', ariaLabel: 'Enrol command' }
	}).body;
	const pre = html.match(/<pre\b[^>]*>/)?.[0] ?? '';
	assert.match(pre, /\bmin-w-0\b/);
	assert.match(pre, /\bbreak-all\b/);
	assert.match(pre, /\bwhitespace-pre-wrap\b/);
	assert.match(html, /class="grid min-w-0 max-w-full gap-2"/);
	assert.equal(html.includes(command), true);

	const source = readFileSync(new URL('../src/lib/components/CommandBlock.svelte', import.meta.url), 'utf8');
	assert.match(source, /<CopyButton value=\{command\} \{label\} \/>/);
});

test('a failed host list says so, not that there are no hosts to add', () => {
	const html = renderHosts(false, 'Could not load hosts.');
	assert.match(html, /role="alert"/);
	assert.match(html, /Could not load hosts\./);

	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=hosts`);
	for (const canAdmin of [true, false]) {
		const body = render(HostsSection, {
			props: { ...SECTION, hosts: [], canAdmin, canOrgAdmin: canAdmin, message: 'Could not load hosts.', hostsMessage: 'Could not load hosts.' }
		}).body;
		assert.match(body, /Could not load hosts\./);
		assert.equal(body.includes('Add a host'), false);
		assert.equal(body.includes('Ask an org admin'), false);
	}
});
