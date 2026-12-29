import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isActionFailure } from '@sveltejs/kit';
import { render } from 'svelte/server';
import CheckTab from '../src/routes/hosts/[id]/CheckTab.svelte';
import { canRemoveCopy, checkDockerMissing, checkItemConnections, checkItemFacts, checkItemKind, checkItemName, checkItemNotes, goneImages, imageChoice, imageResultLines, parseHostCheck, type HostCheck } from '../src/lib/host-check.ts';
import { actions, load } from '../src/lib/host-page.ts';
import { i18n } from '../src/lib/i18n.ts';
import en from '../src/lib/i18n/en.ts';
import zhCN from '../src/lib/i18n/zh-CN.ts';
import zhTW from '../src/lib/i18n/zh-TW.ts';
import { envelope, fakeEvent, installFetch, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// api-v1 v1.87 and v1.88 (docs/spec-host-check.md): the host page's Check tab.

const HOST_ID = '00000000-0000-4000-8000-0000000000d2';
const ORG_ID = '00000000-0000-4000-8000-0000000000a1';
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/&quot;/g, '"').replace(/\s+/g, ' ').trim();

const row = (over: Record<string, unknown>) => ({
	section: 'programs', kind: 'program', name: 'x', ports: [], user: null, state: null, first_seen_at: null, started_at: null,
	cpu_usage: null, memory_rss: null, size: null, notes: [], worth_a_look: false, entry: null, ...over
});

const PAYLOAD = {
	at: '2026-12-24T18:00:00Z',
	sampled_at: '2026-12-24T17:59:30Z',
	items: [
		row({ section: 'outside_catalog', kind: 'container', name: 'shop-console-prev', state: 'stopped', first_seen_at: '2026-11-24T18:00:00Z', notes: ['entry_not_in_catalog'], worth_a_look: true, entry: { project_id: HOST_ID, name: 'console', exists: false } }),
		row({ kind: 'port', name: 'port-2904', ports: [2904], user: 'joe', first_seen_at: '2026-12-22T18:00:00Z', notes: ['new_listener'], worth_a_look: true }),
		row({ section: 'outside_catalog', kind: 'container', name: 'redis' }),
		row({ name: 'postgres', ports: [5432, 5433], user: 'postgres', started_at: '2026-12-22T17:00:00Z', cpu_usage: 0.4, memory_rss: 1_048_576, listens_on: 'all', connections: { measured: true, watched_since: '2026-12-01', days_watched: 23, last_seen_on: '2026-12-24', from: ['private'] } }),
		row({ section: 'docker', kind: 'image', name: 'nginx:alpine', size: 63_000_000 }),
		row({ section: 'docker', kind: 'container', name: 'shop-api-prev', state: 'stopped', size: 0, notes: ['kept_for_rollback', 'a_later_note'], entry: { project_id: HOST_ID, name: 'api', exists: true } })
	],
	docker: { images_unused: 19, reclaimable: 361_000_000, containers_stopped: 1 }
};
const REPORT = parseHostCheck(PAYLOAD) as HostCheck;

afterEach(() => i18n.setLocale('en'));

describe('the check payload', () => {
	test('is read field by field; unknown rows and fields are dropped', () => {
		const got = parseHostCheck({ ...PAYLOAD, items: [{ ...PAYLOAD.items[1], ports: [2904, 'x', 70_000], secret: 1 }, { section: 'later', kind: 'image', name: 'x' }, null] });
		assert.equal(got?.items.length, 1);
		assert.deepEqual(got?.items[0].ports, [2904]);
		assert.equal('secret' in (got?.items[0] ?? {}), false);
		assert.deepEqual(parseHostCheck({ ...PAYLOAD, docker: { error: 'timeout' } })?.docker, { error: 'timeout' });
	});

	test('without a time, items or Docker part it is not usable', () => {
		for (const bad of [null, {}, { ...PAYLOAD, at: 'never' }, { ...PAYLOAD, items: null }, { ...PAYLOAD, docker: null }, { ...PAYLOAD, docker: { images_unused: 1 } }]) assert.equal(parseHostCheck(bad), null);
	});
});

