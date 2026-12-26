// Unique organization names in the console (docs/spec-org-names.md, api-v1 v1.85; DD kbmy).
import assert from 'node:assert/strict';
import { after, beforeEach, describe, test } from 'node:test';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { ApiError } from '../src/lib/api-envelope.ts';
import { handleRefusal, newOrgLink, suggestHandle, withoutNewOrgLink } from '../src/lib/org-handle.ts';
import { actions } from '../src/lib/org-page.ts';
import { safeNext, signinLocation } from '../src/lib/safe-next.ts';
import { parseOrg } from '../src/lib/shape.ts';
import OrgPage from '../src/routes/orgs/[id]/+page.svelte';
import OrgSettingsSection from '../src/routes/orgs/[id]/OrgSettingsSection.svelte';
import { envelope, fakeEvent, installFetch, ORG, PROJECT, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const NAMED = { ...ORG, handle: 'home-lab' };
const SOON = { code: 'rename_too_soon', payload: { rename_after: '2027-01-23T12:00:00Z' } };

test('suggestHandle: a name the server would take, or nothing', () => {
	for (const [name, want] of [
		['More Than Code', 'more-than-code'],
		['  Kea  Studio! ', 'kea-studio'],
		['Café Ünal', 'cafe-unal'],
		['a_b--c', 'a-b-c'],
		['微软', ''],
		['微软 2', ''],
		['微软 AI', 'ai'],
		['', ''],
		['3M', '3m'],
		[`${'a'.repeat(38)} b`, 'a'.repeat(38)],
		['x'.repeat(80), 'x'.repeat(39)]
	]) {
		assert.equal(suggestHandle(name), want, name);
	}
});

test('handleRefusal keeps only the refusals about the name', () => {
	assert.deepEqual(handleRefusal(new ApiError(409, SOON.code, 'm', 'm', SOON.payload)), SOON);
	for (const err of [new ApiError(503, 'unavailable', 'm'), new ApiError(403, 'forbidden', 'm'), new Error('x')]) {
		assert.equal(handleRefusal(err), null);
	}
});

test('parseOrg: an odd or missing unique name is none, not a lost organization', () => {
	assert.equal(parseOrg(NAMED)?.handle, 'home-lab');
	for (const handle of [null, undefined, '', 'Bad Name', '-a', 'a'.repeat(40), 7]) {
		const org = parseOrg({ ...ORG, handle });
		assert.equal(org?.id, ORG.id);
		assert.equal(org?.handle, null, String(handle));
	}
});

describe('setHandle action', { concurrency: false }, () => {
	const originalFetch = globalThis.fetch;
	after(() => {
		globalThis.fetch = originalFetch;
	});
	const run = (handle: string) =>
		actions.setHandle(
			fakeEvent({ url: `http://console.example/orgs/${ORG.id}?tab=settings&/setHandle`, session: TOKEN, user: USER, projects: [PROJECT], orgs: [ORG], params: { id: ORG.id }, form: { handle } })
				.event as never
		);

	test('puts the unique name and goes back to Settings', async () => {
		const calls = installFetch(() => envelope(NAMED));
		await assert.rejects(async () => run(' home-lab '), (err) => isRedirect(err) && err.location === `/orgs/${ORG.id}?tab=settings`);
		assert.equal(calls.length, 1);
		assert.equal(calls[0]?.method, 'PUT');
		assert.equal(calls[0]?.url.pathname, `/v1/orgs/${ORG.id}/handle`);
		assert.equal(calls[0]?.body, JSON.stringify({ handle: 'home-lab' }));
	});

	test('a refusal of the name belongs to its field; any other failure to the section', async () => {
		installFetch(() => envelope(SOON.payload, 409, SOON.code, 'too soon'));
		const refused = await run('other');
		assert.ok(isActionFailure(refused));
		assert.equal(refused.status, 409);
		assert.deepEqual(refused.data, { scope: 'settings', field: 'handle', handleError: SOON });
		installFetch(() => envelope(null, 403, 'forbidden', 'forbidden'));
		const failed = await run('other');
		assert.ok(isActionFailure(failed));
		assert.deepEqual(failed.data, { scope: 'settings', message: 'forbidden' });
	});
});

describe('organization page', () => {
	beforeEach(() => setPageUrl(`http://console.example/orgs/${ORG.id}?tab=settings`));
	const settings = (props: Partial<{ org: typeof NAMED; canOwner: boolean; handleError: typeof SOON | null }>) =>
		render(OrgSettingsSection, { props: { org: NAMED, canOwner: true, message: null, ...props } }).body;

	test('the owner gets the box, filled, with what a change means', () => {
		const html = settings({});
		assert.match(html, /action="[^"]*\/setHandle"/);
		assert.match(html, /<input[^>]*name="handle"[^>]*value="home-lab"|<input[^>]*value="home-lab"[^>]*name="handle"/);
		assert.ok(html.includes('once in 30 days'));
		assert.ok(settings({ org: { ...NAMED, handle: null as never } }).includes('has no unique name yet'));
	});

	test('a refusal shows under the box with its day', () => {
		const html = settings({ handleError: SOON });
		assert.match(html, /role="alert"[^>]*>[^<]*2027/);
		assert.match(html, /aria-invalid="true"/);
	});

	test('an admin reads it and cannot set it', () => {
		const html = settings({ canOwner: false });
		assert.equal(html.includes('name="handle"'), false);
		assert.ok(html.includes('>home-lab<'));
		assert.ok(html.includes('Only the owner can set the unique name.'));
	});

	test('the unique name stands under the title, and nothing does without one', () => {
		const list = { items: [], omitted: 0, truncated: false, message: null };
		const page = (org: unknown) =>
			render(OrgPage, {
				props: { data: { org, message: null, tab: 'projects', canAdmin: true, canOwner: true, userId: USER.id, projects: list, hosts: list, members: list, domains: list } as never, form: null }
			}).body;
		assert.ok(page(NAMED).includes('home-lab · Organization · your role owner'));
		assert.ok(page(ORG).includes('>Organization · your role owner'));
	});
});

// MCP `create_org` over its limit hands the person the form filled in (docs/spec-mcp-create-org-project.md).
test('a link fills in New organization, and never with a name the form refuses', () => {
	const read = (query: string) => newOrgLink(new URLSearchParams(query));
	const link = (name: string) => `org.new=${Buffer.from(name).toString('base64url')}`;
	assert.equal(link('Acme & Tools'), 'org.new=QWNtZSAmIFRvb2xz', 'the same as newOrgURL in mcp/internal/tools');
	assert.deepEqual(read(`${link('Acme & Tools')}&org.handle=acme`), { name: 'Acme & Tools', handle: 'acme' });
	assert.deepEqual(read(link('Acme Tools')), { name: 'Acme Tools', handle: 'acme-tools' });
	assert.deepEqual(read(`${link('Acme')}&org.handle=A--b`), { name: 'Acme', handle: 'acme' });
	for (const query of ['', 'org.handle=acme', 'org.new=*', 'org.new=_w', link(' '), link('a\nb'), link('x'.repeat(81))]) assert.equal(read(query), null, query);
	// Signing in on the way keeps the whole name.
	for (const name of ['Acme & Tools #1', '100% 组织?+/', '組'.repeat(80)]) {
		const signin = signinLocation(new URL(`http://console.example/projects?org.handle=acme&${link(name)}`));
		const next = safeNext(new URL(signin, 'http://console.example').searchParams.get('next'));
		assert.deepEqual(newOrgLink(new URL(next, 'http://console.example').searchParams), { name, handle: 'acme' });
	}
	assert.equal(withoutNewOrgLink(new URL('http://console.example/projects?org.new=A&org.handle=a&projects.page=2')).href, 'http://console.example/projects?projects.page=2');
});
