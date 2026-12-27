import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import type { CatalogEntry, Host } from '../src/lib/api-types.ts';
import FirstSteps from '../src/lib/components/FirstSteps.svelte';
import { connectedHost, firstSteps, mcpAddCommand } from '../src/lib/first-steps.ts';
import { openHelp } from '../src/lib/help.ts';
import { i18n } from '../src/lib/i18n.ts';
import ProjectPage from '../src/routes/projects/[id]/+page.svelte';
import { PROJECT, USER } from './harness.ts';
import { page, setPageUrl } from './stubs/app-state.ts';

const MCP = 'https://mcp.example/mcp';
const host = (change: Partial<Host> = {}): Host => ({
	id: '00000000-0000-4000-8000-000000000081',
	org_id: PROJECT.org_id,
	name: 'web-1',
	node_type: 'vps',
	os: 'linux',
	arch: 'amd64',
	always_on: true,
	agent_version: '0.2.26',
	status: 'online',
	last_seen_at: '2026-12-27T01:00:00Z',
	enrolled_at: '2026-12-27T01:00:00Z',
	revoked_at: null,
	access_level: 'deploy',
	access: null,
	programs: null,
	...change
});
const entry = (last: string | null | undefined) => ({ last_deployed_at: last }) as unknown as CatalogEntry;
const list = (items: CatalogEntry[], change = {}) => ({ items, omitted: 0, truncated: false, ...change });
const plain = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '');

describe('when First steps shows (docs/spec-first-steps.md)', () => {
	test('only for a project that provably never deployed', () => {
		assert.deepEqual(firstSteps(list([])), { hasEntry: false });
		assert.deepEqual(firstSteps(list([entry(null)])), { hasEntry: true });
		assert.equal(firstSteps(list([entry(null), entry('2026-12-01T00:00:00Z')])), null);
		// Not provable: a failed read, a row left out, a cut list, an API that does not say.
		assert.equal(firstSteps(null), null);
		assert.equal(firstSteps(list([], { omitted: 1 })), null);
		assert.equal(firstSteps(list([], { truncated: true })), null);
		assert.equal(firstSteps(list([entry(undefined)])), null);
	});

	test('a server counts once it was seen and is not revoked, one with deploy access first', () => {
		assert.equal(connectedHost([]), null);
		assert.equal(connectedHost([host({ last_seen_at: null }), host({ status: 'revoked' })]), null);
		assert.equal(connectedHost([host({ name: 'a', access_level: 'metrics' })])?.name, 'a');
		assert.equal(connectedHost([host({ name: 'a', access_level: 'metrics' }), host({ name: 'b', status: 'offline' })])?.name, 'b');
	});
});

