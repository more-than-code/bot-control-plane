import assert from 'node:assert/strict';
import { afterEach, describe, test } from 'node:test';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import type { CatalogAction, ImageEntry, ProjectServiceRow } from '../src/lib/api-types.ts';
import { browserEvent } from '../src/lib/browser-event.ts';
import { countdown, demoMove, isDemoPage, lastMinutes, parseDemo, secondsLeft } from '../src/lib/demo.ts';
import { load as projectLoad } from '../src/lib/project-page.ts';
import { entryMenuItems } from '../src/lib/row-menu.ts';
import RootLayout from '../src/routes/+layout.svelte';
import CatalogSection from '../src/routes/projects/[id]/CatalogSection.svelte';
import ProjectPage from '../src/routes/projects/[id]/+page.svelte';
import { PROJECT, SHELL, USER, envelope, installFetch } from './harness.ts';
import { page, setPageUrl, setRouteId } from './stubs/app-state.ts';

// The public demo's view-only console, docs/spec-public-demo.md Part B.

const HOST_ID = '00000000-0000-4000-8000-0000000000aa';
const VIEWER = { ...PROJECT, role: 'viewer' as const };
const demo = { endsAt: performance.now() + 452_000, backUrl: '/' };

afterEach(() => {
	page.data = {};
});

describe('when the demo mode is on', () => {
	const me = { demo: { ends_in_seconds: 452, back_url: '/' } };

	test('only with the demo app\'s tag and `demo` in /v1/me', () => {
		assert.deepEqual(parseDemo(me, true, 1000), { endsAt: 453_000, backUrl: '/' });
		assert.equal(parseDemo(me, false, 1000), null);
		assert.equal(parseDemo({}, true, 1000), null);
		assert.equal(isDemoPage({ querySelector: () => null }), false);
		assert.equal(isDemoPage(null), false);
		assert.equal(isDemoPage({ querySelector: (s: string) => (s.includes('deploybot-demo') ? ({} as Element) : null) } as never), true);
	});

	test('the way back is a path on the same origin, or `demo` is ignored', () => {
		const back = (back_url: unknown) => parseDemo({ demo: { ends_in_seconds: 5, back_url } }, true, 0)?.backUrl ?? null;
		assert.equal(back('/?ended=1'), '/?ended=1');
		for (const bad of ['//evil.example', '/\\evil.example', 'https://evil.example', 'javascript:alert(1)', '/\t/evil.example', '/%2f', '', 'demo', null, 5])
			assert.equal(back(bad), null, String(bad));
		for (const seconds of ['5', null, Number.NaN, Infinity]) assert.equal(parseDemo({ demo: { ends_in_seconds: seconds, back_url: '/' } }, true, 0), null);
	});

	test('the clock', () => {
		assert.equal(secondsLeft({ endsAt: 10_500, backUrl: '/' }, 10_000), 1);
		assert.equal(secondsLeft({ endsAt: 9_000, backUrl: '/' }, 10_000), 0);
		assert.equal(countdown(452), '7:32');
		assert.equal(countdown(5), '0:05');
		assert.deepEqual([121, 120].map(lastMinutes), [false, true]);
	});

	test('a visitor stays on their own project; sign-in means that the visit is over', () => {
		const to = (id: string | null, params: Record<string, string> = {}, pathname = '/x') => demoMove({ url: { pathname }, route: { id }, params }, [PROJECT.id]);
		assert.equal(to('/projects/[id]', { id: PROJECT.id }), 'stay');
		assert.equal(to('/projects/[id]', { id: HOST_ID }), 'cancel');
		assert.equal(to('/hosts/[id]', { id: PROJECT.id }), 'cancel');
		assert.equal(to(null), 'cancel');
		assert.equal(to('/signin'), 'leave');
		// "Back to the demo" reloads the page, so SvelteKit gives no route for it.
		assert.equal(to(null, {}, '/'), 'leave');
		assert.equal(to('/', {}, '/'), 'leave');
		assert.equal(demoMove(null, []), 'stay');
	});
});

