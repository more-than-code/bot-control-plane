// New organization in the console (umbrella docs/spec-new-org.md rev 1 §4–§5, approved by Joe 2026-11-22).
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, before, describe, test } from 'node:test';
import type { ActionResult } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { startSubmit, submitResultStep } from '../src/lib/dialog-open.ts';
import { headerNav, mobileOrgItems, type NavOrg, type NavProject } from '../src/lib/header-nav.ts';
import NewOrganization from '../src/lib/components/NewOrganization.svelte';
import { projectsActions } from '../src/lib/actions/projects.ts';
import { envelope, installFetch, ORG, runClientAction } from './harness.ts';

const NEW_ORG = '00000000-0000-4000-8000-0000000000e1';
const CREATED = { id: NEW_ORG, name: 'Kea Studio', slug: 'kea-studio', handle: 'kea-studio', role: 'owner', created_at: '2026-11-22T00:00:00Z' };

function createOrg(form: Record<string, string>) {
	return runClientAction(projectsActions, 'createOrg', { url: 'http://console.example/projects?/createOrg', orgs: [ORG], form: { handle: 'kea-studio', ...form } });
}

function failureData(result: ActionResult): { status: number; message: unknown } {
	assert.equal(result.type, 'failure');
	const failure = result as { status: number; data: { message?: unknown } };
	return { status: failure.status, message: failure.data.message };
}

// The action runs in the browser (spec-console-embedded §9 PR 3): it calls /v1 on the console's own origin.
describe('createOrg action', () => {
	test('posts the name and the unique name once to /v1/orgs and lands on the new org Projects tab', async () => {
		const calls = installFetch(() => envelope(CREATED, 201));
		assert.deepEqual(await createOrg({ name: '  Kea Studio  ', handle: ' Kea-Studio ' }), { type: 'redirect', status: 303, location: `/orgs/${NEW_ORG}?tab=projects` });
		assert.equal(calls.length, 1);
		assert.equal(calls[0]?.method, 'POST');
		assert.equal(calls[0]?.url.href, 'http://console.example/v1/orgs');
		assert.equal(calls[0]?.authorization, null);
		assert.equal(calls[0]?.headers.get('x-deploybot-console'), '1');
		assert.equal(calls[0]?.body, JSON.stringify({ name: 'Kea Studio', handle: 'Kea-Studio' }));
	});

	test('an empty or 81-character name fails inline with no API call', async () => {
		const calls = installFetch(() => envelope(CREATED, 201));
		for (const name of ['', '   ', 'x'.repeat(81)]) {
			const failure = failureData(await createOrg({ name }));
			assert.equal(failure.status, 400, JSON.stringify(name));
			assert.equal(failure.message, 'Enter an organization name (1–80 characters).');
		}
		const missing = failureData(await createOrg({}));
		assert.equal(missing.status, 400);
		assert.equal(calls.length, 0);
	});

	test('an 80-character name is sent', async () => {
		const calls = installFetch(() => envelope(CREATED, 201));
		assert.equal((await createOrg({ name: 'x'.repeat(80) })).type, 'redirect');
		assert.equal(calls.length, 1);
	});

	test('a 400 or 409 from the API keeps its status and message for the dialog', async () => {
		for (const [status, code, msg] of [
			[400, 'invalid_request', 'name is not valid'],
			[409, 'conflict', 'an organization with that slug already exists']
		] as const) {
			installFetch(() => envelope(null, status, code, msg));
			const failure = failureData(await createOrg({ name: 'Kea Studio' }));
			assert.equal(failure.status, status);
			assert.equal(failure.message, msg);
		}
	});

	test('no unique name fails under its box with no API call', async () => {
		const calls = installFetch(() => envelope(CREATED, 201));
		const result = (await createOrg({ name: '微软', handle: '  ' })) as { status: number; data: unknown };
		assert.equal(result.status, 400);
		assert.deepEqual(result.data, { handleError: { code: 'invalid_input', payload: null } });
		assert.equal(calls.length, 0);
	});

	test('a refused unique name keeps its code and payload, with no message of its own', async () => {
		for (const [status, code] of [
			[400, 'invalid_input'],
			[409, 'name_unavailable'],
			[429, 'rate_limited']
		] as const) {
			installFetch(() => envelope(null, status, code, 'words of the API'));
			const result = (await createOrg({ name: 'Kea Studio' })) as { status: number; data: unknown };
			assert.equal(result.status, status);
			assert.deepEqual(result.data, { handleError: { code, payload: null } });
		}
		// A lost connection has the code the kit words as "could not be checked on GitHub": it stays the form's message.
		installFetch(() => envelope(null, 503, 'unavailable', 'down'));
		assert.equal(failureData(await createOrg({ name: 'Kea Studio' })).message, 'down');
	});

	test('a malformed answer is a 502', async () => {
		for (const payload of [null, { id: 'not-a-uuid', name: 'Kea Studio' }, { ...CREATED, slug: 'Bad Slug' }]) {
			installFetch(() => envelope(payload, 201));
			const failure = failureData(await createOrg({ name: 'Kea Studio' }));
			assert.equal(failure.status, 502);
			assert.equal(failure.message, 'The API returned an unexpected response.');
		}
	});

	test('a signed-out post is sent to sign-in and back to the page', async () => {
		installFetch(() => envelope(null, 401, 'unauthorized', 'Sign in required.'));
		assert.deepEqual(await createOrg({ name: 'Kea Studio' }), { type: 'redirect', status: 303, location: '/signin?next=%2Fprojects' });
	});
});

