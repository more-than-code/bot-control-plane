// The console port's shared pieces (spec-console-embedded §4.4, §9 PR 3): the browser API client, client actions,
// the ported loads.
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { after, before, describe, test } from 'node:test';
import { isRedirect } from '@sveltejs/kit';
import { apiCall, ApiError } from '../src/lib/api.ts';
import { actionName, findClientAction, matchRoute } from '../src/lib/client-actions.ts';
import { load as projectsLoad } from '../src/routes/projects/+page.ts';
import { envelope, fakeEvent, githubReturnItem, installFetch, ORG, PROJECT, runClientAction, runPageLoad, TOKEN, useSessionStorage } from './harness.ts';

function pageData<T>(value: T): Exclude<T, void | undefined | null> {
	if (value == null) assert.fail('expected page data');
	return value as Exclude<T, void | undefined | null>;
}

describe('client actions', () => {
	test('routes match by segment, and an action name comes from ?/name', () => {
		assert.deepEqual(matchRoute('/projects', '/projects'), {});
		assert.deepEqual(matchRoute('/projects', '/projects/'), {});
		assert.deepEqual(matchRoute('/projects/[id]', `/projects/${PROJECT.id}`), { id: PROJECT.id });
		assert.equal(matchRoute('/projects/[id]', '/projects'), null);
		assert.equal(matchRoute('/projects', '/projects/x'), null);
		assert.equal(matchRoute('/projects/[id]', '/projects/%E0%A4%A'), null);
		assert.equal(actionName(new URL('http://console.example/projects?/create')), 'create');
		assert.equal(actionName(new URL('http://console.example/projects?tab=x&/createOrg')), 'createOrg');
		assert.equal(actionName(new URL('http://console.example/projects')), 'default');
	});

	test('only a registered action on a ported route runs in the browser', () => {
		assert.equal(typeof findClientAction(new URL('http://console.example/projects?/create')), 'function');
		assert.equal(typeof findClientAction(new URL('http://console.example/account/apps?/revoke')), 'function');
		// Not ported yet: the form posts to its server action.
		assert.equal(findClientAction(new URL('http://console.example/theme?/set')), null);
		// A ported route with no such action, or a prototype key.
		assert.equal(findClientAction(new URL('http://console.example/projects?/nope')), null);
		assert.equal(findClientAction(new URL('http://console.example/projects?/constructor')), null);
	});
});

describe('browser API client', () => {
	test('a write carries the CSRF header and JSON; a read does not', async () => {
		const calls = installFetch(() => envelope({ ok: true }));
		await apiCall(fetch, '/v1/orgs', { method: 'POST', body: { name: 'x' } });
		await apiCall(fetch, '/v1/projects');
		assert.equal(calls[0]?.headers.get('x-deploybot-console'), '1');
		assert.equal(calls[0]?.headers.get('content-type'), 'application/json');
		assert.equal(calls[0]?.redirect, 'error');
		assert.equal(calls[1]?.headers.get('x-deploybot-console'), null);
		assert.equal(calls[1]?.authorization, null);
	});

	test('an off-API path is refused before any call; a 401 is the signed-out error', async () => {
		const calls = installFetch(() => envelope(null, 401, 'unauthorized', 'no'));
		for (const path of ['/api/x', 'https://evil.example/v1/x', '/v1/../x', '/v1/a\\b', '/v1/x#y']) {
			await assert.rejects(apiCall(fetch, path), (err: unknown) => err instanceof ApiError && err.status === 400, path);
		}
		assert.equal(calls.length, 0);
		await assert.rejects(apiCall(fetch, '/v1/projects'), (err: unknown) => err instanceof ApiError && err.status === 401);
	});
});

