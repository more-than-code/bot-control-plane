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

const RELEASES = 'https://github.com/more-than-code/bot-agent/releases/latest';
const GUIDE = 'https://github.com/more-than-code/bot-agent/blob/main/docs/install.md';
function detailsOpen(html: string): boolean {
	const tag = html.match(/<details\b[^>]*>/)?.[0] ?? '';
	return /\sopen(?:="[^"]*")?(?=[\s>])/.test(tag);
}

function anchors(html: string): string[] {
	return [...html.matchAll(/<a\b[^>]*>/g)].map((match) => match[0]);
}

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

test('the add-a-host guide shows the slug and both links, and starts open with no hosts', () => {
	const open = renderHosts(false);
	assert.equal(detailsOpen(open), true);
	const guide = open.match(/<details\b[\s\S]*?<\/details>/)?.[0] ?? '';
	assert.equal(guide.match(/<li\b/g)?.length, 6);
	assert.match(
		open.replace(/<!--[\s\S]*?-->/g, ''),
		/<\/summary>\s*<p>Run the commands below on the host you are adding \(for example over ssh -t\)\. Needs bot-agent v0\.2\.22 or later: download the latest release\.<\/p>\s*<p>The host joins your organization when you approve it, and you choose this project's access then\.[^<]*<\/p>/
	);
	assert.match(open, /sudo \.\/install\.sh check --runner --project lab --image (?:'|&#39;)&lt;pattern(?:>|&gt;)(?:'|&#39;) --enable/);
	assert.match(open, /sudo \.\/install\.sh install --runner --project lab --image (?:'|&#39;)&lt;pattern(?:>|&gt;)(?:'|&#39;) --enable/);
	assert.match(open.replace(/<!--[\s\S]*?-->/g, ''), /Enrol from the bundle folder \(the install output's <code>next:<\/code> line has its full path\)\. It prints an <code>approve:<\/code> link/);
	assert.match(open, /sudo \.\/install\.sh enroll --server (?:'|&#39;)&lt;your server URL(?:>|&gt;)(?:'|&#39;) --runner --approve/);
	assert.equal(open.includes('Copy instructions for your AI agent'), true);
	assert.doesNotMatch(open, /join token|v0\.2\.7/i);
	assert.equal(open.includes('sha256sum -c'), true);
	assert.match(open, /The host appears in the list below as online\./);
	for (const href of [RELEASES, GUIDE]) {
		const tag = anchors(open).find((anchor) => anchor.includes(`href="${href}"`));
		assert.ok(tag, href);
		assert.match(tag, /rel="noopener noreferrer"/);
		assert.match(tag, /target="_blank"/);
	}
	assert.match(open, /latest bot-agent release<span class="sr-only"> \(opens in a new tab\)<\/span>/);
	assert.match(open, /Full guide, including troubleshooting<span class="sr-only"> \(opens in a new tab\)<\/span>/);

	const closed = renderHosts(true);
	assert.equal(detailsOpen(closed), false);
	assert.equal(closed.includes('--project lab'), true);
});

const SECTION = { omitted: 0, truncated: false, projectId: PROJECT.id, orgId: PROJECT.org_id };

test('an empty host list links an org admin to the Add a host card and tells everyone else to ask an org admin', () => {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=hosts`);
	const admin = render(HostsSection, {
		props: { ...SECTION, hosts: [], canAdmin: true, canOrgAdmin: true, message: null, hostsMessage: null }
	}).body.replace(/<!--[\s\S]*?-->/g, '');
	assert.match(admin, /No hosts yet\. <a\b[^>]*class="text-primary underline underline-offset-4"[^>]*href="#new-host"[^>]*>Add a host<\/a>/);
	assert.equal(admin.includes('hover:underline'), false);
	assert.equal(admin.includes('Ask an org admin'), false);

	// A project admin who is not an org admin cannot add hosts any more (api-v1 v1.24).
	const projectAdmin = render(HostsSection, {
		props: { ...SECTION, hosts: [], canAdmin: true, canOrgAdmin: false, message: null, hostsMessage: null }
	}).body.replace(/<!--[\s\S]*?-->/g, '');
	// The project admin's line is persistent above the table, not only in the empty state.
	assert.match(projectAdmin, /<p class="text-muted-foreground mb-4 text-sm">Ask an org admin to add a host\.<\/p>/);
	assert.match(projectAdmin, /No hosts yet\./);
	assert.equal(projectAdmin.includes('href="#new-host"'), false);

	const viewer = render(HostsSection, {
		props: { ...SECTION, hosts: [], canAdmin: false, canOrgAdmin: false, message: null, hostsMessage: null }
	}).body.replace(/<!--[\s\S]*?-->/g, '');
	assert.match(viewer, /No hosts yet\. Ask an org admin to add a host\./);
	assert.equal(viewer.includes('Add a host'), false);
	assert.equal(viewer.includes('tab=tokens'), false);
});

test('the Hosts tab shows the Add a host card to an org admin only, with no token button', () => {
	const admin = renderHosts(false);
	assert.match(admin, /id="new-host"/);
	assert.doesNotMatch(admin, /create-join-token|Create join token|createToken|name="host_name_hint"/);

	const viewer = renderHosts(false, null, false);
	assert.equal(viewer.includes('id="new-host"'), false);
	assert.equal(viewer.includes('Copy instructions for your AI agent'), false);
	assert.match(viewer.replace(/<!--[\s\S]*?-->/g, ''), /No hosts yet\. Ask an org admin to add a host\./);

	const server = readFileSync(new URL('../src/lib/project-page.ts', import.meta.url), 'utf8');
	// Settings also reads the hosts, for its Networks card (spec-agent-usability-1 H2), and Databases for its form.
	assert.match(server, /tab === 'hosts' \|\| tab === 'catalog' \|\| \(\(tab === 'settings' \|\| tab === 'databases'\) && canAdmin\)\n/);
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

test('a failed host list keeps the guide closed and omits the empty-host prompt', () => {
	const html = renderHosts(false, 'Could not load hosts.');
	assert.equal(detailsOpen(html), false);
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
