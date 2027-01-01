// The page of a copy of an app's files to another host (api-v1 v1.141, docs/spec-volume-copy.md).
import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { databaseRequestView } from '../src/lib/database-request.ts';
import { i18n } from '../src/lib/i18n.ts';
import { openRequestHref, openRequestTypeLabel, parseOpenRequests } from '../src/lib/open-requests.ts';
import { parseVolumeCopyRequest } from '../src/lib/volume-copy.ts';
import { actions, load } from '../src/lib/volume-copy-page.ts';
import CopyVolumePage from '../src/routes/copy-volume/[id]/+page.svelte';
import { checkCompact, envelope, fakeEvent, inFull, installFetch, PROJECT, SHELL, TOKEN, USER, checkAsked } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const originalFetch = globalThis.fetch;
const ID = 'Abcdefghijklmnopqrstuvwxyz0123456789_-ABCDE';
const AT = '2026-12-29T09:00:00Z';
const COUNTS = { items: 12, files: 9, bytes: 5_000_000, skipped: 0, not_kept: 0, changed: 0 };
const NOTHING = { items: 0, files: 0, bytes: 0, skipped: 0, not_kept: 0, changed: 0 };

const page = (over: Record<string, unknown> = {}) => ({
	request_id: ID, state: 'pending', project_id: PROJECT.id, entry: 'web', volume: 'data', to_volume: 'data', from_host_id: 'x', to_host_id: 'y', mode: 'final',
	created_at: AT, expires_at: '2026-12-30T09:00:00Z', done_at: null, copy: null, project_name: 'Lab', org_name: 'Home Lab', reason: '',
	from: { id: 'x', name: 'us1', missing: [] }, to: { id: 'y', name: 'us2', missing: [] }, listens: 'us1', problem: '', stops: ['web', 'jobs'], other_processor: false, rehearsal: null, needs_passkey: true, ...over
});
const copy = (over: Record<string, unknown> = {}) => ({
	state: 'running', step: 'copy', wait: null, reason: null, created_at: AT, started_at: AT, finished_at: null, read: COUNTS, written: NOTHING,
	services: [{ name: 'web', host_name: 'us1', state: 'stopped' }], new_volume: 'held', tidying: false, ...over
});
const event = (input: { form?: Record<string, string | string[]>; user?: false } = {}) => {
	const user = input.user === false ? null : USER;
	return fakeEvent({ url: `http://console.example/copy-volume/${ID}`, session: user ? TOKEN : undefined, user, params: { id: ID }, form: input.form }).event as never;
};
const html = (over: Record<string, unknown> = {}, form: unknown = null) => {
	setPageUrl(`http://console.example/copy-volume/${ID}`);
	const request = parseVolumeCopyRequest(page(over));
	assert.ok(request);
	return render(CopyVolumePage as never, { props: { data: { ...SHELL, message: null, view: databaseRequestView(request.state), request }, form } as never }).body;
};
const text = (body: string) => body.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^">])+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
const shown = (over: Record<string, unknown>, mode = 'final', more: Record<string, unknown> = {}) => text(html({ state: 'approved', mode, copy: copy(over), ...more }));

after(() => {
	globalThis.fetch = originalFetch;
});
afterEach(() => i18n.setLocale('en'));