describe('ported loads', () => {
	test('a signed-out layout sends /projects to sign-in with no API call', async () => {
		const calls = installFetch(() => envelope({ items: [], next_cursor: null }));
		await assert.rejects(
			async () => runPageLoad(projectsLoad, { url: 'http://console.example/projects', user: null }),
			(err: unknown) => isRedirect(err) && err.location === '/signin?next=%2Fprojects'
		);
		assert.equal(calls.length, 0);
	});

	test('a session that ended at the API sends the page to sign-in', async () => {
		installFetch(() => envelope(null, 401, 'unauthorized', 'Sign in required.'));
		await assert.rejects(
			async () => runPageLoad(projectsLoad, { url: 'http://console.example/projects', orgs: [ORG] }),
			(err: unknown) => isRedirect(err) && err.location === '/signin?next=%2Fprojects'
		);
	});

	test('projects lists through /v1 with the org names and New project orgs', async () => {
		installFetch(() => envelope({ items: [PROJECT], next_cursor: null }));
		const data = pageData(await runPageLoad(projectsLoad, { url: 'http://console.example/projects', orgs: [ORG] }));
		assert.equal(data.projects[0]?.id, PROJECT.id);
		assert.deepEqual(data.projectOrgs, [{ id: ORG.id, name: ORG.name }]);
		assert.equal(data.orgNames[ORG.id], ORG.name);
		assert.equal(data.askOrgAdmin, false);
		assert.equal(data.message, null);
	});

	test('New project on /projects reaches the API: page data keeps the orgs with their roles (DD 5gvg)', async () => {
		const calls = installFetch((call) => envelope(call.method === 'POST' ? PROJECT : { items: [], next_cursor: null }));
		const data = pageData(await runPageLoad(projectsLoad, { url: 'http://console.example/projects', orgs: [ORG] }));
		// As in the browser: page.data is the layout's data with the page's on top.
		const run = findClientAction(new URL('http://console.example/projects?/create'), { orgs: [ORG], ...data });
		assert.ok(run);
		const form = new FormData();
		form.set('org_id', ORG.id);
		form.set('name', 'Lab');
		assert.deepEqual(await run(form), { type: 'redirect', status: 303, location: `/projects/${PROJECT.id}` });
		assert.equal(calls.at(-1)?.url.pathname, `/v1/orgs/${ORG.id}/projects`);
	});
});

describe('shared page code in the browser (spec §12 A7)', () => {
	test('a shared action runs through $lib/api: fail, redirect and success become action results', async () => {
		const { actions } = await import('../src/lib/project-page.ts');
		const { fromEventActions } = await import('../src/lib/browser-event.ts');
		const client = fromEventActions({ rename: actions.rename!, addMember: actions.addMember! });
		const url = new URL(`http://console.example/projects/${PROJECT.id}?tab=settings&/rename`);
		const data = { user: { id: PROJECT.id, name: 'Ada', avatarUrl: null }, orgs: [ORG], projects: [PROJECT] };

		const calls = installFetch(() => envelope(null));
		const form = new FormData();
		form.set('name', 'Lab two');
		const renamed = await client.rename!({ formData: form, params: { id: PROJECT.id }, url, data });
		assert.equal(renamed.type, 'redirect');
		assert.equal(calls[0]?.url.href, `http://console.example/v1/projects/${PROJECT.id}`);
		assert.equal(calls[0]?.method, 'PATCH');
		assert.equal(calls[0]?.authorization, null);
		assert.equal(calls[0]?.headers.get('x-deploybot-console'), '1');
		assert.equal(calls[0]?.body, JSON.stringify({ name: 'Lab two' }));

		const empty = new FormData();
		const refused = await client.rename!({ formData: empty, params: { id: PROJECT.id }, url, data });
		assert.equal(refused.type, 'failure');
		assert.equal(refused.type === 'failure' && refused.status, 400);

		installFetch(() => envelope(null, 401, 'unauthorized', 'Sign in required.'));
		const member = new FormData();
		member.set('email', 'bo@example.com');
		member.set('role', 'viewer');
		const signedOut = await client.addMember!({ formData: member, params: { id: PROJECT.id }, url, data });
		assert.deepEqual(signedOut, { type: 'redirect', status: 303, location: `/signin?next=${encodeURIComponent(`/projects/${PROJECT.id}?tab=settings`)}` });
	});

	test('the project page registers every shared action, Connect GitHub too (PR 6c)', async () => {
		const { projectActions } = await import('../src/lib/actions/project.ts');
		const { actions } = await import('../src/lib/project-page.ts');
		assert.deepEqual(Object.keys(projectActions).sort(), Object.keys(actions).sort());
		assert.equal(typeof findClientAction(new URL(`http://console.example/projects/${PROJECT.id}?/connectGitHub`)), 'function');
		assert.equal(typeof findClientAction(new URL(`http://console.example/projects/${PROJECT.id}?/catalogDeploy`)), 'function');
	});

	test('the project page loads through /v1 on its own origin', async () => {
		const { load } = await import('../src/routes/projects/[id]/+page.ts');
		const calls = installFetch((call) => {
			if (call.url.pathname === `/v1/projects/${PROJECT.id}`) return envelope(PROJECT);
			return envelope({ items: [], next_cursor: null });
		});
		const data = pageData(await runPageLoad(load, { url: `http://console.example/projects/${PROJECT.id}?tab=members`, params: { id: PROJECT.id }, orgs: [ORG], projects: [PROJECT] }));
		assert.equal(data.project?.id, PROJECT.id);
		assert.equal(data.tab, 'members');
		assert.equal(data.canAdmin, true);
		assert.ok(calls.length >= 2);
		for (const call of calls) {
			assert.equal(call.url.origin, 'http://console.example');
			assert.equal(call.authorization, null);
		}
	});
});