describe('the frame', () => {
	const children = createRawSnippet(() => ({ render: () => '<p>child</p>' }));
	const layout = (extra: object) => {
		setPageUrl(`http://console.example/projects/${PROJECT.id}`);
		setRouteId('/projects/[id]');
		return render(RootLayout, { props: { children, data: { ...SHELL, timeZone: 'UTC', whatsNew: { version: '1' }, assistant: true, ...extra } as never } }).body;
	};

	test('the strip, and no account menu, bell, help, header menus or link to the projects', () => {
		const html = layout({ demo });
		assert.match(html, /data-demo-strip/);
		assert.match(html, /View only\./);
		assert.match(html, /Your demo ends in 7:3\d\./);
		assert.match(html, /<a[^>]*href="\/"[^>]*>Back to the demo<\/a>/);
		assert.match(html, /data-slot="theme-switch"/);
		assert.doesNotMatch(html, /aria-label="Account:|data-slot="notifications-bell"|aria-label="Organization and project"|href="\/projects"|aria-label="Help"/);
	});

	test('elsewhere there is no strip', () => {
		const html = layout({ demo: null });
		assert.doesNotMatch(html, /data-demo-strip/);
		assert.match(html, /aria-label="Account:/);
		assert.match(html, /href="\/projects"/);
	});
});

describe('the project page', () => {
	const load = (data: object, tab: string) => {
		const calls = installFetch((call) =>
			call.url.pathname === `/v1/projects/${PROJECT.id}`
				? envelope(VIEWER)
				: envelope({ items: [], total: 0, next_cursor: null, prev_cursor: null })
		);
		const url = new URL(`http://console.example/projects/${PROJECT.id}?tab=${tab}`);
		return Promise.resolve(projectLoad(browserEvent({ url, params: { id: PROJECT.id }, data: { ...SHELL, user: USER, ...data } }))).then((result) => ({ result, paths: calls.map((call) => call.url.pathname) }));
	};

	test('always the Catalog tab, and the members are not read', async () => {
		for (const tab of ['', 'hosts', 'members', 'settings', 'databases']) {
			const { result, paths } = await load({ demo }, tab);
			assert.equal(result.tab, 'catalog', tab);
			assert.deepEqual(paths.sort(), ['', '/catalog', '/hosts', '/services'].map((end) => `/v1/projects/${PROJECT.id}${end}`), tab);
		}
		const { result, paths } = await load({}, 'members');
		assert.equal(result.tab, 'members');
		assert.ok(paths.includes(`/v1/projects/${PROJECT.id}/members`));
	});

	test('one tab', async () => {
		const { result } = await load({ demo }, 'catalog');
		const html = render(ProjectPage, { props: { data: { ...SHELL, ...result, demo } as never, form: null } as never }).body;
		assert.match(html, /tab=catalog/);
		assert.doesNotMatch(html, /tab=(hosts|databases|members|settings)/);
	});
});

describe('an entry', () => {
	const entry = {
		id: '00000000-0000-4000-8000-0000000000c1', project_id: PROJECT.id, name: 'app', kind: 'image',
		spec: { kind: 'service', image: 'ghcr.io/acme/web:1', command: null, entrypoint: null, ports: [], env: {}, env_sets: [], secret_env: {}, volumes: [], files: [], restart: 'unless-stopped', user: '', healthy_after_sec: 30, memory_mb: null, timeout_sec: 600, healthcheck: null, logging: null, health_policy: null },
		spec_hash: 'ab'.repeat(32), command_display: 'ghcr.io/acme/web:1', created_by: USER.id, created_at: '2026-10-14T00:00:00Z', updated_at: '2026-10-14T00:00:00Z',
		my_actions: ['logs', 'status'] as CatalogAction[]
	} as ImageEntry;
	const copy = {
		id: '00000000-0000-4000-8000-0000000000d1', name: 'app', source: 'owned', kind: 'container', ports: [18101], health: null, last_seen_at: null, gone_at: null, display_name: null,
		owner_user: null, project_id: PROJECT.id, project_name: 'Lab', host_id: HOST_ID, host_name: 'demo-host', host_status: 'online', catalog_entry: 'app', container_name: 'app', image_digest: null, checks: [], checksMessage: null
	} as unknown as ProjectServiceRow;
	const section = () =>
		render(CatalogSection, { props: { canOwner: false, entries: [entry], omitted: 0, truncated: false, message: null, hosts: [], members: [], projectId: PROJECT.id, copies: { app: [copy] }, initialOpen: ['app'], serviceStates: {} } }).body;

	test('has its address and history, and its host is plain text', () => {
		page.data = { demo };
		const html = section();
		assert.match(html, /aria-label="Address and history of app"/);
		assert.match(html, /demo-host/);
		assert.doesNotMatch(html, /href="\/hosts\//);
	});

	test('elsewhere the host is a link and there is no such button', () => {
		const html = section();
		assert.match(html, new RegExp(`href="/hosts/${HOST_ID}"`));
		assert.doesNotMatch(html, /Address and history/);
	});

	test('on a phone the ⋯ menu opens it', () => {
		assert.deepEqual(entryMenuItems({ name: 'app', history: true, deploy: false, edit: false, owner: false }).map((item) => [item.key, item.phoneOnly]), [['history', true]]);
	});
});
