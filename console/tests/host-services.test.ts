import assert from 'node:assert/strict';
import { after, describe, test } from 'node:test';
import { isActionFailure } from '@sveltejs/kit';
import { searchRows, sortRows } from '@more-than-code/product-kit-web/data-table';
import { render } from 'svelte/server';
import type { CatalogAction, Host, Org, Project, ServiceRuntime } from '../src/lib/api-types.ts';
import { actions as hostActions, load as hostLoad } from '../src/lib/host-page.ts';
import {
	canRemoveContainer,
	hostServiceColumns,
	HOST_SERVICE_SORT,
	hostKindText,
	hostServiceControls,
	hostServiceHref,
	hostServiceMenu,
	hostServiceState,
	hostServicesSummary,
	removeContainerMessage,
	sortHostServices,
	type HostServiceRow
} from '../src/lib/host-services.ts';
import type { PageNote } from '../src/lib/host-view.ts';
import { i18n } from '../src/lib/i18n.ts';
import type { ServiceEntryRef } from '../src/lib/service-actions.ts';
import { catalogActionUrl } from '../src/lib/url.ts';
import HostPage from '../src/routes/hosts/[id]/+page.svelte';
import { copyHost, imageCatalogEntry, programCatalogEntry } from './copies.ts';
import { envelope, fakeEvent, installFetch, ORG, PROJECT, TOKEN, USER, type FetchCall } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const HOST = copyHost({ org_id: ORG.id });
const SHOP: Project = { ...PROJECT, id: '00000000-0000-4000-8000-000000000020', name: 'Shop', slug: 'shop' };
const ALL: CatalogAction[] = ['run', 'stop', 'restart', 'logs', 'status', 'deploy'];
const URL_TAB = `http://console.example/hosts/${HOST.id}?tab=services`;
const running: ServiceRuntime = { state: 'running', restarts: 0 };

function id(n: number): string {
	return `00000000-0000-4000-9000-${String(n).padStart(12, '0')}`;
}

function ref(my_actions: CatalogAction[] = ALL, kind: 'image' | 'program' = 'image', name = 'web'): ServiceEntryRef {
	return { name, kind, my_actions, runAs: '', shell: false, secrets: false };
}

/** An owned, running container of Lab's entry `web`. */
function row(overrides: Partial<HostServiceRow> = {}): HostServiceRow {
	return {
		id: id(1),
		name: 'web',
		source: 'owned',
		kind: 'container',
		ports: [80],
		health: null,
		last_seen_at: '2026-12-20T00:00:00Z',
		gone_at: null,
		display_name: null,
		owner_user: null,
		project_id: PROJECT.id,
		host_id: HOST.id,
		host_name: 'pi1',
		host_status: 'online',
		catalog_entry: 'web',
		container_name: 'deploybot-lab-web',
		image_digest: null,
		project_name: 'Lab',
		project: { id: PROJECT.id, canAdmin: true, canOrgAdmin: true },
		entry: ref(),
		runBlock: null,
		...overrides
	};
}

function menu(item: HostServiceRow, runtime: ServiceRuntime | null): string[] {
	return hostServiceMenu(item, runtime, { action() {}, remove() {} }).map((entry) => (entry === 'separator' ? '-' : (entry.key ?? entry.label)));
}

