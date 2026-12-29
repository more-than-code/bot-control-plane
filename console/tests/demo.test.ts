import assert from 'node:assert/strict';
import { afterEach, describe, test } from 'node:test';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import type { CatalogAction, ImageEntry, ProjectServiceRow } from '../src/lib/api-types.ts';
import { browserEvent } from '../src/lib/browser-event.ts';
import { demoSeat } from '../src/lib/demo-seat.svelte.ts';
import { countdown, demoActionText, demoBlocked, demoBusy, demoMove, demoMoved, demoRefusal, endUrl, isDemoPage, lastMinutes, parseDemo, parseDemoSeat, secondsLeft } from '../src/lib/demo.ts';
import { demoProblemKey, demoToolKey, startDemoChat } from '../src/lib/demo-chat-session.ts';
import { load as hostLoad } from '../src/lib/host-page.ts';
import { load as projectLoad } from '../src/lib/project-page.ts';
import { demoMenuItems } from '../src/lib/row-menu.ts';
import RootLayout from '../src/routes/+layout.svelte';
import CatalogSection from '../src/routes/projects/[id]/CatalogSection.svelte';
import HostPage from '../src/routes/hosts/[id]/+page.svelte';
import ProjectPage from '../src/routes/projects/[id]/+page.svelte';
import { PROJECT, SHELL, USER, envelope, installFetch } from './harness.ts';
import { page, setPageUrl, setRouteId } from './stubs/app-state.ts';

// The public demo's console, docs/spec-public-demo.md Parts B and C.

const HOST_ID = '00000000-0000-4000-8000-0000000000aa';
const VIEWER = { ...PROJECT, role: 'viewer' as const };
/** The demo's server, as the demo app answers it (demo/console.go). */
const HOST = {
	id: HOST_ID, name: 'demo-host', status: 'online', node_type: '', os: '', arch: '', always_on: true, enrolled_at: '2026-12-29T00:00:00Z', last_seen_at: '2026-12-29T00:00:00Z', access_level: 'deploy',
	specs: { provider: 'azure', region: 'newzealandnorth', place: { city: 'Auckland', country: 'NZ' }, cpus: 2, cpu_model: 'AMD EPYC 7763', cpu_mhz: 3244, memory_bytes: 4106027008, os_name: 'SLES 16.0' }
};
const demo = { endsAt: performance.now() + 452_000, backUrl: '/', chat: false, hostId: HOST_ID };

afterEach(() => {
	page.data = {};
});

