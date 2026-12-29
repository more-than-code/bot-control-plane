// The page where a person adds the key of a backup storage a link names (docs/spec-backup-storage-link.md).
import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { findClientAction } from '../src/lib/client-actions.ts';
import { i18n } from '../src/lib/i18n.ts';
import { parseStoragePlace, placeKey } from '../src/lib/storage-link.ts';
import { actions, load } from '../src/lib/storage-link-page.ts';
import { switchLocation } from '../src/lib/switch-account.ts';
import StoragePage from '../src/routes/backup-storage/[id]/+page.svelte';
import { checkCompact, envelope, fakeEvent, inFull, installFetch, ORG, SHELL, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const originalFetch = globalThis.fetch;
const PUBLIC = `age1${'q'.repeat(58)}`;
const PLACE = { endpoint: 'https://s3.ap-southeast-2.amazonaws.com', region: 'ap-southeast-2', bucket: 'acme-backups' };
const STORED = { ...PLACE, bucket: 'old-backups', key_id: 'AKIAOLD', recovery_key: PUBLIC, created_at: '2026-12-29T10:00:00Z' };
const link = (over: Record<string, string> = {}, id: string = ORG.id) => `http://console.example/backup-storage/${id}?${new URLSearchParams({ ...PLACE, ...over })}`;
const event = (input: { url?: string; id?: string; orgs?: unknown[]; user?: false; form?: Record<string, string> } = {}) => {
	const user = input.user === false ? null : USER;
	return fakeEvent({ url: input.url ?? link(), method: input.form ? 'POST' : 'GET', session: user ? TOKEN : undefined, user, orgs: (input.orgs ?? [ORG]) as never, params: { id: input.id ?? ORG.id }, form: input.form }).event as never;
};
const html = (over: Record<string, unknown> = {}, form: unknown = null) => {
	setPageUrl(link());
	const data = { ...SHELL, view: 'form', org: { id: ORG.id, name: ORG.name }, place: PLACE, storage: null, message: null, ...over };
	return render(StoragePage as never, { props: { data, form } as never }).body;
};
const text = (body: string) => body.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^">])+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
const input = (body: string, name: string) => body.match(new RegExp(`<input[^>]*\\sname="${name}"[^>]*>`))?.[0] ?? '';

after(() => {
	globalThis.fetch = originalFetch;
});
afterEach(async () => void (await i18n.setLocale('en')));

describe('the values in the link', () => {
	test('only a whole, valid place counts; an endpoint with a path could hide another bucket', () => {
		const parse = (over: Record<string, string>) => parseStoragePlace(new URL(link(over)).searchParams);
		assert.deepEqual(parse({ secret: 'x', key_id: 'AKIA1234' }), PLACE, 'every other parameter is ignored');
		for (const endpoint of [`${PLACE.endpoint}/other-bucket`, `${PLACE.endpoint}/`, 'http://s3.example.com', 'https://s3.example.com:8443', 'https://u@s3.example.com', 'https://s3.example.com?x=1', 'https://S3.example.com', 'https://localhost', '', `https://${'a'.repeat(200)}.com`]) {
			assert.equal(parse({ endpoint }), null, endpoint);
		}
		for (const bucket of ['', 'ab', 'a..b', 'Acme', 'a/b', '-ab', 'a'.repeat(64)]) assert.equal(parse({ bucket }), null, bucket);
		for (const region of ['', 'ap southeast', 'AP', 'a'.repeat(33)]) assert.equal(parse({ region }), null, region);
		assert.equal(parseStoragePlace(new URL(`${link()}&bucket=second-bucket`).searchParams), null, 'a value given twice');
		assert.equal(parseStoragePlace(new URLSearchParams()), null);
	});

	test('a host with a bucket in it does not count at the large providers', () => {
		const parse = (host: string) => parseStoragePlace(new URL(link({ endpoint: `https://${host}` })).searchParams);
		for (const host of ['acme.s3.amazonaws.com', 'acme.s3.ap-southeast-2.amazonaws.com', 'my.acme.s3.eu-west-1.amazonaws.com', 's3-acme.s3.eu-west-1.amazonaws.com', 's3.s3.eu-west-1.amazonaws.com', 'acme.s3.cn-north-1.amazonaws.com.cn', 'acme-1234.s3-accesspoint.eu-west-1.amazonaws.com', 'acme.a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1.r2.cloudflarestorage.com', 'acme.syd1.digitaloceanspaces.com', 'acme.s3.us-west-004.backblazeb2.com', 'acme.s3.ap-southeast-2.wasabisys.com', 'acme.storage.googleapis.com']) assert.equal(parse(host), null, host);
		for (const host of ['s3.amazonaws.com', 's3.ap-southeast-2.amazonaws.com', 's3.us-gov-west-1.amazonaws.com', 's3-us-west-2.amazonaws.com', 's3.dualstack.eu-west-1.amazonaws.com', 's3-fips.us-east-1.amazonaws.com', 's3.cn-north-1.amazonaws.com.cn', 'a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1.r2.cloudflarestorage.com', 'a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1.eu.r2.cloudflarestorage.com', 'syd1.digitaloceanspaces.com', 's3.us-west-004.backblazeb2.com', 's3.wasabisys.com', 's3.ap-southeast-2.wasabisys.com', 'storage.googleapis.com', 'minio.example.com']) assert.equal(parse(host)?.endpoint, `https://${host}`, host);
	});

	test('signing in as someone else comes back to the same link, without an action', () => {
		const next = decodeURIComponent(switchLocation(new URL(`${link()}&/save`)).slice('/signin?next='.length));
		assert.deepEqual(parseStoragePlace(new URL(next, 'http://console.example').searchParams), PLACE);
		assert.equal(next.includes('/save'), false);
	});
});

describe('opening it', () => {
	test('signed out goes to sign-in, and what cannot be shown asks the API nothing', async () => {
		const calls = installFetch(() => envelope({ storage: null }));
		await assert.rejects(async () => load(event({ user: false })), (err: unknown) => isRedirect(err) && err.location.startsWith('/signin?next='));
		assert.equal((await load(event({ id: '..%2Fx' }))).view, 'invalid');
		assert.equal((await load(event({ url: link({ bucket: 'A' }) }))).view, 'invalid');
		assert.equal((await load(event({ orgs: [] }))).view, 'missing');
		assert.equal((await load(event({ orgs: [{ ...ORG, role: 'member' }] }))).view, 'refused');
		assert.equal(calls.length, 0);
	});

	test('it only reads, and says when exactly this place is set', async () => {
		const views: string[] = [];
		for (const storage of [null, STORED, { ...STORED, bucket: PLACE.bucket }, { ...STORED, bucket: PLACE.bucket, region: 'us-east-1' }]) {
			const calls = installFetch(() => envelope({ storage }));
			views.push((await load(event())).view);
			assert.deepEqual(calls.map((call) => [call.method, call.url.pathname]), [['GET', `/v1/orgs/${ORG.id}/backup-storage`]]);
		}
		assert.deepEqual(views, ['form', 'form', 'set', 'form']);
		installFetch(() => envelope({ other: 1 }));
		assert.equal((await load(event())).view, 'error');
		installFetch(() => envelope(null, 403, 'forbidden', 'not allowed'));
		assert.deepEqual(await load(event()).then(({ view, message }) => [view, message]), ['error', 'not allowed']);
	});
});

describe('the page', () => {
	test('it shows the place in full, sends exactly that and asks for the key only', () => {
		const body = html();
		for (const value of Object.values(PLACE)) assert.ok(text(body).includes(value), value);
		for (const [name, value] of Object.entries(PLACE)) {
			assert.match(input(body, name), /type="hidden"/);
			assert.ok(input(body, name).includes(`value="${value}"`), name);
		}
		assert.match(text(body), /Go on only if you use the storage at this endpoint and the bucket there is your own\..*Access key ID Secret access key .*The AI agent never sees it\..*Make a recovery key Paste the recovery key back/);
		checkCompact('storage', html, [/acme-backups/, /the bucket there is your own/]);
		assert.match(text(inFull(html)), /Approving for Home Lab Organization/);
	});

	test('with a storage set, the key is still typed and never filled in, and what changes stands beside it', () => {
		const body = html({ storage: STORED });
		assert.match(text(body), /acme-backups Now: old-backups/);
		assert.equal(body.match(/data-changed/g)?.length, 1, 'only what differs');
		assert.match(text(body), /This replaces the storage that is set now\. Go on only if you use the storage at this endpoint/);
		assert.ok(input(body, 'seen').includes(`value="${placeKey(STORED)}"`));
		assert.equal(body.includes('AKIAOLD'), false);
		assert.equal(text(body).includes('Leave empty'), false);
		for (const name of ['key_id', 'secret']) assert.match(input(body, name), /\srequired/, name);
		assert.match(text(body), /Use a new recovery key/, 'the recovery key stays');
	});

	test('no form without a valid link, the right or a need; the settings only for who may open them', () => {
		const cases: Array<[Record<string, unknown>, RegExp, boolean]> = [
			[{ view: 'set', storage: { ...STORED, ...PLACE } }, /already set/, true],
			[{ view: 'invalid', place: null }, /not complete/, true],
			[{ view: 'invalid', org: null, place: null }, /not complete/, false],
			[{ view: 'missing', org: null, place: null }, /does not exist/, false],
			[{ view: 'refused', place: null }, /Only an owner or admin/, false],
			[{ view: 'error', message: 'down' }, /down/, true]
		];
		for (const [over, says, settings] of cases) {
			const body = html(over);
			assert.match(text(body), says);
			assert.equal(body.includes('<form'), false, String(says));
			assert.equal(body.includes(`href="/orgs/${ORG.id}?tab=settings#backup-storage"`), settings, String(says));
		}
		const saved = html({ view: 'set', storage: { ...STORED, ...PLACE } }, { saved: true });
		assert.match(text(saved), /Backup storage saved\./);
		assert.equal(text(saved).includes('already set'), false);
	});

	test('it speaks the three languages', async () => {
		for (const [locale, title] of [['zh-CN', '连接备份存储'], ['zh-TW', '連接備份儲存空間']] as const) {
			await i18n.setLocale(locale);
			assert.match(text(html({ storage: STORED })), new RegExp(title));
		}
	});
});

describe('Save', () => {
	const form = { ...PLACE, key_id: 'AKIANEW', secret: 'the-secret-value', recovery_key: PUBLIC };
	const seen = placeKey(STORED);

	test('it sends the key once, and is found by the form', async () => {
		const calls = installFetch(() => envelope({ storage: STORED }));
		assert.deepEqual(await actions.save(event({ form: { ...form, seen } })), { saved: true });
		assert.deepEqual(calls.map((call) => call.method), ['GET', 'PUT']);
		assert.deepEqual(calls.slice(1).map((call) => [call.method, call.url.pathname, JSON.parse(call.body ?? '')]), [['PUT', `/v1/orgs/${ORG.id}/backup-storage`, form]]);
		assert.ok(findClientAction(new URL(`${link()}&/save`)));
	});

	test('without the key nothing is sent, so the saved one never opens a bucket that a link named', async () => {
		const calls = installFetch(() => envelope({ storage: STORED }));
		for (const over of [{ secret: '' }, { key_id: ' ' }]) assert.ok(isActionFailure(await actions.save(event({ form: { ...form, ...over } }))));
		assert.equal(calls.length, 0);
	});

	test('a storage set or changed since the page opened is not replaced unasked', async () => {
		const later = { ...STORED, bucket: 'set-meanwhile' };
		for (const [storage, saw] of [[STORED, ''], [later, seen], [null, seen]] as const) {
			const calls = installFetch(() => envelope({ storage }));
			const refused = await actions.save(event({ form: { ...form, seen: saw } }));
			assert.ok(isActionFailure(refused));
			assert.match((refused.data as unknown as { message: string }).message, /changed after you opened this page/);
			assert.deepEqual(calls.map((call) => call.method), ['GET']);
		}
	});

	test('a refusal shows above the form, without the secret, and may ask for the passkey again', async () => {
		installFetch((call) => (call.method === 'GET' ? envelope({ storage: null }) : envelope(null, 403, 'step_up_required', 'Check your passkey')));
		const refused = await actions.save(event({ form: { ...form, seen: '' } }));
		assert.ok(isActionFailure(refused));
		const data = refused.data as unknown as { stepUp: boolean };
		assert.equal(data.stepUp, true);
		assert.equal(JSON.stringify(data).includes(form.secret), false);
		assert.match(text(html({}, data)), /Check your passkey/);
	});
});