describe('the Services tab rows', () => {
	const shopWeb = row({ id: id(2), project_id: SHOP.id, project_name: 'Shop' });
	const labApi = row({ id: id(3), catalog_entry: 'api', container_name: 'x-api' });
	const goneApi = row({ id: id(4), catalog_entry: 'old', gone_at: '2026-12-01T00:00:00Z' });

	test('sort by project then service, with unnamed projects last', () => {
		const unnamed = row({ id: id(9), project_id: id(90), project_name: null, project: null });
		const sorted = sortHostServices([unnamed, shopWeb, row(), labApi]);
		assert.deepEqual(sorted.map((item) => item.id), [id(3), id(1), id(2), id(9)]);
		assert.deepEqual(sortRows(sorted, hostServiceColumns(), HOST_SERVICE_SORT).map((item) => item.id), [id(3), id(1), id(2), id(9)]);
		assert.deepEqual(sortRows(sorted, hostServiceColumns(), { key: 'project', dir: 'desc' }).map((item) => item.id), [id(9), id(2), id(3), id(1)]);
	});

	test('the line above the table counts only rows that are not gone', () => {
		assert.equal(hostServicesSummary([row(), labApi, shopWeb, goneApi]), '3 services from 2 projects');
		assert.equal(hostServicesSummary([row()]), '1 service from 1 project');
		assert.equal(hostServicesSummary([]), '0 services from 0 projects');
	});

	test('search', () => {
		assert.deepEqual(searchRows([row(), shopWeb], hostServiceColumns(), 'shop').map((item) => item.id), [id(2)]);
	});

	test('kind words', () => {
		assert.equal(hostKindText(row()), 'Container');
		assert.equal(hostKindText(row({ kind: 'systemd' })), 'Program');
		assert.equal(hostKindText(row({ kind: 'process' })), 'Program');
	});

	test('state words', () => {
		const text = (item: HostServiceRow, runtime: ServiceRuntime | null) => hostServiceState(item, runtime).text;
		assert.equal(hostServiceState(row(), null).loading, true);
		assert.equal(text(row(), running), 'Running');
		assert.deepEqual([hostServiceState(row(), { state: 'restarting', restarts: 7 })].map((s) => [s.text, s.restarts]), [['Restarting', 7]]);
		assert.equal(text(row(), { state: 'paused', restarts: 0 }), 'Paused');
		assert.equal(text(row(), { state: 'stopped', restarts: 0 }), 'Stopped');
		assert.equal(text(row(), { state: 'missing', restarts: null }), 'Missing');
		assert.equal(text(row(), { state: 'unknown', restarts: null }), 'No status');
		assert.equal(hostServiceState(row({ entry: null, gone_at: '2026-12-01T00:00:00Z' }), null).goneSince, '2026-12-01T00:00:00Z');
		// An offline host: a program's row says running, but nothing is known now.
		const offline = hostServiceState(row({ kind: 'systemd', entry: ref(ALL, 'program'), host_status: 'offline', runtime: running }), running);
		assert.deepEqual([offline.text, offline.detail], ['No status', 'Host offline.']);
	});
});

describe('the Services tab actions follow my_actions', () => {
	test('every grant, logs only, and none', () => {
		assert.deepEqual(menu(row(), running), ['state', 'restart', 'logs', 'project', 'remove']);
		// An org admin whose role:admin grant the project owner narrowed to logs.
		assert.deepEqual(menu(row({ entry: ref(['logs']) }), running), ['logs', 'project']);
		assert.deepEqual(menu(row({ entry: null }), running), ['project']);
	});

	test('a program has no Remove, and a project the person cannot open gives no link and no action', () => {
		assert.equal(canRemoveContainer(row({ entry: ref(ALL, 'program') })), false);
		assert.equal(hostServiceHref(row()), `/projects/${PROJECT.id}?tab=catalog&catalog.host=${HOST.id}&catalog.q=web`);
		assert.equal(hostServiceHref(row({ project: null })), null);
		assert.deepEqual(menu(row({ project: null }), running), []);
	});

	test('an offline host and a missing container block with a reason', () => {
		const blocked = (item: HostServiceRow, runtime: ServiceRuntime) =>
			hostServiceMenu(item, runtime, { action() {}, remove() {} }).flatMap((entry) => (entry !== 'separator' && entry.disabledReason ? [`${entry.key}: ${entry.disabledReason}`] : []));
		assert.deepEqual(blocked(row({ host_status: 'offline' }), { state: 'unknown', restarts: null }), ['state: Host offline.', 'remove: Host offline.']);
		assert.equal(blocked(row(), { state: 'missing', restarts: null }).length, 2);
	});

	test('the Remove confirmation says what stays', () => {
		assert.equal(removeContainerMessage(row()), "Removes the container from pi1. The entry stays in Lab's catalog. If the host's bot-agent is up to date, its previous copy is removed too, and a later rollback pulls that version from the registry again. Volumes are kept.");
	});
});

type LoadInput = { orgs?: Org[]; projects?: Project[]; host?: Host; url?: string };