describe('NewOrganization dialog', () => {
	test('a trigger that opens a dialog; the form stays inside it until open', () => {
		const body = render(NewOrganization, { props: { action: '?/createOrg' } }).body;
		assert.match(body, /<button\b[^>]*>[\s\S]*New organization[\s\S]*<\/button>/);
		assert.match(body, /aria-expanded="false"/);
		assert.equal(body.includes('name="name"'), false);
		const hidden = render(NewOrganization, { props: { action: '?/createOrg', showTrigger: false } }).body;
		assert.equal(hidden.includes('New organization'), false);
	});

	test('source: Name (80) described by the owner line, the kit unique name box, Create and Cancel, and the shared helpers', () => {
		const source = readFileSync(new URL('../src/lib/components/NewOrganization.svelte', import.meta.url), 'utf8');
		assert.match(source, /<Input id="org-name" name="name" bind:value=\{name\} oninput=\{followName\} required maxlength=\{80\}[^>]*aria-describedby="org-name-help"/);
		assert.equal(source.match(/<Input\b/g)?.length, 1);
		assert.match(source, /<HandleField name="handle" label=\{t\('oset_handle'\)\} bind:value=\{handle\} error=\{handleError\} \/>/);
		assert.match(
			source,
			/<Dialog\.Description id="org-name-help">\{t\('shell_new_org_help'\)\}<\/Dialog\.Description>/
		);
		assert.match(source, /<Button type="submit" disabled=\{saving\}>\{t\('common_create'\)\}<\/Button>/);
		assert.match(source, /<Dialog\.Close[^>]*>\{t\('common_cancel'\)\}<\/Dialog\.Close>/);
		assert.match(source, /startSubmit\(saving\)[\s\S]*submitResultStep\(\{/);
	});

	test('source: an answer that arrives after its dialog was closed shows no error on the next one', () => {
		const source = readFileSync(new URL('../src/lib/components/NewOrganization.svelte', import.meta.url), 'utf8');
		assert.match(source, /function clearDraft\(\) \{\s*closes\+\+;[^}]*handleError = null;\s*ownMessage = null;/);
		assert.match(source, /const closesBefore = closes;\s*return async[\s\S]*if \(closes === closesBefore\) \{\s*handleError = [^}]*ownMessage = /);
	});

	test('the header and /projects post to createOrg with ownResult', () => {
		const header = readFileSync(new URL('../src/lib/components/HeaderNav.svelte', import.meta.url), 'utf8');
		assert.match(header, /<NewOrganization[\s\S]*action="\/projects\?\/createOrg"[\s\S]*showTrigger=\{false\}[\s\S]*ownResult/);
		const page = readFileSync(new URL('../src/routes/projects/+page.svelte', import.meta.url), 'utf8');
		assert.match(page, /<NewOrganization action=\{actionUrlFrom\(page\.url, 'createOrg'\)\} ownResult draft=\{orgDraft\} \/>/);
		// Outside the askOrgAdmin branch: every signed-in user sees it.
		assert.ok(page.indexOf('<NewOrganization') > page.indexOf('{/if}'));
	});
});

describe('create dialog submit helpers', () => {
	const FALLBACK = 'The organization could not be created.';
	const step = (type: string, ownResult = true, message: unknown = undefined) =>
		submitResultStep({ type, ownResult, message, fallback: FALLBACK });

	test('the guard: the first submit starts saving, a second while saving is cancelled', () => {
		assert.deepEqual(startSubmit(false), { cancel: false, saving: true });
		assert.deepEqual(startSubmit(true), { cancel: true, saving: true });
	});

	test('an ownResult failure stays in the dialog with its message, no update, saving reset', () => {
		assert.deepEqual(step('failure', true, 'an organization with that slug already exists'), {
			ownMessage: 'an organization with that slug already exists',
			update: false,
			settle: null,
			saving: false
		});
		assert.equal(step('failure', true, 42).ownMessage, FALLBACK);
		assert.equal(step('failure', true).ownMessage, FALLBACK);
	});

	test('a failure without ownResult updates the page form and settles as a failure', () => {
		assert.deepEqual(step('failure', false, 'no'), { ownMessage: null, update: true, settle: 'failure', saving: false });
	});

	test('a redirect follows it and keeps Create disabled, so a second click sends nothing', () => {
		const redirect = step('redirect');
		assert.deepEqual(redirect, { ownMessage: null, update: true, settle: 'success', saving: true });
		assert.equal(startSubmit(redirect.saving).cancel, true);
	});

	test('an error resets saving and settles as a failure; a success settles and resets', () => {
		assert.deepEqual(step('error'), { ownMessage: null, update: true, settle: 'failure', saving: false });
		assert.deepEqual(step('success'), { ownMessage: null, update: true, settle: 'success', saving: false });
		assert.equal(startSubmit(step('error').saving).cancel, false);
	});
});

describe('header model: New organization', () => {
	const A = '00000000-0000-4000-8000-0000000000a1';
	const B = '00000000-0000-4000-8000-0000000000b1';
	const C = '00000000-0000-4000-8000-0000000000c1';
	const OTHER = '00000000-0000-4000-8000-0000000000d1';
	const P1 = '00000000-0000-4000-8000-000000000101';
	const P9 = '00000000-0000-4000-8000-000000000109';
	const ORGS: NavOrg[] = [
		{ id: A, name: 'Alpha Org', role: 'owner' },
		{ id: B, name: 'Beta Org', role: 'admin' },
		{ id: C, name: 'Gamma Org', role: 'member' }
	];
	const PROJECTS: NavProject[] = [
		{ id: P1, name: 'api', org_id: A, org_name: 'Alpha Org' },
		{ id: P9, name: 'shared', org_id: OTHER, org_name: 'Partner Org' }
	];

	test('offered where the org items render: every org member (owner, admin, member), not a project-only member', () => {
		for (const id of [A, B, C]) {
			const nav = headerNav({ path: `/orgs/${id}`, orgs: ORGS, projects: PROJECTS });
			assert.equal(nav.org?.menu, true, id);
			assert.equal(mobileOrgItems(nav), true, id);
		}
		// A project-only member with no org: no Org menu (the name is text) and no phone org items, so no New
		// organization in the header; /projects still offers it.
		const projectOnly = headerNav({ path: `/projects/${P9}`, orgs: [], projects: PROJECTS });
		assert.equal(projectOnly.org?.menu, false);
		assert.equal(mobileOrgItems(projectOnly), false);
		assert.equal('canCreateOrg' in projectOnly, false);
		const source = readFileSync(new URL('../src/lib/components/HeaderNav.svelte', import.meta.url), 'utf8');
		// New organization is offered only inside the Org menu (orgItems) and the phone sheet's org group.
		assert.equal(source.match(/\{@render orgItems\(/g)?.length, 1);
		assert.match(source, /\{#if nav\.allOrgs \|\| nav\.org\?\.menu\}[\s\S]*?\{@render orgItems\(ORG_ID\)\}/);
		assert.match(source, /\{#if mobileOrgItems\(nav\)\}[\s\S]*?data-sheet-group="orgs"[\s\S]*?newOrg\(PROJECT_MOBILE_ID\)/);
	});

	test('the Org menu: All organizations, org list, New organization, separator, org page; the phone sheet lists the same', () => {
		const source = readFileSync(new URL('../src/lib/components/HeaderNav.svelte', import.meta.url), 'utf8');
		const start = source.indexOf('{#snippet orgItems(from: string)}');
		const items = source.slice(start, source.indexOf('{#snippet projectItems'));
		const order = ["t('shell_all_orgs')", '{#each nav.orgs as org', "t('shell_new_org')", '<DropdownMenu.Separator />', 'nav.orgPage?.href'].map((text) =>
			items.indexOf(text)
		);
		assert.ok(order.every((index) => index >= 0), JSON.stringify(order));
		assert.deepEqual([...order].sort((a, b) => a - b), order);
		assert.match(items, /<DropdownMenu\.Item onSelect=\{\(\) => newOrg\(from\)\}><Plus class="size-4" \/>\{t\('shell_new_org'\)\}/);
		assert.match(source, /\{@render orgItems\(ORG_ID\)\}/);
		// The phone sheet's org group (spec-console-phone §3.1): org list, New organization, org page; after the projects.
		const orgs = source.slice(source.indexOf('data-sheet-group="orgs"'));
		const phone = ['{#each nav.orgs as org', "t('shell_new_org')", 'nav.orgPage'].map((text) => orgs.indexOf(text));
		assert.ok(phone.every((index) => index >= 0), JSON.stringify(phone));
		assert.deepEqual([...phone].sort((a, b) => a - b), phone);
		assert.ok(source.indexOf('data-sheet-group="projects"') < source.indexOf('data-sheet-group="orgs"'));
		// The phone sheet has org rows (so New organization) whenever the caller is in an org.
		assert.equal(mobileOrgItems(headerNav({ path: `/orgs/${C}`, orgs: ORGS, projects: PROJECTS })), true);
	});
});