describe('the First steps card', () => {
	const show = (props: object) => {
		setPageUrl(`http://console.example/projects/${PROJECT.id}`);
		return plain(render(FirstSteps, { props }).body);
	};
	const current = (html: string) => html.match(/aria-current="step"[\s\S]*?<h3[^>]*>([^<]*)</)?.[1];

	test('one step is current, and what is done is ticked with its name', () => {
		assert.equal(current(show({})), 'Create a project');
		const two = show({ project: PROJECT });
		assert.equal(current(two), 'Connect a server');
		assert.match(two, /Done<\/span>[\s\S]*Create a project: /);
		assert.match(two, /<button[^>]*>[\s\S]*Add a host[\s\S]*Waiting for your server/);
		assert.match(two, /What goes on my server\?[\s\S]*How do I undo it\?/);
		// A server that joins does not take the open Add a host screen away: step 2 holds it.
		assert.equal(current(show({ project: PROJECT, host: host(), hosts: [host()], adding: true })), 'Connect a server: web-1');
		const three = show({ project: PROJECT, host: host() });
		assert.equal(current(three), 'Deploy your app');
		assert.match(three, /role="status">Connect a server: web-1</);
		assert.match(three, new RegExp(`href="/projects/${PROJECT.id}\\?tab=catalog"[^>]*>Add your app<`));
		assert.doesNotMatch(three, /What goes on my server/);
	});

	test('someone who may not do the step is told who can', () => {
		const ask = show({ project: PROJECT, canConnect: false });
		assert.match(ask, /Ask an admin of the organization to connect a server\./);
		assert.doesNotMatch(ask, /Add a host|Waiting for your server|What goes on my server/);
		assert.match(show({ project: PROJECT, host: host(), canDeploy: false }), /Ask the project(?:'|&#39;)s owner to add an app\./);
		const metrics = show({ project: PROJECT, host: host({ access_level: 'metrics' }) });
		assert.match(metrics, /may only read its metrics[\s\S]*href="\/hosts\/00000000-0000-4000-8000-000000000081"[^>]*>Open the host</);
	});

	test('an app that is ready to deploy, and the way over MCP', () => {
		const data = page.data as Record<string, unknown>;
		try {
			assert.doesNotMatch(show({ project: PROJECT, host: host() }), /Or ask your AI agent/);
			data.mcpUrl = MCP;
			const html = show({ project: PROJECT, host: host(), hasEntry: true });
			assert.match(html, /your app is in the catalog[\s\S]*>Open the catalog</);
			assert.ok(html.includes(`>${mcpAddCommand(MCP)}</code>`));
		} finally {
			delete data.mcpUrl;
		}
	});

	test('is in Simplified and Traditional Chinese', async () => {
		try {
			for (const lang of ['zh-CN', 'zh-TW'] as const) {
				await i18n.setLocale(lang);
				for (const props of [{}, { project: PROJECT }, { project: PROJECT, host: host() }]) {
					assert.doesNotMatch(show(props), />[^<]*\b(?:Stuck|Connect|Deploy your|Create|Waiting|Myself)\b[^<]*</, lang);
				}
			}
		} finally {
			await i18n.setLocale('en');
		}
	});

	test('Get help writes to support until Help and feedback is live', () => {
		const before = Object.getOwnPropertyDescriptor(globalThis, 'location');
		let opened = '';
		Object.defineProperty(globalThis, 'location', { configurable: true, value: { assign: (url: string) => (opened = url) } });
		try {
			openHelp({ topic: 'host', projectId: PROJECT.id });
		} finally {
			if (before) Object.defineProperty(globalThis, 'location', before);
			else delete (globalThis as { location?: unknown }).location;
		}
		assert.equal(opened, 'mailto:support@deploybot.dev');
	});
});

describe('First steps on the Hosts tab', () => {
	const tab = (change: object) => {
		setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=hosts`);
		const data = {
			project: { ...PROJECT, role: 'admin' },
			userId: USER.id,
			message: null,
			tab: 'hosts' as const,
			canAdmin: true,
			canOwner: true,
			canOrgAdmin: true,
			hosts: [] as Host[],
			hostsOmitted: 0,
			hostsTruncated: false,
			hostsMessage: null as string | null,
			members: [],
			steps: { hasEntry: false } as { hasEntry: boolean } | null,
			...change
		};
		return plain(render(ProjectPage, { props: { data: data as never, form: null as never } }).body);
	};
	const count = (html: string, part: string) => html.split(part).length - 1;

	test('takes the place of the empty table, with one Add a host on the page', () => {
		const html = tab({});
		assert.match(html, /First steps/);
		assert.equal(count(html, 'Add a host'), 1);
		assert.doesNotMatch(html, /No hosts yet|<table/);
		const joined = tab({ hosts: [host()] });
		assert.match(joined, /Add a host[\s\S]*First steps[\s\S]*Connect a server: web-1[\s\S]*<table/);
		assert.equal(count(joined, 'Add a host'), 1);
	});

	test('a project in use, or a host list that was not read whole, has no card', () => {
		for (const change of [{ steps: null }, { hostsMessage: 'Could not load hosts.' }, { hostsOmitted: 1 }, { hostsTruncated: true }]) {
			assert.doesNotMatch(tab(change), /First steps/, JSON.stringify(change));
		}
	});

	test('source: only a project admin\'s load reads the catalog for it', () => {
		const load = readFileSync(new URL('../src/lib/project-page.ts', import.meta.url), 'utf8');
		assert.match(load, /tab === 'hosts' && canAdmin \? readFirstSteps\(event, id\) : null/);
	});
});