function owned(n: number, project: Project, entry: string, extra: Record<string, unknown> = {}) {
	return { id: id(n), name: entry, source: 'owned', kind: 'container', ports: [80], health: null, gone_at: null, project_id: project.id, host_id: HOST.id, catalog_entry: entry, ...extra };
}

const STATUS = { container: 'x', state: 'running', exit_code: null, restart_count: 0, digest: null, ports: [80], started_at: null, health: null };

async function loadTab(input: LoadInput, services: unknown[], catalogs: Record<string, unknown[]>, other: (call: FetchCall) => Response | null = () => null) {
	const host = input.host ?? HOST;
	const calls = installFetch((call) => {
		const answer = other(call);
		if (answer) return answer;
		const path = call.url.pathname;
		if (path === `/v1/hosts/${host.id}`) return envelope(host);
		if (path === `/v1/hosts/${host.id}/services`) return envelope({ items: services, next_cursor: null });
		if (path === `/v1/hosts/${host.id}/jobs`) return envelope({ items: [], next_cursor: null });
		if (path === `/v1/orgs/${ORG.id}/projects`) return envelope({ items: [PROJECT, SHOP], next_cursor: null });
		const list = /^\/v1\/projects\/([^/]+)\/catalog$/.exec(path);
		if (list) return envelope({ items: catalogs[list[1]] ?? [], next_cursor: null });
		if (path.endsWith('/status')) return envelope(STATUS);
		return envelope(null, 503, 'unavailable', 'down');
	});
	const data = await hostLoad(
		fakeEvent({ url: input.url ?? URL_TAB, session: TOKEN, user: USER, orgs: input.orgs, projects: input.projects, params: { id: host.id } }).event as never
	);
	return { data: data as typeof data & { services?: { rows: HostServiceRow[]; notes: PageNote[] }; serviceStates?: Promise<Record<string, ServiceRuntime>> }, calls };
}

