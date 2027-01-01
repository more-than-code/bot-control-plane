// Database backups in the console (api-v1 v1.91, docs/spec-database-backup.md): the Databases tab, the organization's
// Backup storage and the page a person approves an agent's request on.
import assert from 'node:assert/strict';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { after, afterEach, describe, test } from 'node:test';
import { render } from 'svelte/server';
import { databaseWho } from '../src/lib/approval-who.ts';
import { databaseRequestTitle, databaseRequestView, parseDatabaseRequest, settingRows } from '../src/lib/database-request.ts';
import { actions as requestActions, load as requestLoad } from '../src/lib/database-request-page.ts';
import {
	keepsLess,
	leftOut,
	parseBackupStorage,
	parseDatabase,
	parseItems,
	parseRecoveryKey,
	parseRun,
	recoveryPosted,
	scheduleText
} from '../src/lib/database-shape.ts';
import { urlRefs } from '../src/lib/env-references.ts';
import { i18n } from '../src/lib/i18n.ts';
import { problemKindOf } from '../src/lib/notifications.ts';
import { openRequestHref, openRequestTypeLabel, parseOpenRequests } from '../src/lib/open-requests.ts';
import { actions as orgActions, load as orgLoad } from '../src/lib/org-page.ts';
import { parseMoveRequest } from '../src/lib/move-request.ts';
import { actions as moveActions, load as moveLoad } from '../src/lib/move-request-page.ts';
import { parseRestoreRequest } from '../src/lib/restore-request.ts';
import { actions as restoreActions, load as restoreLoad } from '../src/lib/restore-request-page.ts';
import { actions as projectActions, load as projectLoad } from '../src/lib/project-page.ts';
import MovePage from '../src/routes/move/[id]/+page.svelte';
import RestorePage from '../src/routes/restore/[id]/+page.svelte';
import RequestPage from '../src/routes/database/[id]/+page.svelte';
import BackupStorageCard from '../src/routes/orgs/[id]/BackupStorageCard.svelte';
import BackupStorageForm from '../src/routes/orgs/[id]/BackupStorageForm.svelte';
import DatabaseForm from '../src/routes/projects/[id]/DatabaseForm.svelte';
import DatabasesSection from '../src/routes/projects/[id]/DatabasesSection.svelte';
import { createRawSnippet } from 'svelte';
import { checkCompact, envelope, fakeEvent, inFull, installFetch, ORG, PROJECT, SHELL, TOKEN, USER, checkAsked } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const HOST = '33333333-4444-4555-8666-777777777777';
const OTHER_HOST = '22222222-4444-4555-8666-777777777777';
const RUN = '44444444-5555-4666-8777-888888888888';
const AT = '2026-12-25T10:00:00Z';
const PUBLIC = `age1${'q'.repeat(58)}`;
const PRIVATE = `AGE-SECRET-KEY-1${'Q'.repeat(58)}`;
const ID = 'DaTaBaSeReQuEsT01234567890-_abcdefghijklmno';
const originalFetch = globalThis.fetch;

const SETTINGS = {
	host_id: HOST,
	url_ref: 'app-secrets.DATABASE_URL',
	read_url_ref: '',
	network: 'host',
	networks: [],
	schemas: ['public'],
	schedule: { every: 'hourly' },
	keep: { hourly_days: 2, daily_days: 31 },
	test: 'weekly'
};

function run(over: Record<string, unknown> = {}): Record<string, unknown> {
	return {
		id: RUN, kind: 'backup', reason_names: [], source_run_id: null, source_at: null, checking: false, services: [], trigger: 'schedule', via: 'schedule', state: 'succeeded', wait: null, reason: null, created_at: AT, started_at: AT, finished_at: AT,
		bytes: 5000, stored: true, server_version: 180001, tables: 3, rows: 42, skipped_counts: 0, other_schemas: [], other_schema_total: 0, large_objects: 0, log_tail: [],
		...over
	};
}

function database(over: Record<string, unknown> = {}): Record<string, unknown> {
	return { name: 'shop', ...SETTINGS, host_name: 'us1', next_run_at: AT, last_run: run(), last_good: run(), last_test: null, last_restore: null, missing: [], created_at: AT, updated_at: AT, ...over };
}

const STORAGE = { endpoint: 'https://s3.ap-southeast-2.amazonaws.com', region: 'ap-southeast-2', bucket: 'backups', key_id: 'AKIA123', recovery_key: PUBLIC, created_at: AT };

function text(body: string): string {
	return body.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^">])+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
}

const cancel = createRawSnippet(() => ({ render: () => '<span></span>' }));

after(() => {
	globalThis.fetch = originalFetch;
});
afterEach(() => i18n.setLocale('en'));

describe('the shapes', () => {
	test('a database, and nothing else its answer might carry', () => {
		const parsed = parseDatabase(database({ url: 'postgres://leaked', last_run: run({ dump_link: 'leaked' }) }));
		assert.ok(parsed);
		assert.equal(JSON.stringify(parsed).includes('leaked'), false);
		assert.deepEqual(parsed.schedule, { every: 'hourly', at: '', day: '' });
	});

	test('fails closed on anything unexpected', () => {
		const bad: Array<Record<string, unknown>> = [
			{ name: 'Shop' },
			{ host_id: 'x' },
			{ url_ref: 'no-key' },
			{ read_url_ref: 'postgres://x' },
			{ read_url_ref: undefined },
			{ network: 'bridge' },
			{ schemas: [] },
			{ schedule: { every: 'daily' } },
			{ schedule: { every: 'hourly', at: '03:00' } },
			{ schedule: { every: 'weekly', at: '03:00' } },
			{ keep: { hourly_days: 0, daily_days: 1 } },
			{ next_run_at: 'soon' },
			{ last_run: { id: 'x' } },
			{ last_good: undefined },
			{ last_test: undefined },
			{ last_restore: { id: 'x' } },
			{ test: 'daily' },
			{ missing: [{ code: 'storage' }] }
		];
		for (const over of bad) assert.equal(parseDatabase(database(over)), null, JSON.stringify(over));
		for (const over of [{ state: 'lost' }, { bytes: -1 }, { stored: 'yes' }, { log_tail: 'x' }, { kind: 'move' }, { source_at: 'x' }, { checking: null }, { services: [{ name: 'web' }] }]) assert.equal(parseRun(run(over)), null, JSON.stringify(over));
		assert.deepEqual(parseItems({ items: [database(), {}] }, parseDatabase)?.omitted, 1);
		assert.equal(parseItems({}, parseDatabase), null);
	});

	test('the storage: none is null, a malformed answer is not "none"', () => {
		assert.equal(parseBackupStorage({ storage: null }), null);
		assert.equal(parseBackupStorage({ storage: { ...STORAGE, secret: 'leaked' } })?.bucket, 'backups');
		assert.equal(JSON.stringify(parseBackupStorage({ storage: { ...STORAGE, secret: 'leaked' } })).includes('leaked'), false);
		for (const bad of [null, {}, { storage: 1 }, { storage: { ...STORAGE, endpoint: 'http://x' } }, { storage: { ...STORAGE, recovery_key: PRIVATE } }]) {
			assert.equal(parseBackupStorage(bad), undefined, JSON.stringify(bad));
		}
	});

	test('the recovery key: only a public key is ever sent', () => {
		const made = parseRecoveryKey({ recovery_key: PRIVATE, public_key: PUBLIC });
		assert.ok(made);
		assert.equal(parseRecoveryKey({ recovery_key: PUBLIC, public_key: PUBLIC }), null);
		assert.equal(recoveryPosted(` ${PRIVATE}\n`, made), PUBLIC);
		assert.equal(recoveryPosted(PUBLIC, null), PUBLIC);
		for (const wrong of ['', PRIVATE.slice(0, -1), `${PRIVATE}X`]) assert.equal(recoveryPosted(wrong, made), null);
		assert.equal(recoveryPosted(PRIVATE, null), null);
	});

	test('the words for a schedule, and which change deletes sooner', () => {
		assert.equal(scheduleText({ every: 'weekly', at: '03:30', day: 'monday' }), 'Every Monday at 03:30 UTC');
		assert.equal(keepsLess({ hourly_days: 2, daily_days: 31 }, { hourly_days: 3, daily_days: 30 }), true);
		assert.equal(keepsLess({ hourly_days: 2, daily_days: 31 }, { hourly_days: 2, daily_days: 90 }), false);
	});

	test('what a good backup leaves out', () => {
		const parsed = parseRun(run({ other_schemas: ['audit'], other_schema_total: 3, large_objects: 1 }));
		assert.ok(parsed);
		assert.deepEqual(leftOut(parsed), [
			'Schemas audit and 2 more are not in the backup. Add them in the settings if you need them.',
			'1 large object is not in the backup. Large objects are not supported.'
		]);
	});
});

