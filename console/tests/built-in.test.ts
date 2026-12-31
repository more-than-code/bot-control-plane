import assert from 'node:assert/strict';
import { after, describe, test } from 'node:test';
import { searchRows, sortRows } from '@more-than-code/product-kit-web/data-table';
import { render } from 'svelte/server';
import type { Host, HostEdge } from '../src/lib/api-types.ts';
import { BUILT_IN_KIND, builtInChanging, builtInColumns, builtInCounts, builtInName, webServerLine, webServerRow, type BuiltInLine, type BuiltInRow } from '../src/lib/built-in.ts';
import { load as hostLoad } from '../src/lib/host-page.ts';
import { i18n } from '../src/lib/i18n.ts';
import { parseHost } from '../src/lib/shape.ts';
import HostPage from '../src/routes/hosts/[id]/+page.svelte';
import { copyHost, copyRow, entryDetail, entryRowOf, entryToggle, renderCopies } from './copies.ts';
import { envelope, fakeEvent, installFetch, ORG, PROJECT, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const ID = 'built-in:web-server';
const IMAGE = 'docker.io/library/caddy:2.11.9';
const TWO = '00000000-0000-4000-8000-0000000000ab';
const PROGRAMS = {
	enabled: true, run_as: ['joe'], allow_shell: false, policy_hash: 'p', images: true, docker: true, files: false, logging: false, health_policy: false,
	secrets: false, project_listed: true, shared_networks: null, env_hash: false, edge: { enabled: true, image: IMAGE }
};

type Edge = NonNullable<Host['edge']>;
function edgeHost(edge: Partial<Edge> | null = {}, overrides: Partial<Host> = {}): Host {
	return copyHost({ programs: PROGRAMS as unknown as Host['programs'], edge: edge && { enabled: true, status: 'applied', ...edge }, ...overrides });
}
const notAllowed = { programs: { ...PROGRAMS, edge: { enabled: false, image: IMAGE } } as unknown as Host['programs'] };
const line = (host: Host, extra = {}) => webServerLine(host, extra) as BuiltInLine;
const EDGE: HostEdge = { available: true, enabled: true, status: 'applied', detail: null, config_hash: 'c', applied_at: '2026-12-01T00:00:00Z', routes: 3 } as unknown as HostEdge;

describe('the web server on one host', () => {
	test('state and action follow the switch and the last report', () => {
		const shown = (host: Host) => [line(host).state, line(host).action];
		assert.deepEqual(shown(edgeHost()), ['running', 'stop']);
		assert.deepEqual(shown(edgeHost({ enabled: false, status: 'off' })), ['off', 'deploy']);
		assert.deepEqual(shown(edgeHost({ status: 'pending' })), ['starting', null]);
		assert.deepEqual(shown(edgeHost({ enabled: false, status: 'pending' })), ['stopping', null]);
		assert.deepEqual(shown(edgeHost({ status: 'error' })), ['problem', 'stop']);
	});

	test('on, but the host does not allow it: a problem that says so', () => {
		const shown = line(edgeHost({ status: 'off' }, notAllowed));
		assert.equal(shown.state, 'problem');
		assert.notEqual(shown.detail, '');
		assert.equal(shown.allowed, false);
	});

	test('an offline host has no status when it is on, and blocks its action with a reason', () => {
		const on = line(edgeHost({}, { status: 'offline' }));
		assert.equal(on.state, 'noStatus');
		assert.ok(on.blockedReason);
		const off = line(edgeHost({ enabled: false, status: 'off' }, { status: 'offline' }));
		assert.equal(off.state, 'off');
		assert.ok(off.blockedReason);
	});

	test('its log shows while it is on, on a server that answers and whose agent can send it', () => {
		assert.equal(line(edgeHost({ logs: true })).logs, true);
		assert.equal(line(edgeHost({ logs: true, status: 'error' })).logs, true);
		assert.equal(line(edgeHost()).logs, false);
		assert.equal(line(edgeHost({ logs: true, enabled: false, status: 'off' })).logs, false);
		assert.equal(line(edgeHost({ logs: true }, { status: 'offline' })).logs, false);
	});

	test('no line for a revoked host, an agent without it, or an API that does not say', () => {
		assert.equal(webServerLine(edgeHost({}, { revoked_at: '2026-12-01T00:00:00Z' })), null);
		assert.equal(webServerLine(edgeHost({ enabled: false, status: 'off' }, { programs: null })), null);
		assert.equal(webServerLine(edgeHost(null)), null);
	});

	test('a container gone after the last apply is a problem; an older end is not', () => {
		assert.equal(line(edgeHost(), { edge: EDGE, goneAt: '2026-12-02T00:00:00Z' }).state, 'problem');
		assert.equal(line(edgeHost(), { edge: EDGE, goneAt: '2026-11-30T00:00:00Z' }).state, 'running');
		assert.equal(line(edgeHost(), { goneAt: '2026-12-02T00:00:00Z' }).state, 'running');
	});

	test('the page reads again only while one is on its way', () => {
		assert.equal(builtInChanging([line(edgeHost())]), false);
		assert.equal(builtInChanging([line(edgeHost()), line(edgeHost({ status: 'pending' }))]), true);
	});
});

test('a host read keeps a good edge and drops an odd one', () => {
	const base = copyHost() as unknown as Record<string, unknown>;
	assert.deepEqual(parseHost({ ...base, edge: { enabled: true, status: 'applied' } })?.edge, { enabled: true, status: 'applied', logs: false });
	assert.equal(parseHost({ ...base, edge: { enabled: true, status: 'applied', logs: true } })?.edge?.logs, true);
	assert.equal(parseHost({ ...base, edge: { enabled: true, status: 'applied', logs: 'yes' } })?.edge?.logs, false);
	for (const edge of [undefined, null, 'on', { enabled: true }, { enabled: true, status: 'new' }]) {
		const host = parseHost({ ...base, edge });
		assert.ok(host);
		assert.equal(host.edge ?? null, null);
	}
});

test('counts come worst first', () => {
	const row = webServerRow([edgeHost(), edgeHost({ status: 'error' }, { id: TWO, name: 'pi2' })]);
	assert.deepEqual(builtInCounts(row.lines).map((count) => count.tone), ['down', 'up']);
});

test('among other rows: found by its other names and hosts, last where it has no value', () => {
	type Own = { name: string; at: string };
	const columns = builtInColumns<Own>(
		[
			{ key: 'name', label: 'Name', value: (row) => row.name, sortable: true },
			{ key: 'at', label: 'At', value: (row) => row.at, sortable: true }
		],
		(key, row) => (key === 'name' ? builtInName(row.builtIn) : null)
	);
	const rows: (Own | BuiltInRow)[] = [webServerRow([edgeHost()]), { name: 'api', at: '1' }, { name: 'zed', at: '2' }];
	const names = (list: readonly (Own | BuiltInRow)[]) => list.map((row) => ('builtIn' in row ? row.id : row.name));
	for (const q of ['caddy', 'edge', 'pi1', 'web server', 'built-in']) assert.deepEqual(names(searchRows(rows, columns, q)), [ID], q);
	assert.deepEqual(names(sortRows(rows, columns, { key: 'name', dir: 'asc' })), ['api', ID, 'zed']);
	assert.deepEqual(names(sortRows(rows, columns, { key: 'at', dir: 'desc' })), ['zed', 'api', ID]);
	assert.deepEqual(names(sortRows(rows, columns, { key: 'at', dir: 'asc' })), ['api', 'zed', ID]);
});

describe('Catalog & services', () => {
	const URL_OF = (query: string) => `http://console.example/projects/${PROJECT.id}?tab=catalog&${query}`;
	const page = (props: Record<string, unknown> = {}) => renderCopies({ rows: [copyRow()], builtInHosts: [edgeHost()], ...props });

	test('lists it with its state, and offers no Stop to anyone', () => {
		const html = page({ canOrgAdmin: true, initialOpen: [ID] });
		const row = entryRowOf(html, ID);
		assert.match(row, /Web server/);
		assert.match(row, /Built-in/);
		assert.match(row, /1 running/);
		assert.doesNotMatch(html, /Stop Web server/);
	});

	test('Logs is for owners and admins of the organization, and needs an agent that can send it', () => {
		const logs = /aria-label="[^"]*Logs[^"]*"[^>]*|data-logs-slot/;
		const builtInHosts = [edgeHost({ logs: true })];
		const body = (props: Record<string, unknown>) => entryDetail(page({ initialOpen: [ID], ...props }), ID).body;
		assert.match(body({ builtInHosts, canOrgAdmin: true }), logs);
		assert.doesNotMatch(body({ builtInHosts, canAdmin: true }), logs);
		assert.doesNotMatch(body({ canOrgAdmin: true }), logs);
	});

	test('Deploy is for owners and admins of the organization', () => {
		const builtInHosts = [edgeHost({ enabled: false, status: 'off' })];
		const deploy = /aria-label="Deploy Web server on pi1"/;
		assert.match(entryDetail(page({ builtInHosts, canOrgAdmin: true, initialOpen: [ID] }), ID).body, deploy);
		assert.doesNotMatch(page({ builtInHosts, canAdmin: true, initialOpen: [ID] }), deploy);
	});

	test('a project with no entries still shows it, and says there are none', () => {
		const html = renderCopies({ rows: [], entries: [], builtInHosts: [edgeHost()] });
		assert.match(html, /data-catalog-none/);
		assert.ok(entryRowOf(html, ID));
	});

	test('a project with no hosts shows it without an arrow', () => {
		const html = renderCopies({ rows: [], entries: [], hosts: [], builtInHosts: [] });
		assert.match(entryRowOf(html, ID), /No host/);
		assert.equal(entryToggle(html, ID), '');
	});

	test('the public demo, which passes no hosts for it, lists none', () => {
		assert.equal(entryRowOf(renderCopies({ rows: [copyRow()] }), ID), '');
	});

	test('the kind and host filters', () => {
		const only = page({ url: URL_OF(`catalog.kind=${BUILT_IN_KIND}`) });
		assert.ok(entryRowOf(only, ID));
		assert.equal(entryRowOf(only, 'web'), '');
		assert.equal(entryRowOf(page({ url: URL_OF('catalog.kind=service') }), ID), '');
		// Two hosts, only one of them with an agent that knows it.
		const hosts = [copyHost(), copyHost({ id: TWO, name: 'pi2' })];
		const builtInHosts = [edgeHost(), copyHost({ id: TWO, name: 'pi2' })];
		assert.equal(entryRowOf(page({ hosts, builtInHosts, url: URL_OF(`catalog.host=${TWO}`) }), ID), '');
		assert.match(entryToggle(page({ hosts, builtInHosts, url: URL_OF(`catalog.host=${hosts[0].id}`) }), ID), /aria-expanded="true"/);
	});
});

describe('the Services tab of a host', { concurrency: false }, () => {
	const originalFetch = globalThis.fetch;
	after(() => {
		globalThis.fetch = originalFetch;
	});

	async function tab(host: Host, options: { admin?: boolean; edge?: unknown; goneAt?: string } = {}) {
		const url = `http://console.example/hosts/${host.id}?tab=services`;
		const found = { id: TWO, name: 'deploybot-edge', source: 'discovered', kind: 'container', container_name: 'deploybot-edge', ports: [80, 443], health: null, gone_at: options.goneAt ?? null };
		const calls = installFetch((call) => {
			const path = call.url.pathname;
			if (path === `/v1/hosts/${host.id}`) return envelope(host);
			if (path === `/v1/hosts/${host.id}/services`) return envelope({ items: [found], next_cursor: null });
			if (path === `/v1/hosts/${host.id}/edge`) return options.edge ? envelope(options.edge) : envelope(null, 503, 'unavailable', 'down');
			if (path === `/v1/orgs/${ORG.id}/projects`) return envelope({ items: [PROJECT], next_cursor: null });
			return envelope(null, 503, 'unavailable', 'down');
		});
		const member = options.admin === false;
		const data = await hostLoad(fakeEvent({ url, session: TOKEN, user: USER, orgs: member ? [] : [ORG], projects: member ? [PROJECT] : [], params: { id: host.id } }).event as never);
		setPageUrl(url);
		return { html: render(HostPage, { props: { data: data as never, form: null } }).body, calls };
	}

	const own = (edge: Partial<Edge> = {}, overrides: Partial<Host> = {}) => edgeHost(edge, { org_id: ORG.id, ...overrides });

	test('owners and admins see it with Stop, counted in the summary', async () => {
		const { html } = await tab(own(), { edge: EDGE });
		assert.match(html, /data-built-in="web-server"/);
		assert.match(html, /aria-label="Stop Web server on pi1"/);
		assert.match(html, /0 services from 0 projects, 1 built-in/);
	});

	test('a project member sees its state only, and its detail is not asked for', async () => {
		const { html, calls } = await tab(own(), { admin: false });
		assert.match(html, /data-built-in="web-server"/);
		assert.doesNotMatch(html, /Stop Web server/);
		assert.equal(calls.some((call) => call.url.pathname.endsWith('/edge')), false);
	});

	test('off: Deploy, and not counted', async () => {
		const { html } = await tab(own({ enabled: false, status: 'off' }), { edge: { ...EDGE, enabled: false, status: 'off' } });
		assert.match(html, /aria-label="Deploy Web server on pi1"/);
		assert.doesNotMatch(html, /1 built-in/);
	});

	test('a container that is gone shows as a problem; a failed detail read keeps the row', async () => {
		assert.match((await tab(own(), { edge: EDGE, goneAt: '2026-12-02T00:00:00Z' })).html, />\s*Problem\s*</);
		assert.match((await tab(own())).html, /aria-label="Stop Web server on pi1"/);
	});

	test('an agent too old to know it: no row', async () => {
		assert.doesNotMatch((await tab(own({ enabled: false, status: 'off' }, { programs: null }))).html, /data-built-in="web-server"/);
	});
});

test('its name follows the language', async () => {
	try {
		await i18n.setLocale('zh-CN');
		assert.match(builtInName('web-server'), /\p{Script=Han}/u);
	} finally {
		await i18n.setLocale('en');
	}
});
