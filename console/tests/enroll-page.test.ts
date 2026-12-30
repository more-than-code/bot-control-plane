import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, describe, test } from 'node:test';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { actions, decidedEnrollText, load } from '../src/lib/enroll-page.ts';
import { t } from '../src/lib/i18n.ts';
import { parseEnrollRequest } from '../src/lib/shape.ts';
import { matchRoute } from '../src/lib/client-actions.ts';
import { envelope, fakeEvent, installFetch, TOKEN, USER } from './harness.ts';

const originalFetch = globalThis.fetch;
const ORG_ID = '00000000-0000-4000-8000-0000000000a1';
const PROJECT_ID = '00000000-0000-4000-8000-0000000000a2';
const HOST_ID = '00000000-0000-4000-8000-0000000000a3';

const pending = {
	user_code: 'BCDF-GHJK',
	hostname: 'pi0',
	os: 'linux',
	arch: 'arm64',
	agent_version: '0.2.22',
	always_on: true,
	remote_addr: '203.0.113.9',
	created_at: '2026-12-05T10:00:00Z',
	expires_at: '2026-12-05T10:15:00Z',
	status: 'pending',
	org_id: null,
	name: null,
	grant: null,
	host_id: null
};

function event(url: string, form?: Record<string, string | string[]>) {
	return fakeEvent({ url, session: TOKEN, user: USER, form }).event as never;
}

