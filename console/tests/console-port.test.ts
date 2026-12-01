// The console port's shared pieces (spec-console-embedded §4.4, §9 PR 3): the browser API client, client actions,
// the ported loads, and the Node console's temporary /v1 pass-through.
import assert from 'node:assert/strict';
import { after, before, describe, test } from 'node:test';
import { isRedirect, type Handle } from '@sveltejs/kit';
import { handle } from '../src/hooks.server.ts';
import { apiCall, ApiError } from '../src/lib/api.ts';
import { actionName, findClientAction, matchRoute } from '../src/lib/client-actions.ts';
import { passThrough } from '../src/lib/server/api.ts';
import { load as projectsLoad } from '../src/routes/projects/+page.ts';
import { envelope, fakeEvent, installFetch, ORG, PROJECT, restoreEnv, runPageLoad, TOKEN, useApi } from './harness.ts';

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
		assert.equal(findClientAction(new URL(`http://console.example/projects/${PROJECT.id}?/createToken`)), null);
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
		assert.deepEqual(data.orgs, [{ id: ORG.id, name: ORG.name }]);
		assert.equal(data.orgNames[ORG.id], ORG.name);
		assert.equal(data.askOrgAdmin, false);
		assert.equal(data.message, null);
	});
});

describe('Node console /v1 pass-through', () => {
	before(() => useApi('https://api.test'));
	after(() => restoreEnv());

	function writeEvent(headers: Record<string, string>, session: string | null = TOKEN) {
		return fakeEvent({ url: 'http://console.example/v1/orgs', method: 'POST', session: session ?? undefined, requestHeaders: headers }).event;
	}
	const GOOD = { 'x-deploybot-console': '1', origin: 'http://console.example', 'sec-fetch-site': 'same-origin', 'content-type': 'application/json' };

	test('a write without the header, from another origin or another site is refused with no API call', async () => {
		const calls = installFetch(() => envelope({}));
		for (const headers of [
			{ ...GOOD, 'x-deploybot-console': '' },
			{ ...GOOD, origin: 'http://evil.example' },
			{ ...GOOD, origin: 'null' },
			{ ...GOOD, 'sec-fetch-site': 'same-site' },
			{ ...GOOD, 'sec-fetch-site': 'cross-site' }
		]) {
			const response = await passThrough(writeEvent(headers));
			assert.equal(response.status, 403, JSON.stringify(headers));
			assert.equal((await response.json()).code, 'forbidden');
		}
		assert.equal(calls.length, 0);
	});

	test('an allowed call goes to the API with the bearer and comes back as it is', async () => {
		const calls = installFetch(() => envelope({ id: ORG.id }, 201));
		const response = await passThrough(writeEvent(GOOD));
		assert.equal(response.status, 201);
		assert.equal((await response.json()).payload.id, ORG.id);
		assert.equal(calls[0]?.url.href, 'https://api.test/v1/orgs');
		assert.equal(calls[0]?.authorization, `Bearer ${TOKEN}`);
		assert.equal(calls[0]?.redirect, 'error');
		assert.equal(response.headers.get('set-cookie'), null);

		const read = await passThrough(fakeEvent({ url: 'http://console.example/v1/projects?limit=200', session: TOKEN }).event);
		assert.equal(read.status, 201);
		assert.equal(calls[1]?.url.href, 'https://api.test/v1/projects?limit=200');
	});

	test('no session is a 401 with no call; an API 401 clears the cookie', async () => {
		const calls = installFetch(() => envelope(null, 401, 'unauthorized', 'Sign in required.'));
		const none = await passThrough(writeEvent(GOOD, null));
		assert.equal(none.status, 401);
		assert.equal(calls.length, 0);
		const { event, jar } = fakeEvent({ url: 'http://console.example/v1/projects', session: TOKEN });
		const ended = await passThrough(event);
		assert.equal(ended.status, 401);
		assert.equal(jar.has('bot_session'), false);
	});

	test('the hook hands /v1 to the route without loading the session', async () => {
		const calls = installFetch(() => envelope({}));
		const { event } = fakeEvent({ url: 'http://console.example/v1/projects', session: TOKEN });
		const response = await handle({ event, resolve: async () => new Response('{}', { status: 200 }) } as Parameters<Handle>[0]);
		assert.equal(response.status, 200);
		assert.equal(response.headers.get('cache-control'), 'no-store');
		assert.equal(calls.length, 0);
	});
});
