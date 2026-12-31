import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { copyWho } from '../src/lib/approval-who.ts';
import { parseCopyRequest } from '../src/lib/copy-request.ts';
import { passkeyNeed } from '../src/lib/passkey-step.svelte.ts';
import { actions, load } from '../src/lib/copy-page.ts';
import { i18n } from '../src/lib/i18n.ts';
import { openRequestHref, openRequestTypeLabel, parseOpenRequests } from '../src/lib/open-requests.ts';
import CopyPage from '../src/routes/copy/[id]/+page.svelte';
import { envelope, fakeEvent, inFull, installFetch, PROJECT, SHELL, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// api-v1 v1.90, docs/spec-secret-copy.md.

const ID = 'CoPyReQuEsT01234567890-_abcdefghijklmnopqrs';
const SOURCE = '22222222-3333-4444-8555-666666666666';
const AT = '2026-12-25T10:00:00Z';
const originalFetch = globalThis.fetch;

function page(over: Record<string, unknown> = {}): Record<string, unknown> {
	return {
		request_id: ID,
		state: 'pending',
		from: { project_id: SOURCE, set: 'ingest-secrets' },
		to: { project_id: PROJECT.id, set: 'app-secrets' },
		keys: [
			{ from: 'INGEST_TOKEN', to: 'INGEST_TOKEN', state: 'proposed', is_secret: true, can_copy: true },
			{ from: 'ADMIN_KEY', to: 'SKF_ADMIN_KEY', state: 'proposed', is_secret: true, can_copy: true }
		],
		created_at: AT,
		expires_at: '2026-12-26T10:00:00Z',
		done_at: null,
		from_project_name: 'Skill Forge',
		to_project_name: 'Lab',
		org_name: 'Home Lab',
		reason: '',
		used_by: ['api'],
		...over
	};
}

function copyEvent(input: { id?: string; form?: Record<string, string | string[]>; user?: false } = {}) {
	const id = input.id ?? ID;
	return fakeEvent({
		url: `http://console.example/copy/${id}`,
		method: input.form ? 'POST' : 'GET',
		session: input.user === false ? undefined : TOKEN,
		user: input.user === false ? null : USER,
		params: { id },
		form: input.form
	}).event as never;
}

function html(data: object, form: unknown = null): string {
	setPageUrl(`http://console.example/copy/${ID}`);
	return render(CopyPage as never, { props: { data: { ...SHELL, message: null, ...data }, form } as never }).body;
}

function text(body: string): string {
	return body.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^">])+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
}

function posted(body: string): string[] {
	const form = body.slice(body.indexOf('action="?/approve"'), body.indexOf('action="?/decline"'));
	return [...form.matchAll(/<input[^>]*name="key"[^>]*>/g)].map((m) => /value="([^"]*)"/.exec(m[0])?.[1] ?? '');
}

after(() => {
	globalThis.fetch = originalFetch;
});
afterEach(() => i18n.setLocale('en'));

describe('the copy request page data', () => {
	test('parses names and states, and drops anything else the answer might carry', () => {
		const keys = [{ from: 'A', to: 'B', state: 'proposed', is_secret: true, can_copy: true, value: 'leaked-value' }];
		const parsed = parseCopyRequest(page({ keys, value: 'leaked-value' }));
		assert.ok(parsed);
		assert.equal(JSON.stringify(parsed).includes('leaked-value'), false);
		assert.deepEqual(parsed.to, { project_id: PROJECT.id, project_name: 'Lab', set: 'app-secrets' });
	});

	test('fails closed on anything unexpected', () => {
		const key = { from: 'A', to: 'A', state: 'proposed', can_copy: true };
		const bad: Array<Record<string, unknown>> = [
			{ state: 'filled' },
			{ from: { project_id: 'x', set: 'a' } },
			{ to_project_name: '' },
			{ expires_at: 'soon' },
			{ reason: null },
			{ keys: [] },
			{ keys: Array.from({ length: 17 }, (_, i) => ({ ...key, to: `K${i}` })) },
			{ keys: [key, key] },
			{ keys: [key, { ...key, to: 'B', state: 'gone' }] },
			{ keys: [{ ...key, can_copy: false }] },
			{ keys: [{ ...key, can_copy: false, why: 'other' }] },
			{ keys: [{ from: 'A', to: 'A', state: 'proposed' }] }
		];
		for (const over of bad) assert.equal(parseCopyRequest(page(over)), null, JSON.stringify(over).slice(0, 80));
		assert.equal(parseCopyRequest(null), null);
	});

	test('the passkey step: none while a check lasts, else a check, a first passkey, or a browser that cannot', () => {
		const now = Date.parse(AT);
		const later = '2026-12-25T10:03:00Z';
		const passkeys = [{ id: SOURCE, name: 'Phone', created_at: AT, last_used_at: null }];
		assert.equal(passkeyNeed({ passkeys, checked_until: later }, true, now), 'none');
		assert.equal(passkeyNeed({ passkeys, checked_until: later }, false, now), 'none');
		assert.equal(passkeyNeed({ passkeys, checked_until: AT }, true, now), 'check');
		assert.equal(passkeyNeed({ passkeys: [], checked_until: null }, true, now), 'add');
		assert.equal(passkeyNeed({ passkeys, checked_until: null }, false, now), 'unsupported');
	});
});