describe('the page of a copy of files', () => {
	test('signed out goes to sign-in; it fails closed on anything unexpected', async () => {
		await assert.rejects(async () => load(event({ user: false })), (err: unknown) => isRedirect(err) && err.location.startsWith('/signin?next='));
		assert.ok(parseVolumeCopyRequest(page()));
		assert.equal(parseVolumeCopyRequest(page({ state: 'withdrawn' }))?.state, 'withdrawn');
		for (const over of [
			{ state: 'x' }, { mode: 'x' }, { entry: 'My App' }, { volume: '../data' }, { to_volume: '' }, { from: {} }, { to: { name: 'us2' } }, { stops: null }, { stops: ['A B'] }, { problem: null },
			{ other_processor: null }, { needs_passkey: false }, { rehearsal: {} }, { expires_at: 'x' }, { copy: {} }, { copy: copy({ step: 'x' }) }, { copy: copy({ read: { ...COUNTS, files: -1 } }) },
			{ copy: copy({ services: [{ name: 'web' }] }) }, { copy: copy({ new_volume: 'x' }) }, { copy: copy({ tidying: null }) }
		]) assert.equal(parseVolumeCopyRequest(page(over)), null, JSON.stringify(over));
	});

	test('a final copy names both hosts and what stops, and waits for the passkey', () => {
		const body = html({ reason: '<a href="https://evil.test">x</a>' });
		const said = text(body);
		assert.match(said, /^Copy the files of web to us2 This copies the files of an app from one host to another\. Only you can approve it\./);
		assert.match(said, /App web in “Lab”\. Its files are copied from us1 to us2\./);
		assert.match(said, /Volume data on us2 is filled It must be empty\. Every file is compared/);
		assert.match(said, /These apps on us1 stop: web, jobs After a good copy they stay stopped/);
		assert.match(said, /From us1 · volume data To us2 · volume data Last rehearsal None yet\./);
		assert.match(inFull(() => text(html())), /through the web proxy of us1/);
		assert.deepEqual([...body.matchAll(/<input(?=[^>]*name="stop")[^>]*value="([^"]*)"/g)].map((m) => m[1]), ['web', 'jobs']);
		assert.match(body, /<button(?=[^>]*id="copy-approve")(?=[^>]*\sdisabled(=|\s|>))/);
		assert.equal(body.includes('<a href="https://evil.test"'), false);
		assert.equal(said.includes('different processors'), false);
	});

	test('no running app, another processor, and the last rehearsal', () => {
		const said = inFull(() => text(html({ stops: [], other_processor: true, rehearsal: { finished_at: AT, seconds: 125, counts: { ...COUNTS, not_kept: 2, skipped: 1 } } })));
		assert.match(said, /No running app uses the volume, so none stops\./);
		assert.match(said, /different processors/);
		assert.match(said, /2 min 5 s for 9 files, 5(\.0)? MB .* 1 socket or pipe is left out\. 2 system attributes of files are not copied\./);
	});

	test('a rehearsal stops nothing', () => {
		const said = inFull(() => text(html({ mode: 'rehearsal', stops: [] })));
		assert.match(said, /^Rehearse copying the files of web to us2 .* it keeps running\. .* it is emptied again afterwards\..* No app stops\..* Start the rehearsal/);
	});

	test('what is missing keeps the button away, and Decline stays', () => {
		for (const [over, sentence] of [
			[{ problem: 'neither host can take a connection' }, /cannot start until this is fixed\..* neither host can take a connection/],
			[{ to: { id: 'y', name: 'us2', missing: [{ code: 'offline', msg: 'the host is offline' }] } }, /us2: the host is offline/],
			[{ from: { id: 'x', name: '', missing: [{ code: 'access', msg: 'no access' }] } }, /no access/]
		] as const) {
			const body = html(over);
			assert.match(text(body), sentence);
			assert.equal(body.includes('copy-approve'), false);
			assert.match(text(body), /Decline/);
		}
	});

	test('approve sends the apps that the page showed', async () => {
		const calls = installFetch(() => envelope(page({ state: 'approved' })));
		assert.deepEqual(await actions.approve(event({ form: { stop: ['web', 'jobs'] } })), { approved: true });
		assert.deepEqual([calls[0].url.pathname, JSON.parse(calls[0].body ?? '')], [`/v1/volume-copy-requests/${ID}/approve`, { stops: ['web', 'jobs'] }]);
	});

	test('once approved it shows how the copy goes and ends', () => {
		assert.match(shown({ state: 'queued', step: 'check', wait: { code: 'host_offline', msg: 'the host is offline' } }), /Waiting to start the host is offline/);
		assert.match(shown({}), /This page shows how the copy goes.* Copying and comparing Read 9 files, 5(\.0)? MB Written 0 files.* Stopped now: web/);
		const done = shown({ state: 'succeeded', finished_at: AT, written: COUNTS, new_volume: 'ready', services: [{ name: 'web', host_name: 'us1', state: 'left' }] });
		assert.match(done, /The files are on us2, and every one is the same as on us1\..* What is left to do Deploy web on us2\. Point its hostname to us2, .* stays stopped and keeps its files.* Ended .* Open the catalog of “Lab”/);
		assert.match(shown({ state: 'succeeded', new_volume: 'ready' }, 'final', { to_volume: 'data-2' }), /Use volume data-2 instead of data in the entry web\./);
		const tried = shown({ state: 'succeeded', new_volume: 'emptied' }, 'rehearsal');
		assert.match(tried, /The rehearsal worked\./);
		assert.equal(tried.includes('What is left to do'), false);
		const failed = shown({ state: 'failed', reason: { code: 'lost', msg: 'the connection was lost' }, new_volume: 'left_alone', tidying: true, services: [{ name: 'web', host_name: 'us1', state: 'not_started' }] });
		assert.match(failed, /The copy failed\. The files on us1 were not changed\. the connection was lost .* could not be started again on us1: web\. .* so it was left as it is\. Deploybot is still tidying up/);
		assert.match(text(html({ state: 'approved' })), /already used/);
		assert.match(text(html({ state: 'declined' })), /was declined\. Nothing was copied/);
	});

	test('in both Chinese scripts', async () => {
		await i18n.setLocale('zh-CN');
		assert.match(text(html()), /将 web 的文件复制到 us2 .*us1 上的这些应用会停止：web、jobs/);
		await i18n.setLocale('zh-TW');
		assert.match(text(html()), /將 web 的檔案複製到 us2 .*us1 上的這些應用程式會停止：web、jobs/);
	});

	test('compact: both hosts, what stops and how to go back stay in view', () => {
		const sides = [/From us1 · volume data/, /To us2 · volume data/, /Last rehearsal/];
		checkCompact('final', () => html(), [...sides, /It must be empty\./, /These apps on us1 stop: web, jobs/, /they stay stopped/, /To go back, start the app on us1/], [/Expires/, /web proxy of/]);
		checkCompact('rehearsal', () => html({ mode: 'rehearsal', stops: [] }), [...sides, /emptied again/], [/Expires/]);
	});
});

test('the Requests page lists the request and links to it by its handle', () => {
	const handle = 'ab'.repeat(32);
	const parsed = parseOpenRequests({ items: [{ type: 'volume_copy', handle, project_id: PROJECT.id, project_name: 'Lab', subject: 'web', expires_at: AT, created_at: AT }] });
	assert.equal(parsed && openRequestHref(parsed[0]), `/copy-volume/h-${handle}`);
	assert.equal(openRequestTypeLabel('volume_copy'), "Copy an app's files");
});

test("the assistant's request names the assistant, in every state", () => checkAsked(html));