test('a row says what is known, and says so when it is not', () => {
	const [leftover, port, redis, postgres, image, prev] = REPORT.items;
	assert.deepEqual([checkItemName(port), checkItemKind(port)], ['port 2904 · joe', 'Program not named']);
	assert.equal(checkItemName({ ...port, name: 'Backup listener' }), 'Backup listener');
	assert.equal(checkItemKind(postgres), 'Program · ports 5432, 5433 · postgres');
	assert.equal(checkItemFacts(leftover, REPORT.at), 'Stopped · First seen 30 d ago');
	assert.equal(checkItemFacts(port, REPORT.at), 'Age and resources not known · First seen 2 d ago');
	assert.equal(checkItemFacts(redis, REPORT.at), 'State not known');
	assert.equal(checkItemFacts(postgres, REPORT.at), 'Running for 2d 1h · CPU 0.4%, memory 1 MB');
	assert.equal(checkItemFacts(image, REPORT.at), '63 MB');
	assert.equal(checkItemNotes(leftover)[0].text, 'Deploybot created this container as a previous copy for the entry "console", which is not in the catalog.');
	assert.equal(checkItemNotes({ ...leftover, name: 'shop-console' })[0].text, 'Deploybot created this container for the entry "console", which is not in the catalog.');
	assert.equal(checkItemNotes({ ...leftover, name: 'shop-web-prev', entry: 'web-prev' })[0].text, 'Deploybot created this container for the entry "web-prev", which is not in the catalog.');
	assert.deepEqual(checkItemNotes(prev), [{ label: 'Kept for rollback', text: 'The previous copy of "api".', look: false }]);
	assert.match(checkDockerMissing('agent_too_old'), /bot-agent is too old/);
	assert.match(checkDockerMissing('bad_gateway'), /could not be read/);
});

// api-v1 v1.88, spec 5.3: the line by rule.
describe('the connections of a row', () => {
	const said = (connections: unknown, over: Record<string, unknown> = {}) => {
		const item = parseHostCheck({ ...PAYLOAD, items: [row({ ports: [5432], connections, ...over })] })!.items[0];
		return checkItemConnections(item, REPORT.at);
	};
	const seen = (over: Record<string, unknown>) => ({ measured: true, watched_since: '2026-12-08', days_watched: 16, from: [], ...over });

	test('too early, none seen, seen, and not measured', () => {
		assert.equal(said(null), null);
		assert.equal(said(undefined), null);
		assert.equal(said(seen({ watched_since: '2026-12-14', days_watched: 13, from: ['public'] })), 'Watching since 14 Dec. Too early to say.');
		assert.equal(said(seen({})), 'No connection seen in 16 days of watching (since 8 Dec). A hint, not proof.');
		// Watched longer than the 30 days that count: the date is theirs.
		assert.equal(said(seen({ watched_since: '2026-10-25', days_watched: 30, last_seen_on: '2026-11-13' })), 'No connection seen in 30 days of watching (since 24 Nov). A hint, not proof.');
		assert.equal(said(seen({ from: ['local'], last_seen_on: '2026-12-20' })), 'Connections seen from this host · last on 20 Dec');
		assert.equal(said(seen({ from: ['public', 'local', 'mars', 'private'], last_seen_on: '2026-12-23' })), 'Connections seen from the internet · also from a private network and this host · last on 23 Dec');
		assert.equal(said({ measured: false, reason: 'container_network' }), 'Connections not measured (container network)');
		assert.equal(said({ measured: false, reason: 'agent_too_old' }), 'Connections not measured: upgrade bot-agent');
		for (const other of [{ measured: false, reason: 'not_reported' }, {}, { measured: true }, seen({ watched_since: '8 Dec' })]) assert.equal(said(other), 'Connections not measured');
	});

	test('the two marks and a port on loopback', () => {
		const item = parseHostCheck({ ...PAYLOAD, items: [row({ ports: [5432], listens_on: 'loopback', notes: ['no_connection_seen', 'public_listener_outside_catalog'] })] })!.items[0];
		assert.equal(checkItemKind(item), 'Program · port 5432 · listens on this host only');
		assert.equal(checkItemKind({ ...item, kind: 'port' }), 'Program not named · listens on this host only');
		assert.equal(checkItemKind({ ...item, listens_on: 'all' }), 'Program · port 5432');
		assert.deepEqual(checkItemNotes(item), [
			{ label: 'No connection seen', text: 'One look a minute misses short calls. A program called briefly a few times a day can read none seen.', look: true },
			{ label: 'From the internet', text: 'Reached from the internet, and not from the catalog.', look: true }
		]);
	});
});

