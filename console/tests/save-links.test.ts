// The pages a link of an AI agent opens to save one change (docs/spec-save-pages.md).
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { afterEach, describe, test } from 'node:test';
import { SAVE_TARGETS_MAX } from '@more-than-code/product-kit-web/approval';
import { render } from 'svelte/server';
import type { Project } from '../src/lib/api-types.ts';
import { isBareRoute } from '../src/lib/bare-route.ts';
import { logLimitFromUrl } from '../src/lib/log-limit.ts';
import { i18n } from '../src/lib/i18n.ts';
import { alertsChanges, alertsSettings, alertsTarget, parseAlertsLink, saveAlertsLink, type AlertsPlace } from '../src/lib/save-alerts.ts';
import { loadAlertsLink, loadLogLimitLink } from '../src/lib/save-link-page.ts';
import { logLimitChanges, logLimitSettings, logLimitTarget, parseLogLimitLink, saveLogLimit, type LogLimitLink, type LogLimitPlace, type SavedLimit } from '../src/lib/save-log-limit.ts';
import AlertsSavePage from '../src/routes/save/alerts/+page.svelte';
import LogSavePage from '../src/routes/save/log-limit/+page.svelte';
import { checkCompact, envelope, fakeEvent, inFull, installFetch, ORG, PROJECT, SHELL, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const savedFetch = globalThis.fetch;
afterEach(async () => {
	globalThis.fetch = savedFetch;
	await i18n.setLocale('en');
});

const OTHER = '00000000-0000-4000-8000-000000000011';
const STRANGE = '00000000-0000-4000-8000-000000000012';
const HOST = '00000000-0000-4000-8000-0000000000e1';
const ZONE = 'Pacific/Auckland';
const LIMIT = { days: 30, hour: 5, tz: ZONE };
const SETTINGS = { alerts_enabled: true, mem_min_available_percent: null, disk_max_used_percent: 95, cpu_max_busy_percent: null };
const projects: Project[] = [PROJECT, { ...PROJECT, id: OTHER, name: 'Shop', role: 'viewer' }];
const limitAnswer = (limit: object | null) => envelope({ log_limit: limit, deploy_days: 30, next_check: null, hosts: [] });
const words = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^">])+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();

const link = (over: Partial<LogLimitLink> = {}): LogLimitLink => ({ days: 30, hour: null, projects: [PROJECT.id], ...over });
const place = (saved: SavedLimit, over: Partial<LogLimitPlace> = {}): LogLimitPlace => ({ id: PROJECT.id, name: 'Lab', protected: false, may: 'save', saved, ...over });

describe('the link of a log limit', () => {
	const read = (query: string) => parseLogLimitLink(new URLSearchParams(query));

	test('one or several projects, a number of days or none, an hour only when it is given', () => {
		assert.deepEqual(read(`days=30&hour=3&project=${PROJECT.id}&project=${OTHER}`), { days: 30, hour: 3, projects: [PROJECT.id, OTHER] });
		assert.deepEqual(read(`days=off&project=${PROJECT.id}`), { days: null, hour: null, projects: [PROJECT.id] });
		assert.deepEqual(read(`days=30&project=${HOST}&project=${HOST.toUpperCase()}`), { days: 30, hour: null, projects: [HOST] }, 'named twice counts once');
	});

	test('one odd value makes the whole link invalid', () => {
		const project = `project=${PROJECT.id}`;
		for (const bad of ['', project, 'days=30', `days=6&${project}`, `days=366&${project}`, `days=30&days=40&${project}`, `days=30&hour=24&${project}`, `days=30&hour=3&hour=4&${project}`, `days=off&hour=3&${project}`, `days=30&${project}&project=x`]) {
			assert.equal(read(bad), null, bad);
		}
		const ids = Array.from({ length: 17 }, (_, n) => `project=00000000-0000-4000-8000-0000000001${String(n).padStart(2, '0')}`);
		assert.equal(read(`days=30&${ids.join('&')}`), 'many');
		assert.notEqual(read(`days=30&${ids.slice(1).join('&')}`), 'many');
	});
});

test('the link of a host’s alerts: only the values it names, each in its range', () => {
	const read = (query: string) => parseAlertsLink(new URLSearchParams(query));
	assert.deepEqual(read(`host=${HOST}&enabled=off&mem=10&disk=95&cpu=default`), { host: HOST, values: { alerts_enabled: false, mem_min_available_percent: 10, disk_max_used_percent: 95, cpu_max_busy_percent: null } });
	assert.deepEqual(read(`host=${HOST}&disk=80`), { host: HOST, values: { disk_max_used_percent: 80 } });
	for (const bad of [`host=${HOST}`, 'disk=80', 'host=x&disk=80', `host=${HOST}&host=${HOST}&disk=80`, `host=${HOST}&disk=100`, `host=${HOST}&mem=4`, `host=${HOST}&cpu=`, `host=${HOST}&enabled=yes`, `host=${HOST}&disk=80&disk=90`]) assert.equal(read(bad), null, bad);
});

describe('opening a page only reads', () => {
	const event = (path: string) => fakeEvent({ url: `http://console.example${path}`, session: TOKEN, user: USER, projects, orgs: [ORG] }).event;

	test('the limit of each project the person may change, and nothing of the others', async () => {
		const calls = installFetch(() => limitAnswer(LIMIT));
		const data = await loadLogLimitLink(event(`/save/log-limit?days=30&project=${PROJECT.id}&project=${OTHER}&project=${STRANGE}`));
		assert.ok(data.view === 'open');
		assert.deepEqual(data.places.map(({ name, may, saved }) => [name, may, saved]), [['Lab', 'save', LIMIT], ['Shop', 'role', undefined], [null, 'missing', undefined]]);
		assert.deepEqual(calls.map(({ method, url }) => `${method} ${url.pathname}`), [`GET /v1/projects/${PROJECT.id}/log-limit`]);
	});

	test('an invalid link or an unknown project asks the API nothing', async () => {
		const calls = installFetch(() => limitAnswer(LIMIT));
		assert.equal((await loadLogLimitLink(event('/save/log-limit?days=1'))).view, 'invalid');
		assert.equal((await loadLogLimitLink(event(`/save/log-limit?days=30&project=${STRANGE}`))).view, 'missing');
		assert.equal((await loadAlertsLink(event('/save/alerts?disk=80'))).view, 'invalid');
		assert.equal(calls.length, 0);
	});

	test('a limit that could not be read is not taken for none', async () => {
		installFetch(() => envelope(null, 500, 'error', 'broken'));
		const data = await loadLogLimitLink(event(`/save/log-limit?days=off&project=${PROJECT.id}`));
		assert.ok(data.view === 'open');
		assert.equal(data.places[0].saved, undefined);
		assert.equal(logLimitTarget(data.link, data.places[0], ZONE).state, 'ready');
	});

	test('a host’s settings, for an owner or admin of its organization', async () => {
		const host = { id: HOST, org_id: ORG.id, name: 'pi1', node_type: 'server', os: 'linux', arch: 'arm64', enrolled_at: '2026-10-13T00:00:00Z', always_on: true, status: 'online', agent_version: null, last_seen_at: null, revoked_at: null };
		const calls = installFetch(({ url }) => envelope(url.pathname.endsWith('/alert-settings') ? SETTINGS : host));
		const query = `/save/alerts?host=${HOST}&disk=80`;
		const data = await loadAlertsLink(event(query));
		assert.ok(data.view === 'open');
		assert.deepEqual([data.place, data.org], [{ id: HOST, name: 'pi1', may: 'save', saved: SETTINGS }, { id: ORG.id, name: ORG.name }]);
		assert.ok(calls.every(({ method }) => method === 'GET'));
		const member = await loadAlertsLink(fakeEvent({ url: `http://console.example${query}`, session: TOKEN, user: USER, projects, orgs: [{ ...ORG, role: 'member' }] }).event);
		assert.ok(member.view === 'open');
		assert.deepEqual([member.place.may, member.place.saved], ['role', undefined]);
	});

	test('a host that is not there', async () => {
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		assert.equal((await loadAlertsLink(event(`/save/alerts?host=${HOST}&disk=80`))).view, 'missing');
	});
});

describe('what changes', () => {
	const rows = (...args: Parameters<typeof logLimitChanges>) => logLimitChanges(...args).map(({ key, now, next }) => [key, now, next]);

	test('one project: only the values that differ, beside what is set now', () => {
		assert.deepEqual(rows(link({ days: 60 }), [place(LIMIT)], ZONE).map(([key]) => key), ['days']);
		assert.deepEqual(rows(link({ hour: 4 }), [place(LIMIT)], ZONE).map(([key]) => key), ['hour']);
		assert.deepEqual(rows(link(), [place(null)], ZONE)[0], ['days', 'No limit', 'Deleted after 30 days']);
		assert.deepEqual(rows(link(), [place(undefined)], ZONE).map(([, now]) => now), [null, null], 'could not be read');
		assert.deepEqual(rows(link({ days: null }), [place(LIMIT)], ZONE), [['days', 'Deleted after 30 days', 'No limit']]);
	});

	test('the hour a project already has keeps its time zone', () => {
		assert.equal(logLimitTarget(link({ hour: 5 }), place(LIMIT), 'Europe/Paris').state, 'same');
		assert.equal(logLimitTarget(link(), place(LIMIT), 'Europe/Paris').state, 'same');
		assert.equal(logLimitTarget(link({ hour: 4 }), place(LIMIT), 'Europe/Paris').state, 'ready');
	});

	test('the link to Settings holds the same change', () => {
		const url = new URL(logLimitSettings(link({ hour: 4 }), place(LIMIT)), 'http://console.example');
		assert.deepEqual(logLimitFromUrl(url.searchParams, LIMIT), { draft: { on: true, days: '30', hour: '4' }, bad: false });
		assert.match(logLimitSettings(link({ days: null }), place(LIMIT)), /log\.days=off#log-limit$/);
		assert.equal(alertsSettings({ host: HOST, values: { alerts_enabled: false, cpu_max_busy_percent: null } }), `/hosts/${HOST}?alerts.enabled=off&alerts.cpu=default#alerts`);
	});

	test('alerts: a value that is set already is left out, unless all are', () => {
		const at: AlertsPlace = { id: HOST, name: 'pi1', may: 'save', saved: SETTINGS };
		const keys = (values: object) => alertsChanges({ host: HOST, values }, at).map(({ key }) => key);
		assert.deepEqual(keys({ alerts_enabled: true, disk_max_used_percent: 80 }), ['disk']);
		assert.deepEqual(keys({ disk_max_used_percent: 95 }), ['disk']);
		assert.equal(alertsTarget({ host: HOST, values: { disk_max_used_percent: 95 } }, at).state, 'same');
		assert.equal(alertsTarget({ host: HOST, values: { disk_max_used_percent: 80 } }, { ...at, may: 'role' }).state, 'refused');
	});
});

describe('saving', () => {
	const sent = (calls: ReturnType<typeof installFetch>) => calls.filter(({ method }) => method === 'PUT').map(({ body }) => JSON.parse(body ?? ''));

	test('a log limit: reads once more, then saves', async () => {
		const calls = installFetch((call) => (call.method === 'GET' ? limitAnswer(LIMIT) : envelope(null)));
		assert.deepEqual(await saveLogLimit(fetch, link({ days: 60 }), place(LIMIT), 'Europe/Paris'), { state: 'saved' });
		assert.deepEqual(sent(calls), [{ days: 60, hour: 5, tz: ZONE }]);
		assert.deepEqual(await saveLogLimit(fetch, link({ days: null }), place(LIMIT), ZONE), { state: 'saved' });
		assert.deepEqual(sent(calls)[1], { days: null });
	});

	test('several projects: the page shows the hour and time zone each one is saved with', async () => {
		const UTC = { days: 60, hour: 3, tz: 'UTC' };
		const PARIS = { days: 60, hour: 3, tz: 'Europe/Paris' };
		const a = (saved: SavedLimit) => place(saved, { name: 'A' });
		const b = (saved: SavedLimit) => place(saved, { id: OTHER, name: 'B' });
		const cases: Array<[LogLimitPlace[], string]> = [
			[[a(UTC), b(null)], 'At 03:00 (Pacific/Auckland). These keep their own time zone: “A” (UTC)'],
			[[a(UTC), b({ ...UTC, hour: 9 })], 'At 03:00 (Pacific/Auckland). These keep their own time zone: “A” (UTC)'],
			[[a(UTC), b(UTC)], 'At 03:00 (UTC)'],
			[[a(UTC), b(PARIS)], 'At 03:00 (UTC). These keep their own time zone: “B” (Europe/Paris)'],
			[[a({ ...UTC, days: 30 }), b(null)], 'At 03:00 (Pacific/Auckland). These keep their own time zone: “A” (UTC)'],
			[[a(UTC), b(undefined), place(undefined, { id: STRANGE, name: null, may: 'missing' })], 'At 03:00 (Pacific/Auckland). These keep their own time zone: “A” (UTC)']
		];
		const wanted = link({ hour: 3, projects: [PROJECT.id, OTHER] });
		for (const [places, shown] of cases) {
			const next = logLimitChanges(wanted, places, ZONE).find(({ key }) => key === 'hour')?.next ?? '';
			assert.equal(next, shown);
			const [shared, own = ''] = next.split('. ');
			for (const item of places.filter(({ may, saved }) => may === 'save' && saved !== undefined)) {
				const calls = installFetch((call) => (call.method === 'GET' ? limitAnswer(item.saved ?? null) : envelope(null)));
				await saveLogLimit(fetch, wanted, item, ZONE);
				const stored = sent(calls)[0] ?? item.saved;
				const said = own.match(new RegExp(`“${item.name}” \\(([^)]+)\\)`))?.[1] ?? shared.match(/\(([^)]+)\)/)?.[1];
				assert.deepEqual([stored.hour, stored.tz], [3, said], `${item.name}: ${next}`);
			}
		}
	});

	test('nothing is saved over a value the person did not see, or when it is so already', async () => {
		const calls = installFetch(() => limitAnswer(LIMIT));
		for (const seen of [null, undefined, { ...LIMIT, days: 90 }]) assert.deepEqual(await saveLogLimit(fetch, link({ days: 60 }), place(seen), ZONE), { state: 'changed', saved: LIMIT });
		assert.deepEqual(await saveLogLimit(fetch, link(), place(null), ZONE), { state: 'same', saved: LIMIT });
		assert.deepEqual(sent(calls), []);
	});

	test('a refusal says why', async () => {
		installFetch((call) => (call.method === 'GET' ? limitAnswer(null) : envelope(null, 403, 'forbidden', 'not allowed')));
		const failed = await saveLogLimit(fetch, link(), place(null), ZONE);
		assert.equal(failed.state, 'failed');
		assert.ok(failed.reason);
		installFetch(() => envelope({ odd: true }));
		assert.equal((await saveLogLimit(fetch, link(), place(null), ZONE)).state, 'failed', 'an answer it can’t read');
	});

	test('alerts: every value the link does not name stays', async () => {
		const at: AlertsPlace = { id: HOST, name: 'pi1', may: 'save', saved: SETTINGS };
		const calls = installFetch((call) => envelope(call.method === 'GET' ? SETTINGS : null));
		assert.deepEqual(await saveAlertsLink(fetch, { host: HOST, values: { cpu_max_busy_percent: 80 } }, at), { state: 'saved' });
		assert.deepEqual(sent(calls), [{ ...SETTINGS, cpu_max_busy_percent: 80 }]);
		assert.equal((await saveAlertsLink(fetch, { host: HOST, values: { disk_max_used_percent: 95 } }, at)).state, 'same');
		assert.equal((await saveAlertsLink(fetch, { host: HOST, values: { cpu_max_busy_percent: 80 } }, { ...at, saved: { ...SETTINGS, disk_max_used_percent: 70 } })).state, 'changed');
		assert.equal(sent(calls).length, 1);
	});
});

describe('the pages', () => {
	const draw = (page: unknown, data: object) => () => {
		setPageUrl('http://console.example/save/x');
		return render(page as never, { props: { data: { ...SHELL, ...data } } as never }).body;
	};
	const logs = (over: Partial<LogLimitLink>, ...places: LogLimitPlace[]) => draw(LogSavePage, { view: 'open', link: link(over), places });
	const alerts = (values: object, over: Partial<AlertsPlace> = {}) => draw(AlertsSavePage, { view: 'open', link: { host: HOST, values }, org: { id: ORG.id, name: ORG.name }, place: { id: HOST, name: 'pi1', may: 'save', saved: SETTINGS, ...over } });
	const button = /data-approval="save"/;

	test('a log limit says what is lost before it is saved, compact and in full', () => {
		checkCompact('one', logs({}, place(null)), [/Delete the logs of “Lab” after 30 days/, /No limit/, /Deleted logs do not come back, and apps pause for a few seconds/, /An app with old lines gets a new container/, /Everyone who uses the apps of “Lab”/, /Choose other values in the project’s Settings/]);
		checkCompact('several', logs({}, place(null), place(LIMIT, { id: OTHER, name: 'Shop', protected: true })), [/Delete the logs of 2 projects after 30 days/, /Lab/, /Shop/, /asks for your passkey/]);
		assert.doesNotMatch(logs({}, place(null))(), /passkey/);
	});

	test('several projects have a box each, except those that can’t be saved, and no link to one Settings page', () => {
		const html = logs({}, place(null), place(LIMIT, { id: OTHER, name: 'Shop' }), place(undefined, { id: STRANGE, name: null, may: 'missing' }))();
		assert.equal(html.match(/role="checkbox"/g)?.length, 1);
		assert.match(words(html), /Unknown project 00000000/);
		assert.match(words(html), /1 project gets this limit/, 'not the one that has it, nor the unknown one');
		assert.doesNotMatch(html, /data-slot="save-settings"/);
	});

	test('nothing to press when it is so already or the person may not save', () => {
		for (const page of [logs({}, place(LIMIT)), logs({}, place(undefined, { may: 'role' })), alerts({ disk_max_used_percent: 95 }), alerts({ disk_max_used_percent: 80 }, { may: 'role' })]) assert.doesNotMatch(page(), button);
		assert.match(words(logs({}, place(undefined, { may: 'role' }))()), /Only an owner or admin of this project can save this/);
		assert.match(words(alerts({ disk_max_used_percent: 80 }, { may: 'role' })()), /Only an owner or admin of the organization can save this/);
	});

	test('alerts: turning them off says the emails end', () => {
		checkCompact('off', alerts({ alerts_enabled: false }), [/Turn off the alerts of “pi1”/, /You no longer hear about problems of this host/, /No emails about this host/, /The owners and admins of “Home Lab”/, /asks for your passkey when this host runs a protected project/]);
		checkCompact('disk', alerts({ disk_max_used_percent: 80 }), [/Change when “pi1” sends an alert/, /95/, /80/]);
	});

	test('a link that can’t be shown has no button and says nothing was changed', () => {
		for (const view of ['invalid', 'many', 'missing'] as const) {
			for (const page of [LogSavePage, AlertsSavePage]) {
				const html = draw(page, { view, message: null })();
				assert.doesNotMatch(html, button);
				assert.match(words(html), /Nothing was changed/, view);
			}
		}
	});

	test('no page says who made the link, and none shows a name’s markup, in any language', async () => {
		for (const locale of ['en', 'zh-CN', 'zh-TW'] as const) {
			await i18n.setLocale(locale);
			for (const page of [logs({}, place(null, { name: 'L<b>ab' })), logs({ days: null }, place(LIMIT)), alerts({ alerts_enabled: false }), alerts({ cpu_max_busy_percent: null, mem_min_available_percent: 10 })]) {
				const html = inFull(page);
				assert.match(html, button, locale);
				assert.doesNotMatch(html, /<b>/);
				assert.doesNotMatch(words(html), /\bagent\b|代理|\{\w+\}/i, locale);
			}
		}
	});
});

test('every link the MCP server makes opens a page that stands alone', () => {
	const source = readFileSync(new URL('../../mcp/internal/tools/save_links.go', import.meta.url), 'utf8');
	const routes = [...source.matchAll(/ConsoleURL\("(\/[^"?]*)/g)].map(([, route]) => route);
	assert.equal(routes.length, source.match(/ConsoleURL\(/g)?.length, 'each link starts with its page');
	assert.ok(routes.length >= 2);
	for (const route of routes) {
		assert.ok(route.startsWith('/save/') && isBareRoute(route), route);
		assert.ok(existsSync(new URL(`../src/routes${route}/+page.svelte`, import.meta.url)), route);
	}
	assert.match(source, new RegExp(`saveTargetsMax = ${SAVE_TARGETS_MAX}\\b`), 'as many projects as the page takes');
});