describe('the Databases tab', () => {
	const url = `http://console.example/projects/${PROJECT.id}?tab=databases`;
	const section = (over: Record<string, unknown> = {}, rows = [database()]) => {
		setPageUrl(url);
		const databases = parseItems({ items: rows }, parseDatabase)?.items ?? [];
		return render(DatabasesSection, {
			props: { databases, canAdmin: true, canOrgAdmin: true, hosts: [], envSets: [], project: { ...PROJECT, org_id: ORG.id, org_name: 'Home Lab' }, ...over } as never
		}).body;
	};
	const event = (form: Record<string, string | string[]> | undefined) =>
		fakeEvent({ url, method: form ? 'POST' : 'GET', session: TOKEN, user: USER, projects: [PROJECT], orgs: [ORG], params: { id: PROJECT.id }, form }).event as never;

	test('the load reads the databases, and for an admin the hosts and env sets of the form', async () => {
		const asked: string[] = [];
		installFetch((call) => {
			asked.push(call.url.pathname);
			if (call.url.pathname.endsWith('/databases')) return envelope({ items: [database()] });
			if (call.url.pathname === `/v1/projects/${PROJECT.id}`) return envelope(PROJECT);
			return envelope({ items: [], next_cursor: null });
		});
		const loaded = (await projectLoad(event(undefined))) as { tab: string; databases: unknown[]; databasesMessage: string | null };
		assert.equal(loaded.tab, 'databases');
		assert.equal(loaded.databases.length, 1);
		assert.equal(loaded.databasesMessage, null);
		assert.deepEqual(asked.map((path) => path.split('/').at(-1)).sort(), [PROJECT.id, 'databases', 'env-sets', 'hosts'].sort());
	});

	test('a database says what was backed up, when the next one is, and what is left out', () => {
		const good = run({ other_schemas: ['audit'], other_schema_total: 1 });
		const said = text(section({}, [database({ last_run: good, last_good: good })]));
		assert.match(said, /shop Last good backup .* 3 tables, 42 rows Last restore test None yet Every week Next backup .* Schedule Every hour Kept Every copy for 2 days, then one a day for 31 days Schemas public Source us1 · Host network · app-secrets\.DATABASE_URL Not backed up Schemas audit are not in the backup/);
		assert.equal(said.includes('Last backup '), false, 'the last run is the last good one');
	});

	test('a failed run says why, and Back up now waits while one is going', () => {
		const failed = run({ id: HOST, state: 'failed', reason: { code: 'login', msg: 'the database refused the user or password' }, error_code: '28P01' });
		assert.match(text(section({}, [database({ last_run: failed })])), /Last backup .* Failed the database refused the user or password \(28P01\)/);
		const waiting = section({}, [database({ last_run: run({ id: HOST, state: 'queued', wait: { code: 'host_offline', msg: 'the host is offline' }, finished_at: null }) })]);
		assert.match(text(waiting), /Waiting the host is offline/);
		assert.match(waiting, /<button(?=[^>]*aria-label="Back up shop now")(?=[^>]*\sdisabled(=|\s|>))/);
	});

	test('a missing storage is said once, and each fix links to where it is made', () => {
		const storage = { code: 'storage', msg: 'the organization has no backup storage' };
		const rows = [database({ missing: [storage, { code: 'secret_missing', msg: 'no secret' }] }), database({ name: 'second', missing: [storage, { code: 'image_not_allowed', msg: 'no image' }] })];
		const body = section({}, rows);
		assert.equal(text(body).split('has no backup storage yet').length, 2);
		assert.match(body, new RegExp(`href="/orgs/${ORG.id}\\?tab=settings#backup-storage"`));
		assert.match(body, new RegExp(`href="/projects/${PROJECT.id}\\?tab=settings#env-sets"`));
		assert.match(body, new RegExp(`href="/hosts/${HOST}\\?tab=policy"`));
		const member = section({ canOrgAdmin: false }, rows);
		assert.equal(/#backup-storage|tab=policy/.test(member), false);
		assert.match(text(member), /Ask an owner or admin of the organization/);
	});

	test('a viewer reads and cannot act', () => {
		const body = section({ canAdmin: false, canOrgAdmin: false });
		assert.equal(/Add database|Back up now|Edit settings|Remove database|Test restore|Restore$|Restore the safety/.test(text(body)), false);
		assert.match(text(body), /Backup history/);
		assert.match(text(section({ canAdmin: false }, [])), /Ask a project owner or admin to add one/);
	});

	test('a URL can be a secret, or a plain value that takes one from its own set', () => {
		const key = (name: string, value: string | null) => ({ key: name, is_secret: value == null, value, preview: null, reveal_pending: false, needs_value: false });
		const sets = [
			{ name: 'db', keys: [key('PASSWORD', null), key('TEMPLATE', 'postgres://app:${PASSWORD}@db/app'), key('HOST', 'db'), key('NO_SECRET', 'postgres://${HOST}/app'), key('ESCAPED', '$${PASSWORD}'), key('OPEN', '${PASSWORD}${')] },
			{ name: 'other', keys: [key('ELSEWHERE', 'postgres://app:${PASSWORD}@db/app')] }
		];
		assert.deepEqual(urlRefs(sets as never), ['db.PASSWORD', 'db.TEMPLATE']);
	});

	test('the form offers only secrets, and hosts that can run containers', () => {
		const key = (name: string, is_secret: boolean) => ({ key: name, is_secret, value: null, preview: null, reveal_pending: false, needs_value: false });
		const body = render(DatabaseForm, {
			props: { database: parseDatabase(database()), hosts: [], envSets: [{ name: 'app-secrets', keys: [key('PLAIN', false)] }], projectSlug: 'lab', action: '?/saveDatabase', onSettled() {}, cancel } as never
		}).body;
		assert.match(body, /value="edit" name="mode"/);
		assert.match(text(body), /app-secrets\.DATABASE_URL/);
		assert.match(text(body), /us1/);
		assert.equal(/deletes older copies sooner/.test(text(body)), false);
	});

	const form = {
		mode: 'edit', name: 'shop', host_id: HOST, url_ref: 'app-secrets.DATABASE_URL', read_url_ref: 'app-secrets.READ_URL', network: 'project', networks: 'shared-net', schemas: 'public, app public',
		every: 'weekly', at: '03:30', day: 'monday', hourly_days: '2', daily_days: '31', test: 'off'
	};

	test('saving sends every setting', async () => {
		const calls = installFetch(() => envelope(database()));
		await assert.rejects(async () => projectActions.saveDatabase(event(form)), (err: unknown) => isRedirect(err));
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname]), [['GET', `/v1/projects/${PROJECT.id}/databases/shop`], ['PUT', `/v1/projects/${PROJECT.id}/databases/shop`]]);
		assert.deepEqual(JSON.parse(calls[1].body ?? ''), {
			host_id: HOST, url_ref: 'app-secrets.DATABASE_URL', read_url_ref: 'app-secrets.READ_URL', network: 'project', networks: ['shared-net'], schemas: ['public', 'app'],
			schedule: { every: 'weekly', at: '03:30', day: 'monday' }, keep: { hourly_days: 2, daily_days: 31 }, test: 'off'
		});
	});

	test('adding never replaces a database that is there', async () => {
		let there = true;
		const calls = installFetch((call) => (call.method === 'GET' && !there ? envelope(null, 404, 'not_found', 'not found') : envelope(database())));
		const refused = await projectActions.saveDatabase(event({ ...form, mode: 'create' }));
		assert.ok(isActionFailure(refused));
		assert.equal((refused.data as unknown as { databaseForm: string }).databaseForm, '');
		assert.deepEqual(calls.map((call) => call.method), ['GET']);
		there = false;
		await assert.rejects(async () => projectActions.saveDatabase(event({ ...form, mode: 'create' })), (err: unknown) => isRedirect(err));
		assert.deepEqual(calls.map((call) => call.method), ['GET', 'GET', 'PUT']);
	});

	test('editing never brings back a database that was removed meanwhile', async () => {
		const calls = installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		const refused = await projectActions.saveDatabase(event(form));
		assert.ok(isActionFailure(refused));
		assert.match((refused.data as unknown as { message: string }).message, /shop was removed from backups meanwhile/);
		assert.deepEqual(calls.map((call) => call.method), ['GET']);
	});

	test('a wrong value is refused here, and a passkey refusal is passed on', async () => {
		const calls = installFetch(() => assert.fail('nothing is sent'));
		for (const over of [{ name: 'Shop' }, { host_id: '' }, { url_ref: 'x' }, { read_url_ref: 'x' }, { schemas: ' ' }, { at: '3:30' }, { day: '' }, { every: 'yearly' }, { hourly_days: '8' }, { daily_days: '1.5' }]) {
			const refused = await projectActions.saveDatabase(event({ ...form, ...over }));
			assert.ok(isActionFailure(refused), JSON.stringify(over));
			assert.equal(refused.status, 400);
		}
		assert.equal(calls.length, 0);
		installFetch(() => envelope(null, 403, 'step_up_required', 'Check your passkey'));
		const guarded = await projectActions.saveDatabase(event(form));
		assert.ok(isActionFailure(guarded));
		assert.deepEqual({ ...(guarded.data as unknown as object) }, { scope: 'databases', message: 'Check your passkey', databaseForm: 'shop', databaseRemove: null, databaseMove: null, databaseName: null, stepUp: true });
	});

	test('back up now and remove name the database; a refusal shows on its card or in the remove dialog', async () => {
		const calls = installFetch(() => envelope({}));
		for (const action of ['backupDatabase', 'removeDatabase']) await assert.rejects(async () => projectActions[action](event({ name: 'shop' })), (err: unknown) => isRedirect(err));
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname]), [
			['POST', `/v1/projects/${PROJECT.id}/databases/shop/backup`],
			['DELETE', `/v1/projects/${PROJECT.id}/databases/shop`]
		]);
		installFetch(() => envelope(null, 409, 'conflict', 'A backup is going'));
		const refused = await projectActions.backupDatabase(event({ name: 'shop' }));
		assert.ok(isActionFailure(refused));
		assert.match(text(section({ failure: refused.data })), /A backup is going/);
		installFetch(() => envelope(null, 403, 'step_up_required', 'Check your passkey'));
		const kept = await projectActions.removeDatabase(event({ name: 'shop' }));
		assert.ok(isActionFailure(kept));
		assert.deepEqual({ ...(kept.data as unknown as object) }, { scope: 'databases', message: 'Check your passkey', databaseForm: null, databaseRemove: 'shop', databaseMove: null, databaseName: null, stepUp: true });
	});

	test('a restore: what it read, which services stayed off, and its safety copy; everything waits while one runs', () => {
		const restore = run({ id: HOST, kind: 'restore', source_at: AT, other_schemas: ['audit'], other_schema_total: 1, services: [{ name: 'web', host_name: 'us1', state: 'started' }, { name: 'jobs', host_name: 'us1', state: 'not_started' }] });
		const body = section({}, [database({ last_restore: restore, last_test: run({ kind: 'test', source_at: AT, bytes: 0, stored: false }) })]);
		const said = text(body);
		assert.match(said, /Last restore .* Backup from .* Restored Not started again: jobs on us1\. Start them on the Catalog tab\. Restore the safety copy/);
		assert.equal(said.includes('not in the backup'), false);
		assert.match(said, /Last restore test .* Passed 3 tables, 42 rows Every week/);
		assert.match(body, new RegExp(`<input[^>]*value="${HOST}"[^>]*name="run"`));
		const going = section({}, [database({ last_restore: run({ id: HOST, kind: 'restore', state: 'running', checking: true, bytes: 0, stored: false, services: [{ name: 'web', host_name: 'us1', state: 'stopped' }] }) })]);
		assert.match(text(going), /Checking The connection was lost at the last moment\..* Stopped until the restore ends: web on us1/);
		for (const label of ['Back up shop now', 'Test a restore of shop now', 'Restore the newest backup of shop']) {
			assert.match(going, new RegExp(`<button(?=[^>]*aria-label="${label}")(?=[^>]*\\sdisabled(=|\\s|>))`), label);
		}
		const failed = run({ kind: 'test', state: 'failed', reason: { code: 'rows', msg: 'the loaded tables do not match' }, reason_names: ['public.people'] });
		assert.match(text(section({}, [database({ last_test: failed })])), /Failed the loaded tables do not match: public\.people/);
	});

	test('test and restore: a restore opens the page where it is confirmed', async () => {
		const calls = installFetch((call) => envelope(call.url.pathname.endsWith('/database-requests') ? { request_id: ID, url: `https://evil.test/restore/${ID}`, expires_at: AT } : run()));
		await assert.rejects(async () => projectActions.testDatabase(event({ name: 'shop' })), (err: unknown) => isRedirect(err));
		await assert.rejects(async () => projectActions.restoreDatabase(event({ name: 'shop', run: RUN })), (err: unknown) => isRedirect(err) && err.location === `/restore/${ID}`);
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname]), [
			['POST', `/v1/projects/${PROJECT.id}/databases/shop/test`],
			['POST', `/v1/projects/${PROJECT.id}/database-requests`]
		]);
		assert.deepEqual(JSON.parse(calls[1].body ?? ''), { kind: 'restore', name: 'shop', run_id: RUN });
		installFetch(() => envelope({ request_id: '../x' }));
		assert.ok(isActionFailure(await projectActions.restoreDatabase(event({ name: 'shop' }))));
		assert.ok(isActionFailure(await projectActions.restoreDatabase(event({ name: 'shop', run: 'x' }))));
	});

	test('a move: the dialog needs another database, and opens the page where it is confirmed', async () => {
		assert.equal(text(section({}, [database()])).includes('Move'), false);
		assert.match(section({}, [database(), database({ name: 'shop-new' })]), /Move<\/button>|Move\s*<!--/);
		const calls = installFetch(() => envelope({ request_id: ID, url: `https://evil.test/move/${ID}`, expires_at: AT }));
		await assert.rejects(async () => projectActions.moveDatabase(event({ from: 'shop', name: 'shop-new', mode: 'final' })), (err: unknown) => isRedirect(err) && err.location === `/move/${ID}`);
		assert.deepEqual(JSON.parse(calls[0].body ?? ''), { kind: 'move', name: 'shop-new', from: 'shop', mode: 'final' });
		installFetch(() => assert.fail('nothing is sent'));
		assert.ok(isActionFailure(await projectActions.moveDatabase(event({ from: 'shop', name: 'shop-new', mode: 'both' }))));
		installFetch(() => envelope(null, 400, 'bad_request', 'other schemas'));
		const refused = await projectActions.moveDatabase(event({ from: 'shop', name: 'shop-new', mode: 'rehearsal' }));
		assert.ok(isActionFailure(refused));
		assert.equal((refused.data as unknown as { databaseMove: string }).databaseMove, 'shop');
	});

	test('the backup of a move says what it holds, and what it left stopped', () => {
		const held = (state: string) => text(section({}, [database({ last_run: run({ id: HOST, services: [{ name: 'web', host_name: 'us1', state }] }) })]));
		assert.match(held('stopped'), /Good Stopped until the move ends: web on us1/);
		assert.match(held('left'), /Good Left stopped after the move: web on us1\. Point them at the new database/);
	});

	test('the history reads the newest runs', async () => {
		const calls = installFetch(() => envelope({ items: [run()] }));
		const read = (await projectActions.databaseRuns(event({ name: 'shop' }))) as { runs: unknown[] };
		assert.equal(read.runs.length, 1);
		assert.equal(calls[0].url.pathname + calls[0].url.search, `/v1/projects/${PROJECT.id}/databases/shop/runs?limit=50`);
	});
});