describe('enrol approval page (api-v1 v1.70)', { concurrency: false }, () => {
	after(() => {
		globalThis.fetch = originalFetch;
	});

	test('parses a pending request, a decided one, and refuses a pending one without host facts', () => {
		assert.equal(parseEnrollRequest(pending)?.hostname, 'pi0');
		const consumed = parseEnrollRequest({ user_code: 'BCDF-GHJK', status: 'consumed', expires_at: pending.expires_at, host_id: HOST_ID });
		assert.equal(consumed?.status, 'consumed');
		assert.equal(consumed?.host_id, HOST_ID);
		assert.equal(consumed?.hostname, null);
		assert.equal(parseEnrollRequest({ ...pending, hostname: null }), null);
		assert.equal(parseEnrollRequest({ ...pending, status: 'weird' }), null);
		assert.equal(parseEnrollRequest({ ...pending, host_id: 'not-a-uuid' }), null);
	});

	test('a decided request without org_id went to someone else: the page says so (DD cfv3)', () => {
		const decided = (status: string, org_id: string | null) =>
			parseEnrollRequest({ user_code: 'BCDF-GHJK', status, expires_at: pending.expires_at, org_id, host_id: null })!;
		assert.equal(decidedEnrollText(decided('approved', null)), t('enroll_taken'));
		assert.equal(decidedEnrollText(decided('consumed', null)), t('enroll_taken'));
		assert.match(t('enroll_taken'), /already approved by someone else\. If you did not, run install\.sh remove and enrol again\./);
		assert.match(decidedEnrollText(decided('approved', ORG_ID)), /^Approved\./);
		assert.equal(decidedEnrollText(decided('consumed', ORG_ID)), 'This host is enrolled.');
		assert.match(decidedEnrollText(decided('denied', null)), /^This request was denied\./);
		assert.equal(parseEnrollRequest({ ...pending, status: 'consumed', org_id: 'not-a-uuid' }), null);
	});

	test('load reads the normalized code; no code or a bad code makes no call', async () => {
		const calls = installFetch((call) => {
			assert.equal(call.method, 'GET');
			assert.equal(call.url.pathname, '/v1/enroll-requests/BCDF-GHJK');
			return envelope(pending);
		});
		const loaded = (await load(event('http://console.example/enroll?code=bcdfghjk')))!;
		assert.equal(calls.length, 1);
		assert.equal(loaded.code, 'BCDF-GHJK');
		assert.equal(loaded.request?.remote_addr, '203.0.113.9');

		const none = installFetch(() => {
			throw new Error('api called');
		});
		assert.equal((await load(event('http://console.example/enroll')))!.request, null);
		assert.match(String((await load(event('http://console.example/enroll?code=nope')))!.message), /not valid/);
		assert.equal(none.length, 0);
	});

	test('approve posts the org, name and grant, then reloads the page', async () => {
		const calls = installFetch((call) => {
			assert.equal(call.method, 'POST');
			assert.equal(call.url.pathname, '/v1/enroll-requests/BCDF-GHJK/approve');
			return envelope({ ...pending, status: 'approved' });
		});
		await assert.rejects(
			async () =>
				actions.approve(
					event('http://console.example/enroll?code=BCDF-GHJK', {
						code: 'bcdf-ghjk',
						org_id: ORG_ID,
						name: ' edge ',
						grant: [`${PROJECT_ID}:deploy`, `${ORG_ID}:metrics`]
					})
				),
			(err: unknown) => isRedirect(err) && err.location === '/enroll?code=BCDF-GHJK'
		);
		assert.equal(calls.length, 1);
		assert.deepEqual(JSON.parse(calls[0].body ?? ''), { org_id: ORG_ID, name: 'edge', grants: [{ project_id: PROJECT_ID, level: 'deploy' }, { project_id: ORG_ID, level: 'metrics' }] });

		// No project: no grant, and no name sends none.
		const plain = installFetch(() => envelope({ ...pending, status: 'approved' }));
		await assert.rejects(
			async () => actions.approve(event('http://console.example/enroll?code=BCDF-GHJK', { code: 'BCDF-GHJK', org_id: ORG_ID, name: '' })),
			(err: unknown) => isRedirect(err)
		);
		assert.deepEqual(JSON.parse(plain[0].body ?? ''), { org_id: ORG_ID });
	});

	test('approve refuses a mismatched code, a missing org and a bad level without calling the API', async () => {
		const skipped = installFetch(() => {
			throw new Error('api called');
		});
		const forms: Record<string, string | string[]>[] = [
			{ code: 'LMNP-QRST', org_id: ORG_ID },
			{ code: 'BCDF-GHJK', org_id: '' },
			{ code: 'BCDF-GHJK', org_id: ORG_ID, grant: `${PROJECT_ID}:root` },
			{ code: 'BCDF-GHJK', org_id: ORG_ID, grant: ['', `${PROJECT_ID}:deploy`] },
			{ code: 'BCDF-GHJK', org_id: ORG_ID, grant: [`${PROJECT_ID}:deploy`, `${PROJECT_ID}:metrics`] }
		];
		for (const form of forms) {
			const result = await actions.approve(event('http://console.example/enroll?code=BCDF-GHJK', form));
			assert.equal(isActionFailure(result), true, JSON.stringify(form));
		}
		assert.equal(skipped.length, 0);
	});

	test('deny posts and reloads', async () => {
		const calls = installFetch((call) => {
			assert.equal(call.url.pathname, '/v1/enroll-requests/BCDF-GHJK/deny');
			return envelope(null);
		});
		await assert.rejects(
			async () => actions.deny(event('http://console.example/enroll?code=BCDF-GHJK', { code: 'BCDFGHJK' })),
			(err: unknown) => isRedirect(err) && err.location === '/enroll?code=BCDF-GHJK'
		);
		assert.equal(calls.length, 1);
	});

	test('the page warns, defaults to no project and deploy, and the actions are registered', () => {
		const page = readFileSync(new URL('../src/routes/enroll/+page.svelte', import.meta.url), 'utf8');
		assert.equal(t('enroll_warning'), 'Approve only a host you are setting up right now.');
		assert.match(page, /t\('enroll_warning'\)/);
		assert.match(page, /let grants = \$state<Grant\[\]>\(\[\]\)/);
		assert.match(page, /org\.role === 'owner' \|\| org\.role === 'admin'/);
		assert.notEqual(matchRoute('/enroll', '/enroll'), null);
		const registry = readFileSync(new URL('../src/lib/client-actions.ts', import.meta.url), 'utf8');
		assert.match(registry, /\['\/enroll', enrollActions\]/);
	});
});
