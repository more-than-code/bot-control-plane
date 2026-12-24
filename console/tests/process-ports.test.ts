import assert from 'node:assert/strict';
import { after, describe, test } from 'node:test';
import { searchRows } from '@more-than-code/product-kit-web/data-table';
import { render } from 'svelte/server';
import type { ProcessItem, Project } from '../src/lib/api-types.ts';
import { load as hostLoad } from '../src/lib/host-page.ts';
import { processColumns, type HostPage } from '../src/lib/host-view.ts';
import { processPorts, unnamedPortsText } from '../src/lib/process-ports.ts';
import Page from '../src/routes/hosts/[id]/+page.svelte';
import { copyHost } from './copies.ts';
import { envelope, fakeEvent, installFetch, ORG, PROJECT, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const HOST = copyHost({ org_id: ORG.id });
const TAB = `http://console.example/hosts/${HOST.id}?tab=processes`;

function id(n: number): string {
	return `00000000-0000-4000-9000-${String(n).padStart(12, '0')}`;
}

function proc(pid: number, name: string, service: number | null, started_at: string | null): ProcessItem {
	return { pid, process_name: name, user: name, cmdline: name, service_id: service == null ? null : id(service), cpu_usage: 1, memory_rss: 1, memory_usage: 1, num_threads: 1, started_at };
}

function found(n: number, name: string, ports: number[], extra: Record<string, unknown> = {}) {
	return { id: id(n), name, source: 'discovered', kind: 'process', ports, health: null, gone_at: null, project_id: null, host_id: HOST.id, ...extra };
}

const EARLY = '2026-12-01T00:00:00Z';
const LATE = '2026-12-01T00:00:05Z';
const GONE = { gone_at: '2026-12-02T00:00:00Z' };

const POSTGRES = [proc(900, 'postgres', 1, LATE), proc(1200, 'postgres', 1, EARLY), proc(901, 'postgres', 1, LATE)];
const WEB = { id: id(3), name: 'web', source: 'owned', kind: 'systemd', ports: [8080], health: null, gone_at: null, project_id: PROJECT.id, host_id: HOST.id, catalog_entry: 'web' };
const SERVICES = [
	found(1, 'postgresql-18-main', [5432, 5433], { kind: 'systemd', owner_user: 'postgres' }),
	found(2, 'nginx', [7000], GONE),
	WEB,
	found(4, 'port-2904', [2904], { owner_user: 'joe' }),
	found(5, 'port-22', [22], { owner_user: 'root' }),
	found(6, 'port-631', [631]),
	found(7, 'port-9999', [9999], { owner_user: 'joe', ...GONE })
];

async function loadTab(services: unknown[] | null, input: { admin?: boolean; projects?: Project[]; items?: ProcessItem[]; access?: 'metrics' } = {}): Promise<HostPage> {
	const host = input.access ? { ...HOST, access_level: input.access } : HOST;
	installFetch((call) => {
		const path = call.url.pathname;
		if (path === `/v1/hosts/${HOST.id}`) return envelope(host);
		if (path.endsWith('/processes')) return envelope({ sampled_at: EARLY, items: input.items ?? [...POSTGRES, proc(50, 'web', 3, EARLY), proc(60, 'sshd', null, EARLY)] });
		if (path.endsWith('/services')) return services ? envelope({ items: services, next_cursor: null }) : envelope(null, 403, 'forbidden', 'no');
		return envelope(null, 503, 'unavailable', 'down');
	});
	return (await hostLoad(
		fakeEvent({ url: TAB, session: TOKEN, user: USER, orgs: input.admin === false ? [] : [ORG], projects: input.projects ?? [PROJECT], params: { id: HOST.id } }).event as never
	)) as unknown as HostPage;
}

function html(data: HostPage): string {
	setPageUrl(TAB);
	return render(Page, { props: { data: data as never, form: null } }).body.replaceAll('&amp;', '&').replace(/<!--.*?-->/g, '');
}

describe('ports on the Processes tab', { concurrency: false }, () => {
	const originalFetch = globalThis.fetch;
	after(() => {
		globalThis.fetch = originalFetch;
	});

	test('a service shows its ports once, on its oldest process', () => {
		const links = { [id(1)]: { ports: [80, 443] }, [id(2)]: { ports: [] } };
		assert.deepEqual([...processPorts(POSTGRES, links)], [[1200, '80, 443']]);
		assert.deepEqual([...processPorts([proc(9, 'a', 1, LATE), proc(7, 'a', 1, LATE)], links)], [[7, '80, 443']]);
		assert.deepEqual([...processPorts([proc(7, 'a', 1, null), proc(9, 'a', 1, LATE)], links)], [[9, '80, 443']]);
		assert.deepEqual([...processPorts([proc(7, 'a', 2, EARLY), proc(8, 'b', 5, EARLY), proc(9, 'c', null, EARLY)], links)], []);
	});

	test('the line names each port and its user', () => {
		assert.equal(unnamedPortsText([{ port: 22, user: 'root' }, { port: 631, user: null }]), '22 (root), 631');
	});

	test('a found program has its name without a link, its ports are searchable, and unnamed ports are in the line', async () => {
		const data = await loadTab(SERVICES);
		assert.equal(data.serviceLinks[id(1)]?.href, null);
		const items = data.processes?.items ?? [];
		const columns = processColumns(data.serviceLinks, processPorts(items, data.serviceLinks));
		assert.deepEqual(searchRows(items, columns, '5432').map((row) => row.pid), [1200]);
		const body = html(data);
		assert.equal([...body.matchAll(/postgresql-18-main/g)].length >= 3, true);
		assert.doesNotMatch(body, /<a\b[^>]*>postgresql-18-main<\/a>/);
		assert.equal([...body.matchAll(/5432, 5433/g)].length, 1);
		assert.match(body, new RegExp(`<a\\b[^>]*href="/projects/${PROJECT.id}\\?tab=catalog&catalog\\.host=${HOST.id}&catalog\\.q=web"[^>]*>web</a>`));
		assert.match(body, /Ports in use by a program the agent cannot name: 22 \(root\), 631, 2904 \(joe\)</);
		assert.equal(body.includes('nginx') || body.includes('9999'), false);
	});

	test('a gone service has no ports, and no unnamed port leaves the line out', async () => {
		const data = await loadTab([found(1, 'postgresql-18-main', [5432], GONE)]);
		const body = html(data);
		assert.equal(body.includes('5432'), false);
		assert.equal(body.includes('data-unnamed-ports'), false);
	});

	test('the unnamed ports show without a process sample', async () => {
		const body = html(await loadTab(SERVICES, { items: [] }));
		assert.match(body, /cannot name: 22 \(root\)/);
	});

	test('a deploy member sees only the ports the services route gives them; a metrics member and a refused read see none', async () => {
		const member = await loadTab([WEB], { admin: false });
		const body = html(member);
		assert.match(body, />8080</);
		assert.equal(body.includes('5432') || body.includes('data-unnamed-ports'), false);
		for (const data of [await loadTab(SERVICES, { admin: false, access: 'metrics' }), await loadTab(null)]) {
			assert.deepEqual([data.serviceLinks, data.unnamedPorts], [{}, []]);
			assert.equal(html(data).includes('data-unnamed-ports'), false);
		}
	});
});