describe('when the demo mode is on', () => {
	const me = { demo: { ends_in_seconds: 452, back_url: '/' } };

	test('only with the demo app\'s tag and `demo` in /v1/me', () => {
		assert.deepEqual(parseDemo(me, true, 1000), { endsAt: 453_000, backUrl: '/', chat: false, hostId: null });
		assert.equal(parseDemo({ demo: { ...me.demo, chat: true } }, true, 0)?.chat, true);
		assert.equal(parseDemo({ demo: { ...me.demo, host_id: HOST_ID } }, true, 0)?.hostId, HOST_ID);
		assert.equal(parseDemo({ demo: { ...me.demo, host_id: '../x' } }, true, 0)?.hostId, null);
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
		assert.equal(secondsLeft({ endsAt: 10_500, backUrl: '/', chat: false, hostId: null }, 10_000), 1);
		assert.equal(secondsLeft({ endsAt: 9_000, backUrl: '/', chat: false, hostId: null }, 10_000), 0);
		assert.equal(countdown(452), '7:32');
		assert.equal(countdown(5), '0:05');
		assert.deepEqual([121, 120].map(lastMinutes), [false, true]);
	});

	test('the way out says how the visit ended', () => {
		const at = (left: number, backUrl = '/') => endUrl({ endsAt: left * 1000, backUrl, chat: false, hostId: null }, 0);
		assert.deepEqual([400, 6, 5, 0, -3].map((left) => at(left)), ['/?ended=early', '/?ended=early', '/?ended=time', '/?ended=time', '/?ended=time']);
		assert.equal(at(400, '/?lang=zh-CN'), '/?lang=zh-CN&ended=early');
	});

	test('a visitor stays on their own project and its server; sign-in means that the visit is over', () => {
		const to = (id: string | null, params: Record<string, string> = {}, pathname = '/x') => demoMove({ url: { pathname }, route: { id }, params }, [PROJECT.id], HOST_ID);
		assert.equal(to('/projects/[id]', { id: PROJECT.id }), 'stay');
		assert.equal(to('/projects/[id]', { id: HOST_ID }), 'cancel');
		assert.equal(to('/hosts/[id]', { id: HOST_ID }), 'stay');
		assert.equal(to('/hosts/[id]', { id: PROJECT.id }), 'cancel');
		assert.equal(to('/hosts/[id]'), 'cancel');
		assert.equal(to(null), 'cancel');
		assert.equal(to('/signin'), 'leave');
		// "Back to the demo" reloads the page, so SvelteKit gives no route for it.
		assert.equal(to(null, {}, '/'), 'leave');
		assert.equal(to('/', {}, '/'), 'leave');
		assert.equal(demoMove(null, [], null), 'stay');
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
		assert.match(html, /You can deploy versions of the app; the rest is view only\./);
		assert.match(html, /Your demo ends in 7:3\d\./);
		assert.match(html, /<a[^>]*href="https:\/\/console\.deploybot\.dev\/signup"[^>]*target="_blank"[^>]*>Create your account<\/a>/);
		assert.match(html, /<button[^>]*>(<!--.*?-->)*End demo/);
		assert.match(html, /data-slot="theme-switch"/);
		assert.doesNotMatch(html, /aria-label="Account:|data-slot="notifications-bell"|aria-label="Organization and project"|href="\/projects"|aria-label="Help"/);
	});

	test('the assistant is the demo\'s own, and only when the visit has it', () => {
		assert.match(layout({ demo: { ...demo, chat: true } }), /<button[^>]*aria-label="Assistant"/);
		assert.doesNotMatch(layout({ demo }), /aria-label="Assistant"/);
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

	test('Catalog, Hosts or Settings, and only what they show is read', async () => {
		for (const tab of ['', 'members', 'databases', 'catalog']) {
			const { result, paths } = await load({ demo }, tab);
			assert.equal(result.tab, 'catalog', tab);
			assert.deepEqual(paths.sort(), ['', '/catalog', '/hosts', '/services'].map((end) => `/v1/projects/${PROJECT.id}${end}`), tab);
		}
		const hosts = await load({ demo }, 'hosts');
		assert.equal(hosts.result.tab, 'hosts');
		assert.deepEqual(hosts.paths.sort(), ['', '/hosts'].map((end) => `/v1/projects/${PROJECT.id}${end}`));
		const { result, paths } = await load({ demo }, 'settings');
		assert.equal(result.tab, 'settings');
		assert.deepEqual(paths.sort(), ['', '/env-sets'].map((end) => `/v1/projects/${PROJECT.id}${end}`));
		const members = await load({}, 'members');
		assert.equal(members.result.tab, 'members');
		assert.ok(members.paths.includes(`/v1/projects/${PROJECT.id}/members`));
		// Elsewhere a viewer has no Settings.
		assert.equal((await load({}, 'settings')).result.tab, 'hosts');
	});

	const show = (result: object, extra: object = { demo }) =>
		render(ProjectPage, { props: { data: { ...SHELL, ...result, ...extra } as never, form: null } as never }).body;

	test('three tabs', async () => {
		const { result } = await load({ demo }, 'catalog');
		const html = show(result);
		assert.match(html, /tab=catalog/);
		assert.match(html, /tab=settings/);
		assert.match(html, /tab=hosts/);
		assert.doesNotMatch(html, /tab=(databases|members)/);
	});

	test('Hosts lists the server without its agent version', async () => {
		page.data = { demo };
		const { result } = await load({ demo }, 'hosts');
		const html = show({ ...result, hosts: [HOST] });
		assert.match(html, new RegExp(`href="/hosts/${HOST_ID}"[^>]*>demo-host<`));
		assert.doesNotMatch(html, />Version</);
	});

	test('Settings shows the env set and no way to change anything', async () => {
		const { result } = await load({ demo }, 'settings');
		const key = { value: null, preview: null, reveal_pending: false, needs_value: false, generated: null };
		const envSets = [{ name: 'app', keys: [{ ...key, key: 'APP_ENV', is_secret: false, value: 'demo' }, { ...key, key: 'API_KEY', is_secret: true }], updated_at: '2026-12-29T00:00:00Z', updated_by: USER.id, used_by: ['app'] }];
		const html = show({ ...result, envSets });
		for (const text of [/In a project of your own you can change all of this\./, /APP_ENV/, />demo</, /API_KEY/, /Hidden\. Saved encrypted\./, /Used by app/, />Protection</]) assert.match(html, text);
		const settings = html.slice(html.indexOf('In a project of your own'));
		assert.doesNotMatch(settings, /<(form|input|button|a|select|textarea)[\s>]/);
	});
});

describe('the server\'s page', () => {
	const load = async (data: object, tab: string) => {
		const own = `/v1/hosts/${HOST_ID}`;
		const calls = installFetch((call) => {
			if (call.url.pathname === own) return envelope(HOST);
			if (call.url.pathname === `${own}/metrics`) return envelope({ m: call.url.searchParams.get('m'), step: 60, series: [] });
			return envelope({ items: call.url.pathname === `${own}/disks` ? [{ path: '/', fstype: '', total: 36507222016 }] : [], next_cursor: null });
		});
		const url = new URL(`http://console.example/hosts/${HOST_ID}?tab=${tab}`);
		setPageUrl(url.href);
		const result = await hostLoad(browserEvent({ url, params: { id: HOST_ID }, data: { ...SHELL, user: USER, orgs: [], projects: [VIEWER], ...data }, fetch, depends: () => {} }) as never);
		return { result, paths: [...new Set(calls.map((call) => call.url.pathname.replace(own, '')))].sort() };
	};
	const show = (result: object, data: object) => {
		page.data = { ...SHELL, projects: [VIEWER], ...data };
		return render(HostPage, { props: { data: result as never, form: null } as never }).body;
	};

	test('Overview only, whatever the address asks for, and only its three reads', async () => {
		for (const tab of ['overview', 'processes', 'services', 'check', 'files', 'policy', '']) {
			const { result, paths } = await load({ demo }, tab);
			assert.equal(result.tab, 'overview', tab);
			assert.deepEqual(paths, ['', '/disks', '/metrics'], tab);
			assert.doesNotMatch(show(result, { demo }), /data-refused-tab/, tab);
		}
	});

	test('what the server is and its charts, and nothing to press', async () => {
		const { result } = await load({ demo }, 'overview');
		const html = show(result, { demo });
		for (const text of [/AMD EPYC 7763/, /SLES 16\.0/, /data-charts/, /range=7d/, new RegExp(`href="/projects/${PROJECT.id}\\?tab=hosts"`)]) assert.match(html, text);
		assert.doesNotMatch(html, /<form|id="agent-upgrade"|tab=(processes|files|services)|href="\/projects"|Not reported/);
	});

	test('elsewhere the page is as before', async () => {
		const { result, paths } = await load({}, 'overview');
		assert.ok(paths.includes('/agent-upgrades') || paths.length > 3, paths.join());
		const html = show(result, {});
		for (const text of [/<form/, /id="agent-upgrade"/, /tab=processes/, /tab=files/]) assert.match(html, text);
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

	test('has Deploy, its address and history, and a link to its server', () => {
		page.data = { demo };
		const html = section();
		assert.match(html, /aria-label="Deploy app"/);
		assert.match(html, /aria-label="Address and history of app"/);
		assert.doesNotMatch(html, /aria-label="Edit app"/);
		assert.match(html, new RegExp(`href="/hosts/${HOST_ID}"[^>]*>demo-host<`));
	});

	test('elsewhere there is no such button', () => {
		const html = section();
		assert.doesNotMatch(html, /Address and history|aria-label="Deploy app"/);
	});

	test('the ⋯ menu has the five actions, and nothing that edits', () => {
		const items = demoMenuItems('app', parseDemoSeat({ container: 'running', version: 'v2', previous: 'v1' }));
		assert.deepEqual(
			items.map((item) => [item.key, item.phoneOnly, item.disabledReason ?? null]),
			[['history', true, null], ['deploy', true, null], ['restart', false, null], ['rollback', false, null], ['stop', false, null], ['remove', false, null]]
		);
	});
});

describe('the five actions', () => {
	const seat = (more: object) => parseDemoSeat({ container: 'running', version: 'v1', ...more });

	test('a seat holds listed values only', () => {
		assert.deepEqual(parseDemoSeat({ container: 'running', version: 'v9', previous: 'v1', address: 'x', action: { action: 'deploy', version: 'v2', state: 'running' } }), {
			container: 'running', address: null, version: null, previous: 'v1', action: { action: 'deploy', version: 'v2', state: 'running', slow: false }
		});
		assert.equal(seat({ address: 'https://s04.demo.example' })?.address, 'https://s04.demo.example');
		assert.equal(seat({ action: { action: 'edit', state: 'running' } })?.action, null);
		for (const bad of [null, 'x', {}, { container: 5 }]) assert.equal(parseDemoSeat(bad), null);
	});

	test('what can run now', () => {
		for (const state of ['waiting', 'running']) {
			const busy = seat({ previous: 'v2', action: { action: 'stop', state } });
			assert.equal(demoBusy(busy), true);
			assert.equal(demoBlocked('deploy', busy), 'demo_refused_busy');
		}
		assert.equal(demoBusy(seat({ action: { action: 'stop', state: 'done' } })), false);
		assert.equal(demoBlocked('rollback', seat({})), 'demo_refused_nothing_to_roll_back');
		assert.equal(demoBlocked('stop', seat({ container: 'exited' })), 'demo_not_running');
		assert.equal(demoBlocked('restart', seat({ container: 'exited' })), null);
		assert.equal(demoBlocked('deploy', seat({ container: 'missing' })), null);
		for (const action of ['restart', 'rollback', 'stop', 'remove'] as const) assert.equal(demoBlocked(action, seat({ container: 'missing' })), 'demo_refused_nothing_deployed');
		assert.equal(demoBlocked('deploy', null), 'demo_refused_offline');
	});

	test('what the last one did', () => {
		const said = (more: object) => demoActionText(seat(more))?.text;
		assert.equal(said({}), undefined);
		assert.equal(said({ action: { action: 'deploy', version: 'v2', state: 'running' } }), 'Deploying version 2 and checking its health.');
		assert.equal(said({ version: 'v2', action: { action: 'deploy', version: 'v2', state: 'done' } }), 'Version 2 is live and passed its health check.');
		assert.equal(said({ action: { action: 'deploy', version: 'broken', state: 'rolled_back' } }), 'The broken version failed its health check, so Deploybot put version 1 back by itself.');
		assert.equal(said({ action: { action: 'rollback', state: 'done' } }), 'Version 1 is live again.');
	});

	test('a refusal in the strip gives way once the action on the app moves on', async () => {
		const real = globalThis.fetch;
		let state = 'done';
		globalThis.fetch = async (url) =>
			String(url) === '/demo/state'
				? Response.json({ open: true, seat: { container: 'running', version: 'v1', action: { action: 'deploy', version: state === 'done' ? 'v1' : 'v2', state } } })
				: Response.json({ error: 'busy' }, { status: 409 });
		try {
			await demoSeat.read();
			assert.equal(await demoSeat.act('stop'), false);
			assert.equal(demoSeat.refused, 'demo_refused_busy');
			await demoSeat.read();
			assert.equal(demoSeat.refused, 'demo_refused_busy', 'nothing new to say');
			state = 'running';
			await demoSeat.read();
			assert.equal(demoSeat.refused, null);
		} finally {
			globalThis.fetch = real;
		}
	});

	test('when the action on the app has moved on', () => {
		const at = (state: string, version = 'v2') => seat({ action: { action: 'deploy', version, state } });
		assert.equal(demoMoved(at('running'), at('running')), false);
		assert.equal(demoMoved(seat({}), seat({ container: 'exited' })), false);
		assert.equal(demoMoved(seat({}), at('running')), true, 'started on the demo page');
		assert.equal(demoMoved(at('running'), at('done')), true, 'ended');
		assert.equal(demoMoved(at('done'), at('done', 'v1')), true);
	});

	test('why one was refused', () => {
		assert.equal(demoRefusal('busy'), 'demo_refused_busy');
		for (const odd of ['constructor', null, 5]) assert.equal(demoRefusal(odd), 'demo_refused_other');
	});
});

describe('the assistant', () => {
	test('talks to the demo app\'s own routes, with its write check', async () => {
		const sent: { path: string; body: unknown; check: string | null }[] = [];
		const was = { fetch: globalThis.fetch, requestAnimationFrame: globalThis.requestAnimationFrame, cancelAnimationFrame: globalThis.cancelAnimationFrame };
		Object.assign(globalThis, { requestAnimationFrame: (run: () => void) => setTimeout(run, 0), cancelAnimationFrame: (id: number) => clearTimeout(id) });
		globalThis.fetch = (async (input: string, init: RequestInit) => {
			sent.push({ path: String(input), body: JSON.parse(String(init.body)), check: new Headers(init.headers).get('X-Deploybot-Demo') });
			const parts = [{ type: 'start' }, { type: 'text-start', id: 'a' }, { type: 'text-delta', id: 'a', delta: 'Done.' }, { type: 'text-end', id: 'a' }, { type: 'finish' }];
			return new Response(parts.map((part) => `data: ${JSON.stringify(part)}\n\n`).join('') + 'data: [DONE]\n\n', { headers: { 'content-type': 'text/event-stream', 'x-vercel-ai-ui-message-stream': 'v1' } });
		}) as typeof fetch;
		try {
			let ended = 0;
			const session = startDemoChat(() => (ended += 1));
			assert.ok(session.send('Deploy version 2'));
			await session.idle();
			assert.equal(ended, 1);
		} finally {
			Object.assign(globalThis, was);
		}
		assert.equal(sent.length, 1);
		assert.equal(sent[0].path, '/demo/chat');
		assert.ok(sent[0].check);
		assert.deepEqual(Object.keys(sent[0].body as object).sort(), ['text', 'turn_id']);
	});

	test('opens with what was said on the demo page, and says whether the chat is kept', async () => {
		const was = globalThis.fetch;
		const asked: string[] = [];
		globalThis.fetch = (async (input: string) => {
			asked.push(String(input));
			return Response.json({ messages: [{ id: 'm1', role: 'user', parts: [{ type: 'text', text: 'Deploy version 2' }] }], keep: 'on', keep_days: 30 });
		}) as typeof fetch;
		try {
			const session = startDemoChat(() => {});
			assert.equal(session.keep, 'off');
			await session.load();
			assert.deepEqual(asked, ['/demo/chat/conversation']);
			assert.equal(session.messages.length, 1);
			assert.equal(session.keep, 'on');
		} finally {
			globalThis.fetch = was;
		}
	});

	test('names its seven tools and the demo\'s own limits, and nothing else', () => {
		for (const tool of ['deploy', 'restart', 'rollback', 'stop', 'remove', 'status', 'logs']) assert.ok(demoToolKey(tool), tool);
		assert.equal(demoToolKey('propose_report'), undefined);
		assert.equal(demoProblemKey({ kind: 'limit', code: 'chat_resting' }), 'demo_chat_problem_resting');
		assert.equal(demoProblemKey({ kind: 'failed', code: 'toString' }), undefined);
		assert.equal(demoProblemKey({ kind: 'failed' }), undefined);
	});
});