describe('the Services tab load', { concurrency: false }, () => {
	const originalFetch = globalThis.fetch;
	after(() => {
		globalThis.fetch = originalFetch;
	});

	test('an org admin sees two projects and no hand-run container; the same entry name keeps its own state', async () => {
		const services = [
			{ id: id(9), name: 'redis', source: 'discovered', kind: 'container', container_name: 'redis', ports: [], health: null },
			owned(2, SHOP, 'web'),
			owned(1, PROJECT, 'web')
		];
		const { data, calls } = await loadTab({ orgs: [ORG], projects: [] }, services, { [PROJECT.id]: [imageCatalogEntry('web', ALL, id(50))], [SHOP.id]: [imageCatalogEntry('web', ['logs'], id(50))] }, (call) =>
			call.url.pathname === `/v1/projects/${SHOP.id}/catalog/web/status` ? envelope({ ...STATUS, state: 'paused' }) : null
		);
		assert.equal(data.tab, 'services');
		assert.deepEqual(data.services?.rows.map((item) => [item.project_name, item.id]), [['Lab', id(1)], ['Shop', id(2)]]);
		assert.deepEqual(data.services?.rows.map((item) => item.entry?.my_actions ?? null), [ALL, ['logs']]);
		assert.deepEqual(data.services?.notes, []);
		const states = await data.serviceStates;
		assert.equal(states?.[id(1)]?.state, 'running');
		assert.equal(states?.[id(2)]?.state, 'paused');
		assert.equal(calls.filter((call) => call.url.pathname.endsWith('/status')).length, 2);
	});

	test('a deploy member gets the tab without org reads; a metrics-only member gets Overview and the note', async () => {
		const member = await loadTab({ projects: [{ ...PROJECT, role: 'viewer' }] }, [owned(1, PROJECT, 'web')], {});
		assert.equal(member.data.canSeeServices, true);
		assert.equal(member.calls.some((call) => call.url.pathname.startsWith('/v1/orgs/')), false);
		assert.deepEqual(member.data.services?.rows.map((item) => [item.project_name, item.project, item.entry]), [['Lab', { id: PROJECT.id, canAdmin: false, canOrgAdmin: false }, null]]);

		const metrics = await loadTab({ projects: [PROJECT], host: { ...HOST, access_level: 'metrics' } }, [], {});
		assert.equal(metrics.data.tab, 'overview');
		assert.equal(metrics.data.canSeeServices, false);
		assert.equal(metrics.calls.some((call) => call.url.pathname.endsWith('/services')), false);
		setPageUrl(URL_TAB);
		const html = render(HostPage, { props: { data: metrics.data as never, form: null } }).body;
		assert.match(html, /This link opens the Services tab of pi1/);
		assert.equal(html.includes('href="?tab=services"'), false);
	});

	test('a gone row goes only when its entry answers not_found', async () => {
		const gone = { gone_at: '2026-12-01T00:00:00Z' };
		const { data } = await loadTab(
			{ orgs: [ORG] },
			[owned(1, PROJECT, 'deleted', gone), owned(2, PROJECT, 'hidden', gone), owned(3, PROJECT, 'broken', gone), owned(4, PROJECT, 'web', gone)],
			{ [PROJECT.id]: [imageCatalogEntry('web', ALL, id(50))] },
			(call) => {
				if (call.url.pathname.endsWith('/catalog/deleted')) return envelope(null, 404, 'not_found', 'not found');
				if (call.url.pathname.endsWith('/catalog/hidden')) return envelope(null, 403, 'forbidden', 'forbidden');
				return null;
			}
		);
		assert.deepEqual(data.services?.rows.map((item) => item.catalog_entry), ['broken', 'hidden', 'web']);
	});

	test("a program's Start block follows its own project in the host's allowlist", async () => {
		const programs = { enabled: true, run_as: ['joe'], allow_shell: false, policy_hash: 'p', images: true, docker: true, files: false, logging: false, health_policy: false, secrets: false, projects: ['shop'], project_listed: true, shared_networks: null, env_hash: false };
		const { data } = await loadTab(
			{ orgs: [ORG], host: { ...HOST, programs } },
			[owned(1, PROJECT, 'api', { kind: 'systemd' }), owned(2, SHOP, 'api', { kind: 'systemd' })],
			{ [PROJECT.id]: [programCatalogEntry('api', ALL, id(50))], [SHOP.id]: [programCatalogEntry('api', ALL, id(50))] }
		);
		assert.deepEqual(data.services?.rows.map((item) => item.runBlock), ['block_project', null]);
	});

	test("a blocked Start's reason follows a change of language on the same page data", async () => {
		const blocked = row({ kind: 'systemd', entry: ref(ALL, 'program', 'api'), runBlock: 'block_project' });
		const reason = () => {
			const controls = hostServiceControls(blocked, { state: 'stopped', restarts: null });
			return controls != null && controls !== 'checking' ? controls.blockedReason : null;
		};
		const english = reason();
		assert.match(english ?? '', /[A-Za-z]/);
		try {
			await i18n.setLocale('zh-CN');
			assert.match(reason() ?? '', /\p{Script=Han}/u);
			assert.match(hostServiceState(row(), { state: 'unknown', restarts: null }).detail, /\p{Script=Han}。$/u);
			await i18n.setLocale('zh-TW');
			assert.match(reason() ?? '', /\p{Script=Han}/u);
		} finally {
			await i18n.setLocale('en');
		}
		assert.equal(reason(), english);
	});

	test('a catalog that cannot be read keeps the rows, with a note', async () => {
		const { data } = await loadTab({ orgs: [ORG] }, [owned(1, PROJECT, 'web', { gone_at: '2026-12-01T00:00:00Z' })], {}, (call) =>
			call.url.pathname.endsWith('/catalog') ? envelope(null, 503, 'unavailable', 'down') : null
		);
		assert.equal(data.services?.rows.length, 1);
		assert.deepEqual(data.services?.notes, [{ text: 'hsvc_catalogs_failed', count: 1 }]);
		assert.match(render(HostPage, { props: { data: data as never, form: null } }).body, /The catalog of 1 project could not be read/);
	});

	test('the tab lists only what a catalog deployed, with links and actions', async () => {
		// The host of docs/spec-host-programs-on-processes.md section 7, plus gone rows.
		const gone = { gone_at: '2026-12-01T00:00:00Z' };
		const { data } = await loadTab(
			{ orgs: [ORG] },
			[
				owned(1, PROJECT, 'web'),
				owned(2, PROJECT, 'worker', { kind: 'systemd' }),
				owned(3, PROJECT, 'old', gone),
				{ id: id(9), name: 'redis', source: 'discovered', kind: 'container', container_name: 'redis', ports: [6379], health: null },
				{ id: id(10), name: 'caddy', source: 'discovered', kind: 'systemd', ports: [80, 443], health: null },
				{ id: id(11), name: 'port-22', source: 'discovered', kind: 'process', owner_user: 'root', ports: [22], health: null },
				{ id: id(12), name: 'nginx', source: 'discovered', kind: 'process', ports: [8080], health: null, ...gone }
			],
			{ [PROJECT.id]: [imageCatalogEntry('web', ALL, id(50)), programCatalogEntry('worker', ALL, id(51)), imageCatalogEntry('old', ALL, id(52))] }
		);
		assert.deepEqual(data.services?.rows.map((item) => item.id), [id(3), id(1), id(2)]);
		assert.deepEqual(data.services?.notes, []);
		const states = await data.serviceStates;
		data.services?.rows.forEach((item) => (item.runtime ??= states?.[item.id]));
		setPageUrl(URL_TAB);
		const html = render(HostPage, { props: { data: data as never, form: null } }).body.replaceAll('&amp;', '&');
		assert.match(html, />2 services from 1 project</);
		assert.ok(html.includes(`href="/projects/${PROJECT.id}?tab=catalog&catalog.host=${HOST.id}&catalog.q=web"`));
		for (const label of ['Stop web on pi1', 'Restart web on pi1', 'Logs web on pi1', 'More actions for web']) assert.ok(html.includes(label), label);
		for (const text of ['redis', 'caddy', 'port 22', 'nginx', 'services-show', 'Not deployed by Deploybot']) assert.equal(html.includes(text), false, text);
	});

	test('a host with only found programs says nothing was deployed from a catalog', async () => {
		const { data } = await loadTab({ orgs: [ORG] }, [{ id: id(9), name: 'redis', source: 'discovered', kind: 'process', ports: [6379], health: null }], {});
		setPageUrl(URL_TAB);
		assert.match(render(HostPage, { props: { data: data as never, form: null } }).body, /Nothing has been deployed to this host from a catalog yet\./);
	});
});