// api-v1 v1.89, spec section 6.
const A = `sha256:${'a'.repeat(64)}`;
const B = `sha256:${'b'.repeat(64)}`;
const image = (over: Record<string, unknown>, id: string, pullable: boolean, refs: string[]) =>
	row({ section: 'docker', kind: 'image', name: refs[0] ?? id.slice(7, 19), size: 63_000_000, image: { id, refs, created: '2026-11-24T18:00:00Z', pullable }, ...over });
const WITH_IMAGES = {
	...PAYLOAD,
	items: [...PAYLOAD.items.filter((item) => item.kind !== 'image'), image({}, A, true, ['nginx:alpine', 'nginx:1']), image({ size: null }, B, false, [])],
	image_cleanup: { state: 'on', more: false, error: null }
};

describe('images to delete', () => {
	const report = parseHostCheck(WITH_IMAGES) as HostCheck;
	const [pulled, local] = report.items.filter((item) => item.kind === 'image');

	test('an image is read with its full id, or it cannot be chosen', () => {
		assert.deepEqual(report.cleanup, { state: 'on', listed: true, more: false });
		assert.equal(pulled.image?.id, A);
		for (const bad of [null, { id: 'nginx:1' }, { id: `${A}/../x` }, { refs: [] }]) assert.equal(parseHostCheck({ ...PAYLOAD, items: [image({ image: bad }, A, true, [])] })?.items[0].image, null);
		// No word that it came from a registry counts as doubt.
		assert.equal(parseHostCheck({ ...PAYLOAD, items: [image({ image: { id: A, refs: [], pullable: 'yes' } }, A, true, [])] })?.items[0].image?.pullable, false);
		for (const old of [undefined, null, {}, { state: 'maybe' }]) assert.equal(parseHostCheck({ ...PAYLOAD, image_cleanup: old })?.cleanup.state, 'agent_too_old');
		assert.equal(parseHostCheck({ ...PAYLOAD, image_cleanup: { state: 'on', error: 'timeout' } })?.cleanup.listed, false);
	});

	test('the row names the other names and its age; the choice sets apart what may be final', () => {
		assert.equal(checkItemKind(pulled), 'Image · also named nginx:1');
		assert.equal(checkItemFacts(pulled, report.at), '63 MB · Created 30 d ago');
		const choice = imageChoice([pulled, local]);
		assert.deepEqual([choice.size, choice.pulled, choice.doubtful], ['63 MB', [pulled], [local]]);
	});

	test('the result names each image that stayed', () => {
		const results = ['removed', 'refused', 'in_use', 'missing', 'failed', 'later'].map((result, index) => ({ id: index === 1 ? A : `sha256:${String(index).repeat(64)}`, result }));
		assert.deepEqual(imageResultLines(results, report.items), [
			'1 image deleted.',
			'nginx:alpine: Docker did not delete it. Docker keeps an image that has several names.',
			'222222222222: a container uses it now, so it stays.',
			'333333333333: it was already gone.',
			'444444444444: it could not be deleted.',
			'555555555555: it could not be deleted.'
		]);
		assert.deepEqual(goneImages(results), [results[0].id, results[3].id]);
	});
});

test('Remove is offered only for a stopped previous copy that a deleted entry left alone', () => {
	const [leftover] = REPORT.items;
	assert.equal(canRemoveCopy(leftover, REPORT.items), true);
	for (const over of [{ state: 'running' as const }, { state: null }, { name: 'shop-console' }, { notes: ['kept_for_rollback'] }, { entry: null }, { project: null }, { entry: 'console-prev', name: 'shop-console-prev' }]) {
		const item = { ...leftover, ...over };
		assert.equal(canRemoveCopy(item, [item]), false, JSON.stringify(over));
	}
	// The route would take the entry's other container too.
	assert.equal(canRemoveCopy(leftover, [leftover, { ...leftover, name: 'shop-console', state: 'running' }]), false);
	assert.deepEqual(checkItemNotes({ ...leftover, notes: ['not_created_by_deploybot'] }), [{ label: '', text: 'Deploybot did not create this container and will not remove it.', look: false }]);
});