describe('random ids outside a secure context', () => {
	test('without crypto.randomUUID (plain http on a LAN) a v4 UUID still comes from getRandomValues', async () => {
		const { randomUuid } = await import('../src/lib/uuid.ts');
		const { isIdempotencyKey } = await import('../src/lib/catalog.ts');
		const insecure = { getRandomValues: crypto.getRandomValues.bind(crypto) };
		const seen = new Set<string>();
		for (let i = 0; i < 50; i += 1) {
			const id = randomUuid(insecure);
			assert.match(id, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
			assert.equal(isIdempotencyKey(id), true);
			seen.add(id);
		}
		assert.equal(seen.size, 50);
		assert.match(randomUuid(), /^[0-9a-f-]{36}$/);
	});

	test('no browser code calls crypto.randomUUID directly', () => {
		const files = readdirSync(new URL('../src/', import.meta.url), { recursive: true, encoding: 'utf8' }).filter((file) => /\.(ts|svelte)$/.test(file));
		const offenders = files.filter((file) => !file.startsWith('lib/server/') && file !== 'lib/uuid.ts' && file !== 'lib/live-common.ts' && readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8').includes('crypto.randomUUID('));
		assert.deepEqual(offenders, []);
	});
});

describe('host and org pages in the browser (spec §9 PR 5)', () => {
	test('every shared host and org action is registered for its route', async () => {
		const host = await import('../src/lib/host-page.ts');
		const org = await import('../src/lib/org-page.ts');
		for (const name of Object.keys(host.actions)) {
			assert.equal(typeof findClientAction(new URL(`http://console.example/hosts/${PROJECT.id}?/${name}`)), 'function', name);
		}
		for (const name of Object.keys(org.actions)) {
			assert.equal(typeof findClientAction(new URL(`http://console.example/orgs/${ORG.id}?/${name}`)), 'function', name);
		}
	});

	test('the org page loads through /v1 on its own origin', async () => {
		const { load } = await import('../src/routes/orgs/[id]/+page.ts');
		const calls = installFetch((call) => {
			if (call.url.pathname === `/v1/orgs/${ORG.id}`) return envelope(ORG);
			return envelope({ items: [], next_cursor: null });
		});
		const data = pageData(await runPageLoad(load, { url: `http://console.example/orgs/${ORG.id}?tab=members`, params: { id: ORG.id }, orgs: [ORG] }));
		assert.ok(data);
		assert.ok(calls.length >= 1);
		for (const call of calls) {
			assert.equal(call.url.origin, 'http://console.example');
			assert.equal(call.authorization, null);
		}
	});

	test('the host page loads through /v1 on its own origin', async () => {
		const { load } = await import('../src/routes/hosts/[id]/+page.ts');
		const calls = installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		const data = pageData(await runPageLoad(load, { url: `http://console.example/hosts/${PROJECT.id}`, params: { id: PROJECT.id }, orgs: [ORG] }));
		assert.equal(data.message, 'not found');
		assert.equal(calls[0]?.url.href, `http://console.example/v1/hosts/${PROJECT.id}`);
		assert.equal(calls[0]?.authorization, null);
	});
});

describe('request pages in the browser (spec §9 PR 6a)', () => {
	const REQUEST = '0123456789abcdef0123456789abcdef';
	const REDIRECT = 'https://client.example/cb?code=abc&state=xyz';

	test('every request page action is registered for its route', async () => {
		const pages: Array<[string, string]> = [
			['consent', '/oauth/consent'],
			['device', '/device'],
			['invite', `/invite/${'a'.repeat(43)}`],
			['fill', `/fill/${PROJECT.id}`],
			['fill-file', `/fill-file/${PROJECT.id}`],
			['connect', `/connect/${PROJECT.id}`]
		];
		for (const [name, path] of pages) {
			const { actions } = await import(`../src/lib/${name}-page.ts`);
			for (const action of Object.keys(actions)) {
				const found = findClientAction(new URL(`http://console.example${path}?/${action}`));
				assert.equal(typeof found, 'function', `${name} ${action}`);
			}
		}
	});

	test('open requests load through /v1 on its own origin', async () => {
		const { load } = await import('../src/routes/requests/+page.ts');
		const calls = installFetch(() => envelope({ items: [] }));
		const data = pageData(await runPageLoad(load, { url: 'http://console.example/requests' }));
		assert.deepEqual(data.requests, []);
		assert.equal(calls[0]?.url.href, 'http://console.example/v1/me/requests');
		assert.equal(calls[0]?.authorization, null);
	});

	test('the consent load still sets its anti-framing headers on a server-rendered response', async () => {
		const { load } = await import('../src/routes/oauth/consent/+page.ts');
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		const headers: Record<string, string> = {};
		await runPageLoad(load, { url: `http://console.example/oauth/consent?request=${REQUEST}`, setHeaders: (h) => Object.assign(headers, h) });
		assert.equal(headers['x-frame-options'], 'DENY');
		assert.equal(headers['content-security-policy'], "frame-ancestors 'none'");
		assert.equal(headers['cache-control'], 'no-store');
	});

	test('Allow in the browser follows the API redirect to the client', async () => {
		const { consentActions } = await import('../src/lib/actions/request-pages.ts');
		const calls = installFetch(() => envelope({ redirect_to: REDIRECT }));
		const result = await runClientAction(consentActions, 'approve', { url: `http://console.example/oauth/consent?/approve`, form: { request: REQUEST } });
		assert.deepEqual(result, { type: 'redirect', status: 303, location: REDIRECT });
		assert.equal(calls[0]?.url.href, `http://console.example/v1/oauth/requests/${REQUEST}/approve`);
	});
});

describe('the bell and What\'s new in the browser (spec §9 PR 6b)', () => {
	test('the bell reads and marks /v1 on its own origin, the mark with the CSRF header; a 401 stops it', async () => {
		const { createBell } = await import('../src/lib/notifications-bell.ts');
		const calls: Array<{ url: string; method: string; csrf: string | null; body: unknown }> = [];
		let signedOut = 0;
		let status = 200;
		const bell = createBell({
			fetch: async (input, init) => {
				const headers = new Headers(init?.headers);
				calls.push({ url: input, method: init?.method ?? 'GET', csrf: headers.get('x-deploybot-console'), body: init?.body ?? null });
				if (status === 401) return new Response(JSON.stringify({ code: 'unauthorized', msg: 'x', payload: null }), { status: 401 });
				return new Response(JSON.stringify({ code: 'ok', msg: '', payload: init?.method === 'POST' ? null : { items: [], unread: 0 } }), { status: 200 });
			},
			goto: async () => {},
			update: () => {},
			onSignedOut: () => void signedOut++
		});
		await bell.start();
		await bell.openKey('release:0.2.52', '/whats-new');
		assert.deepEqual(calls.slice(0, 2).map((c) => [c.method, c.url, c.csrf]), [
			['GET', '/v1/me/notifications', null],
			['POST', '/v1/me/notifications/read', '1']
		]);
		assert.equal(calls[1]?.body, '{"keys":["release:0.2.52"]}');
		status = 401;
		const before = calls.length;
		await bell.refresh();
		await bell.refresh();
		assert.equal(signedOut, 1);
		assert.equal(calls.length, before + 1, 'no reads after a 401');
	});

	test('no console route is left for the bell', () => {
		assert.equal(readdirSync(new URL('../src/routes/', import.meta.url)).includes('notifications'), false);
	});
});

describe('Connect GitHub in the browser (spec §9 PR 6c, §12 A2)', () => {
	const STATE = 'S'.repeat(43);
	const AUTHORIZE = `https://github.com/login/oauth/authorize?client_id=c&state=${STATE}`;

	test('Connect GitHub runs in the browser: the start goes through /v1, the target is kept, then github.com', async () => {
		const { projectActions } = await import('../src/lib/actions/project.ts');
		const storage = useSessionStorage();
		const calls = installFetch(() => envelope({ authorize_url: AUTHORIZE }));
		const result = await runClientAction(projectActions, 'connectGitHub', {
			url: `http://console.example/projects/${PROJECT.id}?tab=settings&/connectGitHub`,
			params: { id: PROJECT.id }
		});
		storage.uninstall();
		assert.deepEqual(result, { type: 'redirect', status: 303, location: AUTHORIZE });
		assert.equal(calls[0]?.url.href, `http://console.example/v1/projects/${PROJECT.id}/registries/github/start`);
		assert.equal(calls[0]?.authorization, null);
		assert.equal(JSON.parse(storage.items.get('deploybot.github_return') ?? '{}').project, PROJECT.id);
	});

	test('the callback page posts code and state through /v1 and returns to the kept project, in the browser only', async () => {
		const page = await import('../src/routes/auth/github/callback/+page.ts');
		assert.equal(page.ssr, false);
		const storage = useSessionStorage(githubReturnItem(PROJECT.id));
		const calls = installFetch(() => envelope({ project_id: PROJECT.id, host: 'ghcr.io', username: 'octo', source: 'github' }));
		await assert.rejects(
			async () => runPageLoad(page.load, { url: `http://console.example/auth/github/callback?code=abc&state=${STATE}` }),
			(err: unknown) => isRedirect(err) && err.location === `/projects/${PROJECT.id}?tab=settings&github=connected#registries`
		);
		storage.uninstall();
		assert.equal(calls[0]?.url.href, 'http://console.example/v1/auth/github/callback');
		assert.equal(calls[0]?.authorization, null);
		assert.equal(storage.items.size, 0);
	});

	test('no server route or server action is left for Connect GitHub', () => {
		for (const path of ['routes/auth/github/callback/+server.ts', 'routes/projects/[id]/+page.server.ts', 'routes/connect/[id]/+page.server.ts']) {
			assert.equal(existsSync(new URL(`../src/${path}`, import.meta.url)), false, path);
		}
	});
});

describe('the polls and the theme in the browser (spec §9 PR 7a, §12 A8)', () => {
	test('no console JSON route or /theme is left; the pages call the API or read the tab', () => {
		for (const gone of [
			'src/routes/projects/[id]/hosts.json',
			'src/routes/orgs/[id]/hosts.json',
			'src/routes/hosts/[id]/agent-upgrade',
			'src/routes/hosts/[id]/file-applies',
			'src/routes/theme'
		]) {
			assert.equal(existsSync(gone), false, gone);
		}
		const tab = readFileSync('src/routes/hosts/[id]/ConfigFilesTab.svelte', 'utf8');
		assert.match(tab, /const runs = hostFileRuns\(org, hostId\);/);
		assert.equal(tab.includes('file-applies'), false);
	});
});

describe('the static console (spec §9 PR 7b, §12 A9)', () => {
	function files(dir: string): string[] {
		return readdirSync(dir, { withFileTypes: true }).flatMap((entry) =>
			entry.isDirectory() ? files(`${dir}/${entry.name}`) : [`${dir}/${entry.name}`]
		);
	}

	test('no server code is left: no server routes, server loads, hooks or $lib/server', () => {
		const server = files('src').filter((path) => /(\+server|\+page\.server|\+layout\.server|hooks\.server)\.(ts|js)$/.test(path));
		assert.deepEqual(server, []);
		assert.equal(existsSync('src/lib/server'), false);
		for (const path of files('src').filter((p) => /\.(ts|svelte)$/.test(p))) {
			const source = readFileSync(path, 'utf8');
			assert.equal(/\$env\/|\$lib\/server|\$app\/server/.test(source), false, path);
		}
	});

	test('the build is adapter-static with a fallback page, no SSR and a hash CSP', () => {
		const config = readFileSync('svelte.config.js', 'utf8');
		assert.match(config, /from '@sveltejs\/adapter-static'/);
		assert.match(config, /adapter\(\{ fallback: '200\.html' \}\)/);
		assert.match(config, /mode: 'hash'/);
		// Cloudflare's captcha is the only code from elsewhere (api-v1 v1.107).
		assert.match(config, /'script-src': \['self', 'https:\/\/challenges\.cloudflare\.com'\],\n\t*'frame-src': \['https:\/\/challenges\.cloudflare\.com'\]/);
		const pkg = JSON.parse(readFileSync('package.json', 'utf8'));
		assert.equal('@sveltejs/adapter-node' in { ...pkg.dependencies, ...pkg.devDependencies }, false);
		const layout = readFileSync('src/routes/+layout.ts', 'utf8');
		assert.match(layout, /export const ssr = false;/);
		assert.match(layout, /export const prerender = false;/);
	});
});

test('route files export only what SvelteKit allows, or `pnpm dev` shows no page (DD 11ap)', () => {
	// The production build does not check this. A type is erased, so it may stay.
	const allowed = new Set(['load', 'prerender', 'csr', 'ssr', 'trailingSlash', 'config', 'entries']);
	const routes = new URL('../src/routes/', import.meta.url);
	const files = readdirSync(routes, { recursive: true, encoding: 'utf8' }).filter((file) => /(^|\/)\+(page|layout)\.ts$/.test(file));
	assert.ok(files.length > 0);
	for (const file of files) {
		const source = readFileSync(new URL(file, routes), 'utf8');
		for (const [, name] of source.matchAll(/^export (?:async )?(?:const|let|function|class) (\w+)/gm)) {
			assert.ok(allowed.has(name) || name.startsWith('_'), `${file} exports ${name}`);
		}
	}
});