describe('the Services tab action routes', { concurrency: false }, () => {
	const originalFetch = globalThis.fetch;
	after(() => {
		globalThis.fetch = originalFetch;
	});
	const KEY = '00000000-0000-4000-8000-00000000abcd';

	function post(name: string, project: string | null, form: Record<string, string>) {
		const target = new URL(URL_TAB);
		const search = project == null ? `?tab=services&/${name}` : catalogActionUrl(target, name, { id: project, canAdmin: false, canOrgAdmin: false });
		return hostActions[name](fakeEvent({ url: new URL(search, target).href, session: TOKEN, user: USER, params: { id: HOST.id }, form }).event as never);
	}

	test("each posts to the row's project, with this host", async () => {
		const wanted: Record<string, string> = { catalogRun: 'run', catalogStop: 'stop', catalogRestart: 'restart', catalogLogs: 'logs', catalogRemove: 'remove' };
		for (const [name, route] of Object.entries(wanted)) {
			const calls = installFetch(() => envelope(null, 409, 'conflict', 'busy'));
			const result = await post(name, SHOP.id, { name: 'web', host_id: HOST.id, entry_kind: 'image', idempotency_key: KEY, service_id: id(1) });
			assert.equal(isActionFailure(result), true, name);
			assert.equal(calls[0]?.url.pathname, `/v1/projects/${SHOP.id}/catalog/web/${route}`);
			assert.equal(calls[0]?.method, 'POST');
			assert.equal(JSON.parse(calls[0]?.body ?? '{}').host_id, HOST.id);
		}
	});

	test('no project, or one that is not an id, calls nothing', async () => {
		const calls = installFetch(() => envelope(null));
		for (const project of [null, '../me']) {
			await assert.rejects(async () => post('catalogStop', project, { name: 'web', host_id: HOST.id, idempotency_key: KEY }), (err: { status?: number }) => err.status === 404);
		}
		assert.equal(calls.length, 0);
	});
});