describe('the Check tab', () => {
	const show = (props: Record<string, unknown>) => {
		setPageUrl(`http://console.example/hosts/${HOST_ID}?tab=check`);
		return render(CheckTab, { props: { online: true, hostName: 'us1', ...props } as never }).body;
	};

	test('before the first check: the paragraph and the button only', () => {
		const html = show({});
		assert.match(html, /action="\?tab=check&amp;\/check"/);
		assert.match(text(html), /The check itself changes nothing\. Only what you choose and confirm afterwards is deleted\. Check this host$/);
	});

	test('a report: the time and counts, the note, and the sections in order below the button', () => {
		const said = text(show({ report: REPORT }));
		const order = ['Check this host', '6 found, 2 worth a look', 'This is not a security scan.', 'Worth a look · 2', 'Containers outside the catalog · 2', 'Programs Deploybot did not deploy · 2', 'Docker leftovers', '19 images no container uses, 361 MB could be freed · 1 stopped container'];
		// Each from the one before it: the list of the sections names them first.
		let at = 0;
		for (const part of order) {
			at = said.indexOf(part, at);
			assert.notEqual(at, -1, `${part} in ${said}`);
		}
		assert.match(said, /CPU 0\.4%, memory 1 MB Connections seen from a private network · last on 24 Dec/);
		assert.equal(said.split('shop-console-prev').length - 1, 2, 'a marked row is repeated under Worth a look');
	});

	test('images can be ticked only where the host allows it', () => {
		const shown = (cleanup: unknown) => show({ report: parseHostCheck({ ...WITH_IMAGES, image_cleanup: cleanup }) });
		const on = shown({ state: 'on', more: false, error: null });
		assert.match(on, /role="checkbox"/);
		assert.match(text(on), /Delete selected/);
		assert.match(text(on), /Docker does not show that it came from a registry/);
		for (const [cleanup, said] of [
			[{ state: 'off', more: true, error: null }, /Only the 200 largest are listed\. To delete images from here, the host's root first adds image_cleanup = true/],
			[{ state: 'agent_too_old', more: false, error: null }, /upgrade bot-agent on this host/],
			[{ state: 'on', more: false, error: 'timeout' }, /The full list did not arrive/]
		] as const) {
			const html = shown(cleanup);
			assert.doesNotMatch(html, /role="checkbox"/);
			assert.doesNotMatch(text(html), /Delete selected/);
			assert.match(text(html), said);
		}
	});

	test('a leftover copy has Remove; the result and a failure are said on the page', () => {
		assert.match(show({ report: REPORT }), /aria-label="Remove shop-console-prev"/);
		const said = text(show({ report: parseHostCheck(WITH_IMAGES), imageResults: [{ id: A, result: 'removed' }, { id: B, result: 'in_use' }] }));
		assert.match(said, /1 image deleted\. bbbbbbbbbbbb: a container uses it now, so it stays\./);
		assert.match(show({ report: REPORT, cleanupMessage: 'A deploy is running on this host; try again when it has finished.' }), /role="alert"[\s\S]*A deploy is running/);
	});

	test('Docker\'s part missing says why, and the programs are still listed', () => {
		const said = text(show({ report: { ...REPORT, docker: { error: 'docker_usage_disabled' }, items: REPORT.items.filter((item) => item.section !== 'docker') } }));
		assert.match(said, /Docker's part is missing: reading Docker needs images or edge turned on/);
		assert.match(said, /postgres/);
	});

	test('an offline host: the button is off and the reason is on the page; a failure is a Notice', () => {
		const html = show({ online: false });
		assert.match(html, /<button[^>]*disabled/);
		assert.match(text(html), /This host is not online\. The check needs it online\./);
		assert.match(show({ message: 'A check is already running on this host; try again shortly.' }), /role="alert"[\s\S]*already running/);
	});

	test('it speaks both Chinese languages', async () => {
		for (const [locale, word] of [['zh-CN', '上一个副本，而该条目不在目录中'], ['zh-TW', '上一個副本，而該項目不在目錄中']] as const) {
			await i18n.setLocale(locale);
			const said = text(show({ report: REPORT }));
			assert.ok(said.includes(word), said);
			assert.doesNotMatch(said, /\{\w+\}|worth a look/i);
		}
	});
});

// Spec 4.3 and acceptance 5.
test('no text of the check judges what it found, in any language', () => {
	for (const [locale, catalog] of Object.entries({ en, 'zh-CN': zhCN, 'zh-TW': zhTW })) {
		const texts = Object.entries(catalog).filter(([key]) => key.startsWith('hcheck_') || key === 'refused_host_check');
		assert.ok(texts.length > 50, locale);
		for (const [key, value] of texts) assert.doesNotMatch(value, /unused|suspicious|safe to delete|threat|未使用|未被使用|闲置|閒置|可疑|威胁|威脅|安全删除|安全刪除/i, `${locale} ${key}`);
	}
});

describe('load and action', { concurrency: false }, () => {
	const originalFetch = globalThis.fetch;
	after(() => {
		globalThis.fetch = originalFetch;
	});
	const org = (role: string) => [{ id: ORG_ID, name: 'Home Lab', slug: 'home-lab', role, created_at: '2026-12-01T00:00:00Z' }];
	const host = { id: HOST_ID, name: 'pi4', org_id: ORG_ID, os: 'linux', arch: 'arm64', agent_version: '0.2.24', node_type: 'pi', access_level: null, access: null, always_on: true, enrolled_at: '2026-10-15T00:00:00Z', last_seen_at: null, revoked_at: null, status: 'online' };
	const post = () => fakeEvent({ url: `http://console.example/hosts/${HOST_ID}?/check`, method: 'POST', session: TOKEN, user: USER, form: {}, params: { id: HOST_ID } }).event as never;

	test('org admins get the tab with no read of the check; a member gets Overview', async () => {
		for (const [role, want] of [['admin', 'check'], ['member', 'overview']] as const) {
			const calls = installFetch((call) => (call.url.pathname === `/v1/hosts/${HOST_ID}` ? envelope(host) : envelope({ items: [] })));
			const event = fakeEvent({ url: `http://console.example/hosts/${HOST_ID}?tab=check`, session: TOKEN, user: USER, params: { id: HOST_ID }, orgs: org(role) } as never).event as never;
			const data = (await load(event)) as { tab: string; host: { name: string } | null };
			assert.equal(data.host?.name, 'pi4');
			assert.equal(data.tab, want);
			assert.ok(calls.every((call) => !call.url.pathname.endsWith('/check')));
		}
	});

	test('the button posts the check and returns the report', async () => {
		const calls = installFetch(() => envelope(PAYLOAD));
		const got = (await actions.check(post())) as { hostCheck: HostCheck };
		assert.deepEqual([calls.length, calls[0].method, calls[0].url.pathname], [1, 'POST', `/v1/hosts/${HOST_ID}/check`]);
		assert.equal(got.hostCheck.items.length, 6);
	});

	test('deleting posts exactly the ticked ids; removing a copy posts to its entry\'s route', async () => {
		const posted = (action: string, form: Record<string, string>) => fakeEvent({ url: `http://console.example/hosts/${HOST_ID}?/${action}`, method: 'POST', session: TOKEN, user: USER, form, params: { id: HOST_ID } }).event as never;
		let calls = installFetch(() => envelope({ results: [{ id: A, result: 'removed' }, { id: B, result: 'refused' }] }));
		const got = (await actions.cleanImages(posted('cleanImages', { ids: `${A} ${B}` }))) as { imageResults: unknown[] };
		assert.deepEqual([calls.length, calls[0].method, calls[0].url.pathname, JSON.parse(calls[0].body ?? '')], [1, 'POST', `/v1/hosts/${HOST_ID}/cleanup/images`, { ids: [A, B] }]);
		assert.equal(got.imageResults.length, 2);
		installFetch(() => envelope(null, 409, 'cleanup_disabled', 'Deleting images needs image_cleanup'));
		const refused = await actions.cleanImages(posted('cleanImages', { ids: A }));
		assert.ok(isActionFailure(refused));
		assert.equal((refused.data as unknown as { hostCleanupMessage: string }).hostCleanupMessage, 'Deleting images needs image_cleanup');

		calls = installFetch(() => envelope({ containers_removed: [] }));
		const removed = await actions.removeCopy(posted('removeCopy', { project_id: ORG_ID, entry: 'console', container: 'shop-console-prev', idempotency_key: 'k1' }));
		assert.deepEqual([calls[0].url.pathname, JSON.parse(calls[0].body ?? '')], [`/v1/projects/${ORG_ID}/hosts/${HOST_ID}/services/console/remove`, { idempotency_key: 'k1' }]);
		assert.deepEqual(removed, { copyRemoved: 'shop-console-prev' });
	});

	test('a refusal keeps its status and message; host_offline reads as offline; an unusable answer is 502', async () => {
		for (const [answer, status, want] of [
			[() => envelope(null, 409, 'busy', 'A check is already running on this host; try again shortly.'), 409, /already running/],
			[() => envelope(null, 503, 'host_offline', 'host unavailable'), 503, /not online/],
			[() => envelope({ items: [] }), 502, /unexpected response/]
		] as const) {
			installFetch(answer);
			const got = await actions.check(post());
			assert.ok(isActionFailure(got));
			assert.equal(got.status, status);
			assert.match((got.data as unknown as { hostCheckMessage: string }).hostCheckMessage, want);
		}
	});
});