describe('the organization Backup storage', () => {
	const url = `http://console.example/orgs/${ORG.id}?tab=settings`;
	const event = (form?: Record<string, string>) =>
		fakeEvent({ url, method: form ? 'POST' : 'GET', session: TOKEN, user: USER, orgs: [ORG], params: { id: ORG.id }, form }).event as never;
	const card = (over: Record<string, unknown> = {}) => {
		setPageUrl(url);
		return render(BackupStorageCard, { props: { storage: null, orgId: ORG.id, orgName: 'Home Lab', ...over } as never }).body;
	};

	test('Settings reads it, and its failure stays in the card', async () => {
		installFetch((call) => {
			if (call.url.pathname.endsWith('/backup-storage')) return envelope(null, 503, 'unavailable', 'try later');
			if (call.url.pathname === `/v1/orgs/${ORG.id}`) return envelope(ORG);
			return envelope({ items: [], next_cursor: null });
		});
		const loaded = (await orgLoad(event())) as { message: string | null; storageMessage: string | null };
		assert.deepEqual([loaded.message, loaded.storageMessage], [null, 'try later']);
		const body = card({ message: loaded.storageMessage });
		assert.match(text(body), /try later/);
		assert.equal(text(body).includes('Set up storage'), false, 'unknown is not "none"');
	});

	test('it shows the bucket and the public half of the recovery key', () => {
		assert.match(card(), /id="backup-storage"/);
		assert.match(text(card()), /Set up storage Not set up/);
		assert.match(text(card({ storage: STORAGE })), new RegExp(`Change storage Remove storage .*Bucket backups Access key ID AKIA123 Recovery key \\(public half\\) ${PUBLIC}`));
	});

	test('the form: the recovery key is asked for the first time only, and what is pasted has no name to post', () => {
		const props = { orgId: ORG.id, action: '?/saveBackupStorage', message: null, stepUp: false, onSettled() {}, cancel };
		const first = render(BackupStorageForm, { props: { ...props, storage: null } as never }).body;
		assert.match(text(first), /Make a recovery key Paste the recovery key back/);
		assert.deepEqual([...first.matchAll(/<input[^>]*\sname="([^"]+)"/g)].map((m) => m[1]), ['endpoint', 'region', 'bucket', 'key_id', 'secret', 'recovery_key']);
		const change = render(BackupStorageForm, { props: { ...props, storage: STORAGE } as never }).body;
		assert.match(text(change), /Leave empty to keep the saved one\..*Use a new recovery key/);
		assert.equal(change.includes('name="recovery_key"'), false);
	});

	test('saving leaves out what is kept, and no answer carries the secret', async () => {
		const form = { endpoint: ' https://s3.example.com ', region: 'r', bucket: 'b', key_id: 'k', secret: 'the-secret-value', recovery_key: PUBLIC };
		const calls = installFetch(() => envelope({ storage: STORAGE }));
		await assert.rejects(async () => orgActions.saveBackupStorage(event(form)), (err: unknown) => isRedirect(err));
		await assert.rejects(async () => orgActions.saveBackupStorage(event({ ...form, secret: '', recovery_key: '' })), (err: unknown) => isRedirect(err));
		assert.deepEqual(calls.map((call) => JSON.parse(call.body ?? '')), [
			{ ...form, endpoint: 'https://s3.example.com' },
			{ endpoint: 'https://s3.example.com', region: 'r', bucket: 'b', key_id: 'k' }
		]);
		installFetch(() => envelope(null, 403, 'step_up_required', 'Check your passkey'));
		const refused = await orgActions.saveBackupStorage(event(form));
		assert.ok(isActionFailure(refused));
		assert.deepEqual({ ...(refused.data as unknown as object) }, { scope: 'settings', message: 'Check your passkey', field: 'saveStorage', stepUp: true });
		const removed = await orgActions.removeBackupStorage(event({}));
		assert.ok(isActionFailure(removed));
		assert.equal((removed.data as unknown as { field: string }).field, 'removeStorage');
	});
});

describe('the database request page', () => {
	const page = (over: Record<string, unknown> = {}) => ({
		request_id: ID, kind: 'setup', state: 'pending', project_id: PROJECT.id, name: 'shop', settings: SETTINGS, created_at: AT, expires_at: '2026-12-26T10:00:00Z', done_at: null,
		project_name: 'Lab', org_name: 'Home Lab', host_name: 'us1', current_host_name: over.current ? 'us1' : '', reason: '', current: null, missing: [], needs_passkey: false, ...over
	});
	const event = (input: { id?: string; form?: Record<string, string>; user?: false } = {}) => {
		const id = input.id ?? ID;
		const user = input.user === false ? null : USER;
		return fakeEvent({ url: `http://console.example/database/${id}`, session: user ? TOKEN : undefined, user, params: { id }, form: input.form }).event as never;
	};
	const html = (data: object, form: unknown = null) => {
		setPageUrl(`http://console.example/database/${ID}`);
		return render(RequestPage as never, { props: { data: { ...SHELL, message: null, ...data }, form } as never }).body;
	};
	const open = (over: Record<string, unknown> = {}) => html({ view: 'form', request: parseDatabaseRequest(page(over)) });

	test("the assistant's request names the assistant, in every state", () => checkAsked((over, form) => {
		const request = parseDatabaseRequest(page(over));
		assert.ok(request);
		return html({ view: databaseRequestView(request.state), request }, form);
	}));

	test('signed out goes to sign-in and back', async () => {
		await assert.rejects(async () => requestLoad(event({ user: false })), (err: unknown) => isRedirect(err) && err.location === `/signin?next=${encodeURIComponent(`/database/${ID}`)}`);
	});

	test('it fails closed on anything unexpected', () => {
		for (const over of [{ kind: 'restore' }, { state: 'filled' }, { project_id: 'x' }, { name: 'X' }, { settings: {} }, { current: {} }, { missing: null }, { needs_passkey: 'no' }, { expires_at: 'soon' }]) {
			assert.equal(parseDatabaseRequest(page(over)), null, JSON.stringify(over));
		}
	});

	test('a new database: the settings, what is still missing, who it affects; the note is text', async () => {
		installFetch(() => envelope(page({ reason: '<a href="https://evil.test">x</a>', missing: [{ code: 'storage', msg: 'the organization has no backup storage' }] })));
		const loaded = await requestLoad(event());
		const body = inFull(() => html(loaded));
		const said = text(body);
		assert.match(said, /^Back up shop in “Lab” /);
		assert.match(said, /Approving for Lab Project in “Home Lab” Who it affects Database shop in “Lab”\. Host us1 reads it, and encrypted copies go to the backup storage of “Home Lab”\. You approve as Owner of “Lab”/);
		assert.match(said, /After you approve, backups still wait for this: the organization has no backup storage/);
		assert.match(said, /Connection URL app-secrets\.DATABASE_URL Schemas public Network Host network Schedule Every hour Kept Every copy for 2 days/);
		assert.equal(body.includes('<a href="https://evil.test"'), false);
		assert.doesNotMatch(body, /<button(?=[^>]*id="database-approve")(?=[^>]*\sdisabled(=|\s|>))/, 'no passkey needed');
	});

	test('a change shows what it is now, and Approve waits for the passkey step when copies go sooner', () => {
		const over = { settings: { ...SETTINGS, keep: { hourly_days: 1, daily_days: 7 } }, current: SETTINGS, needs_passkey: true };
		const request = parseDatabaseRequest(page(over));
		assert.ok(request);
		assert.equal(databaseRequestTitle(request), 'Change the backups of shop in “Lab”');
		assert.deepEqual(settingRows(request).filter((row) => row.was).map((row) => [row.key, row.was]), [['keep', 'Every copy for 2 days, then one a day for 31 days']]);
		assert.match(open(over), /<button(?=[^>]*id="database-approve")(?=[^>]*\sdisabled(=|\s|>))/);
	});

	test('a read login is a row only when there is one, now or after', () => {
		const read = { ...SETTINGS, read_url_ref: 'app-secrets.READ_URL' };
		const row = (over: Record<string, unknown>) => settingRows(parseDatabaseRequest(page(over))!).find((item) => item.key === 'read_url');
		assert.equal(row({}), undefined);
		assert.deepEqual([row({ settings: read })?.value, row({ settings: read, current: SETTINGS })?.was], ['app-secrets.READ_URL', 'None']);
		assert.deepEqual([row({ current: read })?.value, row({ current: read })?.was], ['None', 'app-secrets.READ_URL']);
	});

	test('a change of only the host shows both hosts, also when one has no name', () => {
		const moved = { settings: { ...SETTINGS, host_id: OTHER_HOST }, current: SETTINGS, host_name: 'pi4', current_host_name: 'us1' };
		const rows = settingRows(parseDatabaseRequest(page(moved))!);
		assert.deepEqual(rows.filter((row) => row.was != null).map((row) => [row.key, row.value, row.was]), [['host', 'pi4', 'us1']]);
		assert.match(text(open(moved)), /Host that makes the backups pi4 Now: us1/);
		// Both names are hidden: the two hosts still differ.
		assert.match(text(open({ ...moved, host_name: '', current_host_name: '' })), /cannot use \(2{8}\) Now: a host this project cannot use \(/);
	});

	test('approve and decline, and what each says after', async () => {
		const calls = installFetch(() => envelope(page({ state: 'approved' })));
		const approved = await requestActions.approve(event({ form: {} }));
		assert.deepEqual(approved, { approved: true });
		assert.deepEqual(await requestActions.decline(event({ form: {} })), { declined: true });
		assert.deepEqual(calls.map((call) => [call.method, call.url.pathname]), [['POST', `/v1/database-requests/${ID}/approve`], ['POST', `/v1/database-requests/${ID}/decline`]]);
		const after = html({ view: 'approved', request: parseDatabaseRequest(page({ state: 'approved' })) }, approved);
		assert.match(text(after), /Approved\. shop is now backed up on its schedule\. Open Databases in “Lab”/);
		const off = html({ view: 'form', request: parseDatabaseRequest(page({ settings: { ...SETTINGS, schedule: { every: 'off' } } })) }, { approved: true });
		assert.match(text(off), /schedule off, so it is backed up only when someone starts it/);
		assert.match(after, new RegExp(`href="/projects/${PROJECT.id}\\?tab=databases"`));
		assert.equal(/already used|type="submit"|approval-who/.test(after), false);
	});

	test('refusals, and a link that is over', async () => {
		const answer = async (status: number, code: string) => {
			installFetch(() => envelope(null, status, code, 'said by the API'));
			const result = await requestActions.approve(event({ form: {} }));
			assert.ok(isActionFailure(result));
			return result.data as unknown as { message: string; stale: boolean; stepUp: boolean };
		};
		assert.deepEqual(await answer(403, 'step_up_required'), { message: 'said by the API', stale: false, stepUp: true });
		assert.deepEqual(await answer(409, 'conflict'), { message: 'said by the API', stale: true, stepUp: false });
		assert.match((await answer(404, 'not_found')).message, /^This request was not found\./);
		for (const [view, sentence] of [['approved', /already used/], ['declined', /was declined/], ['withdrawn', /took this link back/], ['expired', /expired/], ['missing', /not found/], ['invalid', /not valid/]] as const) {
			const body = html({ view, request: null });
			assert.match(text(body), sentence);
			assert.equal(/type="submit"|approval-who/.test(body), false, view);
		}
		const calls = installFetch(() => assert.fail('a malformed id is never sent'));
		assert.equal((await requestLoad(event({ id: 'bad' }))).view, 'invalid');
		assert.equal(calls.length, 0);
	});

	test('a host the project may no longer see is left out of the line', () => {
		const request = parseDatabaseRequest(page({ host_name: '' }));
		assert.ok(request);
		assert.match(databaseWho(SHELL, request).affects, /^Database shop in “Lab”\. Encrypted copies go/);
	});

	test('compact: where the copies go, what changes and what the rows do not say stay in view', () => {
		const needed = [/Encrypted copies go to the organization's backup storage\./, /It runs on us1 in a container of its own.*Once a week/, /Connection URL app-secrets\.DATABASE_URL Schemas public Network Host network /, /Kept Every copy for 2 days/];
		checkCompact('new', () => open(), needed, [/Host that makes the backups us1/, /Schedule Every hour/, /Expires/, /An owner or admin can do that on the project/]);
		checkCompact('no schedule', () => open({ settings: { ...SETTINGS, schedule: { every: 'off' }, test: 'off' } }), [/The schedule is off, so a backup runs only when someone starts it\./, /Host that makes the backups us1/], [/No backup starts by itself\./]);
		checkCompact('unseen host', () => open({ host_name: '' }), [/Host that makes the backups a host this project cannot use/]);
		checkCompact('a change', () => open({ current: { ...SETTINGS, host_id: OTHER_HOST, schedule: { every: 'daily', at: '03:00' }, test: 'off' }, current_host_name: 'pi4', needs_passkey: true }), [
			/Older copies are deleted sooner, and cannot be recovered\./, /Host that makes the backups us1 Now: pi4/, /Schedule Every hour Now: /, /Restore test .* Now: /
		]);
	});

	test('in both Chinese scripts', async () => {
		await i18n.setLocale('zh-CN');
		assert.match(text(inFull(() => open())), /备份“Lab”中的 shop .*计划 每小时 保留 全部备份保留 2 天.*开启备份 .*拒绝/);
		await i18n.setLocale('zh-TW');
		assert.match(text(inFull(() => open())), /備份「Lab」中的 shop .*排程 每小時 保留 全部備份保留 2 天.*開啟備份 .*拒絕/);
	});
});

describe('the restore page', () => {
	const page = (over: Record<string, unknown> = {}) => ({
		request_id: ID, kind: 'restore', state: 'pending', project_id: PROJECT.id, name: 'shop', restore: { run_id: RUN, services: ['web'], run: null }, created_at: AT, expires_at: '2026-12-26T10:00:00Z', done_at: null,
		project_name: 'Lab', org_name: 'Home Lab', host_name: 'us1', reason: '', target: SETTINGS, backup: run(), from_project_id: PROJECT.id, from_slug: 'lab', from_project: 'Lab', from_database: 'shop',
		service_choices: [
			{ name: 'web', host_name: 'us1', uses: true, suggested: true },
			{ name: 'web', host_name: 'pi4', uses: true, suggested: true },
			{ name: 'cache', host_name: 'us1', uses: false, suggested: false }
		],
		missing: [], needs_passkey: true, ...over
	});
	const event = (input: { id?: string; form?: Record<string, string | string[]>; user?: false } = {}) => {
		const id = input.id ?? ID;
		const user = input.user === false ? null : USER;
		return fakeEvent({ url: `http://console.example/restore/${id}`, session: user ? TOKEN : undefined, user, params: { id }, form: input.form }).event as never;
	};
	const html = (over: Record<string, unknown> = {}, form: unknown = null) => {
		setPageUrl(`http://console.example/restore/${ID}`);
		const request = parseRestoreRequest(page(over));
		assert.ok(request);
		return render(RestorePage as never, { props: { data: { ...SHELL, message: null, view: databaseRequestView(request.state), request }, form } as never }).body;
	};

	test("the assistant's request names the assistant, in every state", () => checkAsked(html));

	test('signed out goes to sign-in and back; a malformed id is never sent', async () => {
		await assert.rejects(async () => restoreLoad(event({ user: false })), (err: unknown) => isRedirect(err) && err.location === `/signin?next=${encodeURIComponent(`/restore/${ID}`)}`);
		installFetch(() => assert.fail('nothing is sent'));
		assert.equal((await restoreLoad(event({ id: 'bad' }))).view, 'invalid');
	});

	test('it fails closed on anything unexpected', () => {
		for (const over of [{ kind: 'setup' }, { state: 'x' }, { target: {} }, { backup: {} }, { restore: null }, { restore: { run: {} } }, { service_choices: [{ name: 'web' }] }, { needs_passkey: false }, { missing: null }, { from_project_id: null }, { from_slug: undefined }]) {
			assert.equal(parseRestoreRequest(page(over)), null, JSON.stringify(over));
		}
		assert.match(text(html({ state: 'withdrawn' })), /Your AI agent took this link back/);
	});

	test('it says what is lost, what stops, and waits for the name and the passkey', () => {
		const body = html({ reason: '<a href="https://evil.test">x</a>' });
		const said = text(body);
		assert.match(said, /^Restore shop in “Lab” This replaces the data in a database with a backup\. Only you can approve it\./);
		assert.match(said, /Who it affects Database shop in “Lab”\. Its data is replaced/);
		assert.match(said, /· \d+ (min|h|d) ago|· just now/);
		assert.match(said, /3 tables, 42 rows Replaces shop · us1 · app-secrets\.DATABASE_URL/);
		assert.match(said, /shop loses everything written to it after this backup was made:/);
		assert.match(said, /web · us1, pi4 · uses the env set with the connection URL cache · us1 Type shop to confirm/);
		assert.deepEqual([...body.matchAll(/<input[^>]*value="([^"]*)"[^>]*name="service"/g)].map((m) => m[1]), ['web']);
		assert.match(body, /<button(?=[^>]*id="restore-approve")(?=[^>]*\sdisabled(=|\s|>))/);
		assert.equal(body.includes('<a href="https://evil.test"'), false);
		assert.equal(/From shop in Lab|Safety copy, /.test(said), false);
	});

	test('a backup of another database says so; an undo names the schemas it removes, only in its own database', () => {
		const other = '0a1b2c3d-0000-4000-8000-00000000000f';
		assert.match(text(html({ from_project_id: other, from_slug: 'other', from_project: 'Other', from_database: 'old' })), /From old in “Other”/);
		assert.match(text(html({ from_project_id: other, from_slug: 'lab-2' })), /From shop in “Lab \(lab-2\)”/);
		const safety = run({ kind: 'restore', other_schemas: ['audit'], other_schema_total: 1 });
		assert.match(text(html({ backup: safety })), /Safety copy, 5 kB .* Also removes these schemas with all their tables, .*: audit/);
		assert.equal(text(html({ backup: safety, from_database: 'old' })).includes('Also removes'), false);
		assert.equal(text(html({ backup: safety, from_project_id: other, from_slug: 'lab-2' })).includes('Also removes'), false);
		assert.match(text(html({ backup: { ...safety, other_schema_total: 12 } })), /that restore: audit and 11 more/);
	});

	test('what is missing keeps Restore away, and Decline stays', () => {
		for (const [over, sentence] of [
			[{ target: null, service_choices: [] }, /shop is no longer in the list/],
			[{ backup: null, from_project_id: null, from_slug: '', from_project: '', from_database: '' }, /no longer stored/],
			[{ missing: [{ code: 'storage', msg: 'the organization has no backup storage' }] }, /cannot start until this is fixed\..* the organization has no backup storage/]
		] as const) {
			const body = html(over);
			assert.match(text(body), sentence);
			assert.equal(body.includes('restore-approve'), false);
			assert.match(text(body), /Decline/);
		}
	});

	test('approve sends the typed name and the ticked services; refusals are passed on', async () => {
		const calls = installFetch(() => envelope(page({ state: 'approved' })));
		assert.deepEqual(await restoreActions.approve(event({ form: { name: ' shop ', service: ['web', 'cache'] } })), { approved: true });
		assert.deepEqual(await restoreActions.decline(event({ form: {} })), { declined: true });
		assert.deepEqual(calls.map((call) => [call.url.pathname, JSON.parse(call.body ?? '')]), [
			[`/v1/database-requests/${ID}/approve`, { name: 'shop', services: ['web', 'cache'] }],
			[`/v1/database-requests/${ID}/decline`, {}]
		]);
		installFetch(() => envelope(null, 403, 'step_up_required', 'said by the API'));
		const refused = await restoreActions.approve(event({ form: { name: 'shop' } }));
		assert.ok(isActionFailure(refused));
		assert.deepEqual({ ...(refused.data as unknown as object) }, { message: 'said by the API', stale: false, stepUp: true });
	});

	test('once approved it shows the restore, also when it is opened again', () => {
		const over = { state: 'approved', restore: { run_id: RUN, services: ['web'], run: run({ kind: 'restore', state: 'running', services: [{ name: 'web', host_name: 'us1', state: 'stopped' }] }) } };
		assert.match(text(html(over, { approved: true })), /Approved\. This page shows how the restore goes, .*Running Stopped until the restore ends: web on us1 Open Databases in “Lab”/);
		const again = html(over);
		assert.equal(/already used|type="submit"/.test(again), false);
		assert.match(text(again), /Running/);
	});

	test('in both Chinese scripts', async () => {
		await i18n.setLocale('zh-CN');
		assert.match(text(html()), /恢复“Lab”中的 shop .*在恢复结束前停止这些服务.*输入 shop 以确认/);
		await i18n.setLocale('zh-TW');
		assert.match(text(html()), /復原「Lab」中的 shop .*在復原結束前停止這些服務.*輸入 shop 以確認/);
	});

	test('compact: the backup, what is replaced or removed and the safety copy stay in view', () => {
		checkCompact('restore', () => html(), [/The data in shop is replaced First Deploybot makes a safety copy/, /can only come back from the safety copy/, /The services you tick stop/, /app-secrets\.DATABASE_URL/], [/Expires/]);
		checkCompact('another source', () => html({ from_database: 'old', from_project: 'Other', from_project_id: RUN, from_slug: 'other' }), [/From old in “Other”/]);
	});
});

describe('the move page', () => {
	const side = (name: string, over: Record<string, unknown> = {}) => ({ database: name, project_id: PROJECT.id, project_name: 'Lab', project_slug: 'lab', host_name: 'us1', settings: SETTINGS, missing: [], ...over });
	const page = (over: Record<string, unknown> = {}, move: Record<string, unknown> = {}) => ({
		request_id: ID, kind: 'move', state: 'pending', project_id: PROJECT.id, name: 'shop-new', move: { mode: 'final', from: 'shop', from_project_id: PROJECT.id, services: [], move: null, ...move }, created_at: AT, expires_at: '2026-12-26T10:00:00Z', done_at: null,
		project_name: 'Lab', org_name: 'Home Lab', reason: '', source: side('shop'), target: side('shop-new', { host_name: 'us2' }), problem: '', reload: false,
		service_choices: [{ name: 'web', host_name: 'us1', uses: true, suggested: false }], needs_passkey: true, ...over
	});
	const state = (over: Record<string, unknown> = {}) => ({ state: 'running', step: 'backup', reason: null, created_at: AT, finished_at: null, backup: run(), restore: null, check: null, ...over });
	const event = (input: { id?: string; form?: Record<string, string | string[]>; user?: false } = {}) => {
		const id = input.id ?? ID;
		const user = input.user === false ? null : USER;
		return fakeEvent({ url: `http://console.example/move/${id}`, session: user ? TOKEN : undefined, user, params: { id }, form: input.form }).event as never;
	};
	const html = (over: Record<string, unknown> = {}, move: Record<string, unknown> = {}, form: unknown = null) => {
		setPageUrl(`http://console.example/move/${ID}`);
		const request = parseMoveRequest(page(over, move));
		assert.ok(request);
		return render(MovePage as never, { props: { data: { ...SHELL, message: null, view: databaseRequestView(request.state), request }, form } as never }).body;
	};

	test("the assistant's request names the assistant, in every state", () => checkAsked((over, form) => html(over, {}, form)));

	test('signed out goes to sign-in; it fails closed on anything unexpected', async () => {
		await assert.rejects(async () => moveLoad(event({ user: false })), (err: unknown) => isRedirect(err) && err.location.startsWith('/signin?next='));
		assert.match(text(html({ state: 'withdrawn' })), /Your AI agent took this link back/);
		for (const over of [{ kind: 'restore' }, { state: 'x' }, { source: {} }, { target: { ...side('X Y') } }, { move: null }, { reload: null }, { problem: null }, { service_choices: null }, { needs_passkey: false }]) {
			assert.equal(parseMoveRequest(page(over)), null, JSON.stringify(over));
		}
		for (const over of [{ mode: 'x' }, { from: 'A B' }, { move: {} }, { move: state({ backup: {} }) }]) assert.equal(parseMoveRequest(page({}, over)), null, JSON.stringify(over));
	});

	test('a final move names both databases, what stops, and waits for the name and the passkey', () => {
		const body = html({ reason: '<a href="https://evil.test">x</a>' });
		const said = text(body);
		assert.match(said, /^Move shop to shop-new This copies the data of one database into another\. Only you can approve it\./);
		assert.match(said, /Who it affects Database shop-new in “Lab” takes the data of shop\./);
		assert.match(said, /From shop · Lab · us1 · app-secrets\.DATABASE_URL To shop-new · Lab · us2 · app-secrets\.DATABASE_URL Schemas public/);
		assert.match(said, /they stay stopped until you deploy them with shop-new\..* shop-new must be empty in these schemas/);
		assert.match(said, /Stop these services Tick every service that writes to shop\..* web · us1 · uses the env set/);
		assert.deepEqual([...body.matchAll(/<input[^>]*value="([^"]*)"[^>]*name="service"/g)].map((m) => m[1]), ['web']);
		assert.match(body, /<button(?=[^>]*id="move-approve")(?=[^>]*\sdisabled(=|\s|>))/);
		assert.equal(body.includes('<a href="https://evil.test"'), false);
	});

	test('a rehearsal offers no services; the slug tells projects of one name apart', () => {
		const said = text(html({ reload: true, service_choices: [], source: side('shop', { project_id: HOST, project_slug: 'lab-2' }) }, { mode: 'rehearsal' }));
		assert.match(said, /^Rehearse the move of shop to shop-new .* Services keep running, .* holds the copy from an earlier rehearsal, .* From shop · Lab \(lab-2\) .* Start the rehearsal/);
		assert.equal(said.includes('Stop these services'), false);
	});

	test('what is missing keeps the button away, and Decline stays', () => {
		for (const [over, sentence] of [
			[{ target: null }, /shop-new is no longer in the list/],
			[{ source: null, problem: 'from must name another database' }, /The old database is no longer in the list/],
			[{ problem: 'the two databases must have the same schemas' }, /must have the same schemas/],
			[{ target: side('shop-new', { missing: [{ code: 'secret_missing', msg: 'no secret' }] }) }, /cannot start until this is fixed\..* shop-new : no secret/]
		] as const) {
			const body = html(over);
			assert.match(text(body), sentence);
			assert.equal(body.includes('move-approve'), false);
			assert.match(text(body), /Decline/);
		}
	});

	test('approve sends the typed name and the ticked services', async () => {
		const calls = installFetch(() => envelope(page({ state: 'approved' })));
		assert.deepEqual(await moveActions.approve(event({ form: { name: 'shop-new', service: ['web'] } })), { approved: true });
		assert.deepEqual([calls[0].url.pathname, JSON.parse(calls[0].body ?? '')], [`/v1/database-requests/${ID}/approve`, { name: 'shop-new', services: ['web'] }]);
	});

	test('once approved it shows each step and how the move ended', () => {
		const shown = (over: Record<string, unknown>, mode = 'final') => text(html({ state: 'approved' }, { mode, move: state(over) }));
		const held = (value: string) => run({ services: [{ name: 'web', host_name: 'us1', state: value }] });
		assert.match(shown({ backup: held('stopped'), restore: run({ id: HOST, kind: 'restore', state: 'running' }) }), /This page shows how the move goes.* Copy shop Good Stopped until the move ends: web on us1 Load it into shop-new Running Started .* Open Databases in “Lab”/);
		const check = run({ id: OTHER_HOST, kind: 'check' });
		assert.match(shown({ state: 'succeeded', finished_at: AT, backup: held('left'), check }), /The data is in shop-new, .* Left stopped after the move: web on us1\. .* Check that nobody wrote to shop Passed .* Ended/);
		assert.match(shown({ state: 'succeeded' }, 'rehearsal'), /The rehearsal worked: shop-new holds a copy/);
		assert.match(shown({ state: 'failed', reason: { code: 'late_write', msg: 'somebody wrote' }, check: { ...check, state: 'failed', reason: { code: 'changed', msg: 'data changed' } } }), /The move failed\. shop was not changed and stays in use\. somebody wrote .* Failed data changed/);
		const failed = shown({ state: 'failed', reason: { code: 'in_use', msg: 'others are connected' }, restore: run({ id: HOST, kind: 'restore', state: 'failed', reason: { code: 'in_use', msg: 'others are connected' } }) });
		assert.equal(failed.match(/others are connected/g)?.length, 1);
		assert.match(text(html({ state: 'approved' }, { from: '', move: null })), /already used/);
	});

	test('in both Chinese scripts', async () => {
		await i18n.setLocale('zh-CN');
		assert.match(text(html()), /将 shop 迁移到 shop-new .*停止这些服务.*输入新数据库的名称 shop-new 以确认/);
		await i18n.setLocale('zh-TW');
		assert.match(text(html()), /將 shop 遷移到 shop-new .*停止這些服務.*輸入新資料庫的名稱 shop-new 以確認/);
	});

	test('compact: both databases, the schemas and how to go back stay in view', () => {
		const sides = [/From shop · .*us1/, /To shop-new · .*us2/, /Schemas public/];
		checkCompact('move', () => html(), [...sides, /shop-new takes the data of shop/, /they stay stopped until you deploy them with shop-new/, /shop keeps its data, so you can go back/], [/Expires/]);
		checkCompact('rehearsal', () => html({}, { mode: 'rehearsal' }), [...sides, /No service stops\./, /shop stays the one in use/], [/Expires/, /The copy stays in shop-new/]);
	});
});

test('the Requests page lists a database request and links to it by its handle', () => {
	const handle = 'ab'.repeat(32);
	const parsed = parseOpenRequests({ items: [{ type: 'database', handle, project_id: PROJECT.id, project_name: 'Lab', subject: 'shop', expires_at: AT, created_at: AT }] });
	assert.equal(parsed?.length, 1);
	assert.equal(openRequestHref(parsed[0]), `/database/h-${handle}`);
	assert.equal(openRequestTypeLabel('database'), 'Back up a database');
	assert.equal(openRequestHref({ type: 'restore', handle }), `/restore/h-${handle}`);
	assert.equal(openRequestTypeLabel('restore'), 'Restore a database');
	assert.equal(openRequestHref({ type: 'move', handle }), `/move/h-${handle}`);
	assert.equal(openRequestTypeLabel('move'), 'Move a database');
});

test('the bell tells a backup problem from a host or project one', () => {
	const item = (href: string) => ({ key: `problem:${RUN}`, kind: 'problem', title: 'x', detail: '', href, state: 'open', at: AT, resolved_at: null, unread: true }) as never;
	assert.equal(problemKindOf(item(`/projects/${PROJECT.id}?tab=databases`)), 'backup_failed');
	assert.equal(problemKindOf(item(`/orgs/${ORG.id}?tab=settings#backup-storage`)), 'backup_storage');
});