describe('the copy page', () => {
	test('signed out goes to sign-in and back to the same page', async () => {
		const calls = installFetch(() => assert.fail('no API call when signed out'));
		await assert.rejects(
			async () => load(copyEvent({ user: false })),
			(err: unknown) => isRedirect(err) && err.location === `/signin?next=${encodeURIComponent(`/copy/${ID}`)}`
		);
		assert.equal(calls.length, 0);
	});

	test('a pending request names both ends, every key and who it affects; the note is text', async () => {
		const calls = installFetch(() => envelope(page({ reason: '<a href="https://evil.test">x</a>' })));
		const loaded = await load(copyEvent());
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname]), [['GET', `/v1/copy-requests/${ID}/page`]]);
		assert.equal(loaded.view, 'form');
		const body = inFull(() => html(loaded));
		const said = text(body);
		assert.match(said, /^Copy 2 values from “Skill Forge” to “Lab” /);
		assert.match(said, /Approving for Lab Project in “Home Lab” Who it affects The services in “Lab” that use env set app-secrets\. Its owners and admins will be able to use these values and show them\. You approve as Owner of “Lab”/);
		assert.match(said, /From Skill Forge · env set ingest-secrets To Lab · env set app-secrets/);
		assert.match(said, /INGEST_TOKEN ADMIN_KEY saved as SKF_ADMIN_KEY/);
		assert.match(said, /The values are copied inside Deploybot\. They are not shown, and the copies do not change when the originals change\./);
		assert.equal(body.includes('<a href="https://evil.test"'), false);
		assert.deepEqual(posted(body), ['INGEST_TOKEN', 'SKF_ADMIN_KEY']);
	});

	test('a key that cannot be copied now is unticked, disabled, says why and is not sent', () => {
		const keys = [
			{ from: 'GONE', to: 'GONE', state: 'proposed', can_copy: false, why: 'source_missing' },
			{ from: 'TAKEN', to: 'LAB_TAKEN', state: 'proposed', can_copy: false, why: 'target_has_value' }
		];
		const some = html({ view: 'form', request: parseCopyRequest(page({ keys: [...keys, { from: 'OK', to: 'OK', state: 'proposed', can_copy: true }] })) });
		assert.match(text(some), /GONE No longer has a value in “Skill Forge” .*LAB_TAKEN already has a value in “Lab”/);
		assert.deepEqual(posted(some), ['OK']);
		const boxes = [...some.matchAll(/<button[^>]*role="checkbox"[^>]*>/g)].map((m) => [/aria-checked="(\w+)"/.exec(m[0])?.[1], /\sdisabled(=|\s|>)/.test(m[0])]);
		assert.deepEqual(boxes, [['false', true], ['false', true], ['true', false]]);
	});

	test('Approve waits until the passkey step is known', () => {
		assert.match(html({ view: 'form', request: parseCopyRequest(page()) }), /<button(?=[^>]*id="copy-approve")(?=[^>]*\sdisabled(=|\s|>))/);
	});

	test('approve sends the ticked target names once and says how many were copied, with a link to the set', async () => {
		const calls = installFetch(() => envelope(page({ state: 'approved' })));
		const result = await actions.approve(copyEvent({ form: { key: ['SKF_ADMIN_KEY', 'INGEST_TOKEN', 'INGEST_TOKEN'] } }));
		assert.deepEqual(result, { copied: 2 });
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname, call.body]), [['POST', `/v1/copy-requests/${ID}/approve`, '{"keys":["SKF_ADMIN_KEY","INGEST_TOKEN"]}']]);
		// Before and after the page loads again it says the same, and never "already used".
		for (const [view, state] of [['form', 'pending'], ['approved', 'approved']]) {
			const body = html({ view, request: parseCopyRequest(page({ state })) }, result);
			assert.match(text(body), /Copied 2 values\. Open env set app-secrets in “Lab”/);
			assert.match(body, new RegExp(`href="/projects/${PROJECT.id}\\?tab=settings#env-sets"`));
			assert.equal(/already used|type="submit"|approval-who/.test(body), false);
		}
		assert.match(text(html({ view: 'approved', request: parseCopyRequest(page({ state: 'approved' })) }, { copied: 1 })), /Copied 1 value\./);
	});

	test('a refusal: the passkey is asked again, a change loads the page again, anything else keeps the buttons', async () => {
		const answer = async (status: number, code: string, action: 'approve' | 'decline' = 'approve') => {
			installFetch(() => envelope(null, status, code, 'said by the API'));
			const result = await actions[action](copyEvent({ form: { key: 'A' } }));
			assert.ok(isActionFailure(result));
			return result.data as unknown as { message: string; stale: boolean; stepUp: boolean };
		};
		assert.deepEqual(await answer(403, 'step_up_required'), { message: 'said by the API', stale: false, stepUp: true });
		assert.deepEqual(await answer(409, 'conflict'), { message: 'said by the API', stale: true, stepUp: false });
		assert.deepEqual(await answer(429, 'rate_limited'), { message: 'said by the API', stale: false, stepUp: false });
		const gone = await answer(404, 'not_found', 'decline');
		assert.equal(gone.stale, true);
		assert.match(gone.message, /^This request was not found\./);
		// One sentence, not two, when the page loaded again as not found.
		assert.equal(text(html({ view: 'missing', request: null }, gone)).split('This request was not found.').length, 2);
	});

	test('decline sends no keys', async () => {
		const calls = installFetch(() => envelope({ state: 'declined' }));
		assert.deepEqual(await actions.decline(copyEvent({ form: { key: 'A' } })), { declined: true });
		assert.deepEqual(calls.map((call) => [call.url.pathname, call.body]), [[`/v1/copy-requests/${ID}/decline`, '{}']]);
		assert.match(text(html({ view: 'declined', request: parseCopyRequest(page({ state: 'declined' })) }, { declined: true })), /Nothing was copied/);
	});

	test('a link that is over shows one sentence and no buttons', async () => {
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		assert.equal((await load(copyEvent())).view, 'missing');
		const calls = installFetch(() => assert.fail('a malformed id is never sent'));
		assert.equal((await load(copyEvent({ id: 'bad' }))).view, 'invalid');
		assert.equal(calls.length, 0);
		const said: Array<[string, RegExp]> = [
			['approved', /This link was already used\. Ask the agent for a new one/],
			['declined', /This request was declined\. Ask the agent for a new link\./],
			['withdrawn', /Your AI agent took this link back\. Nothing was changed/],
			['expired', /This link has expired\. Ask the agent for a new one\./],
			['missing', /Ask the agent for a new link\./],
			['invalid', /This link is not valid\./]
		];
		for (const [view, sentence] of said) {
			const body = html({ view, request: view === 'missing' || view === 'invalid' ? null : parseCopyRequest(page({ state: view })) });
			assert.match(text(body), sentence);
			assert.equal(/type="submit"|approval-who|role="checkbox"/.test(body), false, view);
		}
	});

	test('the role line answers for the project that receives the values', () => {
		const to = { project_id: PROJECT.id, project_name: 'Lab', set: 'app' };
		assert.equal(copyWho({ ...SHELL, projects: [{ ...SHELL.projects[0], role: 'viewer', via: 'member' }] }, { to }).role, 'Owner of “Home Lab”');
	});

	test('in both Chinese scripts', async () => {
		const request = parseCopyRequest(page({ keys: [{ from: 'A', to: 'B', state: 'proposed', can_copy: false, why: 'target_has_value' }] }));
		await i18n.setLocale('zh-CN');
		assert.match(text(html({ view: 'form', request })), /将 1 个值从“Skill Forge”复制到“Lab” .*保存为 B .*B 在“Lab”中已有值.*批准 .*拒绝/);
		await i18n.setLocale('zh-TW');
		assert.match(text(html({ view: 'form', request })), /將 1 個值從「Skill Forge」複製到「Lab」 .*儲存為 B .*B 在「Lab」中已有值.*核准 .*拒絕/);
	});
});

test('the Requests page lists a copy request and links to it by its handle', () => {
	const handle = 'ab'.repeat(32);
	const parsed = parseOpenRequests({ items: [{ type: 'copy', handle, project_id: PROJECT.id, project_name: 'Lab', subject: 'Skill Forge.ingest-secrets', expires_at: AT, created_at: AT }] });
	assert.equal(parsed?.length, 1);
	assert.equal(openRequestHref(parsed[0]), `/copy/h-${handle}`);
	assert.equal(openRequestTypeLabel('copy'), 'Copy env values');
});
