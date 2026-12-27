// How far each user got (docs/spec-user-activity.md, api-v1 v1.113): the Users page's columns and the page about one user.
import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { i18n, t } from '../src/lib/i18n.ts';
import { parseUserActivity, parseUserListing } from '../src/lib/shape.ts';
import { dayEntry, gotToNote, gotToText, KINDS, knownKind, quietDays, STEPS, stuck, type UserProgress } from '../src/lib/user-activity.ts';
import UsersPage from '../src/routes/users/+page.svelte';
import UserPage from '../src/routes/users/[id]/+page.svelte';
import { load } from '../src/routes/users/[id]/+page.ts';
import { envelope, installFetch, runPageLoad } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const ID = '00000000-0000-4000-8000-000000000002';
const URL_USER = `http://console.example/users/${ID}`;
const NOW = Date.parse('2026-12-27T12:00:00Z');
const savedFetch = globalThis.fetch;
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/ class="[^"]*"/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();

const PROBLEM = { kind: 'deploy_failed', count: 2, last_at: '2026-12-27T09:14:02Z', outcome: 'image_unavailable' };
const account = (more: object = {}) => ({
	id: ID,
	name: 'Mira',
	email: 'mira@example.com',
	joined_at: '2026-12-20T03:00:00Z',
	last_used_at: '2026-12-27T09:00:00Z',
	owner: false,
	you: false,
	verified: true,
	blocked: false,
	progress: { steps: 6, reached: STEPS.slice(0, 5), got_to: 'service_added', next: 'deploy_worked', hosts: 1, deploys_ok: 0, last_active_at: '2026-12-27T09:14:02Z', problem: PROBLEM },
	...more
});
const answer = (more: object = {}) => ({
	user: account(),
	step_dates: Object.fromEntries(STEPS.slice(0, 5).map((step, n) => [step, `2026-12-2${n}T03:10:00Z`])),
	agents: ['Claude'],
	counts: { orgs: 1, projects: 2, hosts: 1, hosts_online: 1, services: 1, deploys_ok: 0, deploys_failed: 2, agents: 1 },
	projects: [
		{ name: 'shop', org: "Mira's org", role: 'owner', hosts: 1, services: 1, made_at: '2026-12-20T03:20:00Z', deleted: false },
		{ name: 'old', org: "Mira's org", role: '', hosts: 0, services: 0, made_at: '2026-12-20T03:20:00Z', deleted: true }
	],
	days: [
		{ day: '2026-12-27', events: [{ kind: 'deploy', count: 2, failed: 2, via: ['mcp'] }] },
		{ day: '2026-12-26', events: [{ kind: 'service_added', count: 1, failed: 0, via: ['mcp'] }, { kind: 'secret_saved', count: 3, failed: 1, via: ['console'] }] }
	],
	...more
});
const progress = (more: Partial<UserProgress> = {}): UserProgress => ({ reached: [], hosts: 0, deploysOk: 0, lastActiveAt: null, problem: null, ...more });
const runLoad = (options: { user?: null; id?: string } = {}) =>
	Promise.resolve().then(() => runPageLoad(load as never, { url: URL_USER, params: { id: options.id ?? ID }, ...('user' in options ? { user: null } : {}) } as never));
const page = (activity: unknown) => render(UserPage as never, { props: { data: { activity: parseUserActivity(activity), message: null } } as never }).body;

describe('how far each user got', { concurrency: false }, () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});
	afterEach(() => i18n.setLocale('en'));

	test('the list says the furthest step and one line: the problem, the next step or that all are done', () => {
		const joined = '2026-12-18T12:00:00Z';
		const failed = progress({ reached: ['email_confirmed'], problem: { kind: 'deploy_failed', count: 2, lastAt: '2026-12-27T09:00:00Z', outcome: 'failed' } });
		assert.deepEqual([gotToText(progress()), gotToNote(progress(), joined, NOW)], ['Signed up · 0 of 6', 'Next: confirm email · quiet for 9 days']);
		assert.equal(gotToNote(failed, joined, NOW), 'Deploy failed 2 times, last 3 h ago');
		assert.equal(gotToNote(progress({ ...failed, problem: { kind: 'refused', count: 1, lastAt: '2026-12-26T09:00:00Z', action: 'host_approved', code: 'forbidden' } }), joined, NOW), 'Refused 1 time, last 1 d ago');
		// A skipped step leaves a gap: the furthest step is named, and the one skipped is next.
		const gap = progress({ reached: ['email_confirmed', 'project_made'], lastActiveAt: '2026-12-27T11:00:00Z' });
		assert.deepEqual([gotToText(gap), gotToNote(gap, joined, NOW)], ['Project made · 2 of 6', 'Next: connect an AI agent']);
		const all = progress({ reached: [...STEPS] });
		assert.deepEqual([gotToText(all), gotToNote(all, joined, NOW)], ['Deploy worked · 6 of 6', 'All 6 steps done']);
		assert.equal(quietDays(progress({ lastActiveAt: '2027-01-01T00:00:00Z' }), joined, NOW), 0);
	});

	test('the Users page shows the columns and a link to each person; an API without progress leaves them empty', () => {
		setPageUrl('http://console.example/users');
		const html = (rows: object[]) => render(UsersPage as never, { props: { data: { list: parseUserListing({ users: rows, total: rows.length }), message: null } } as never }).body;
		const shown = html([account()]);
		assert.match(text(shown), /Got to .*Hosts .*Deploys .*Mira mira@example\.com .*Service added · 5 of 6 Deploy failed 2 times, last/);
		assert.match(shown, /text-destructive[^>]*>Deploy failed/);
		assert.match(shown, /More actions for Mira/);
		assert.doesNotMatch(text(html([account({ progress: undefined })])), /of 6|Next:/);
	});

	test('one call without a query; not an account, not the owner and a bad id are not found; signed out goes to sign-in', async () => {
		const calls = installFetch(() => envelope(answer()));
		const data = (await runLoad()) as { activity: { counts: object }; message: string | null };
		assert.deepEqual(calls.map((call) => `${call.method} ${call.url.pathname}${call.url.search}`), [`GET /v1/users/${ID}/activity`]);
		assert.equal(data.message, null);
		const missing = (err: unknown) => isHttpError(err) && err.status === 404;
		await assert.rejects(runLoad({ id: 'x' }), missing);
		assert.equal(calls.length, 1);
		await assert.rejects(runLoad({ user: null }), (err) => isRedirect(err) && err.location.startsWith('/signin?next='));
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		await assert.rejects(runLoad(), missing);
		installFetch(() => envelope({ user: {} }));
		assert.match(((await runLoad()) as { message: string }).message, /unexpected response/);
	});

	test('the page about one user: steps, where they seem stuck, numbers, projects and days, view only', async () => {
		setPageUrl(URL_USER);
		const html = page(answer());
		const en = text(html);
		assert.match(en, /Users Mira Mira mira@example\.com · Joined 20 Dec 2026 · Last used 27 Dec 2026/);
		assert.match(en, /Done Email confirmed 20 Dec 2026 Done AI agent connected .*Done Service added 24 Dec 2026 Next Deploy worked Seems stuck at: get a deploy to work Deploy failed 2 times, last on 27 Dec 2026, \d\d:14\. Reason recorded: the image could not be pulled\./);
		assert.match(en, /Hosts 1 1 online .*Deploys that worked 0 2 failed AI agents 1 Names they gave themselves: Claude/);
		assert.match(en, /shop .*Mira's org .*owner .*old Deleted/);
		assert.match(en, /Tried to deploy a service 2 times\. All failed\. · through their AI agent 27 Dec/);
		assert.match(en, /Added a service\. Changed env sets 2 times\. Tried to change an env set\. It failed\. · in the console and through their AI agent 26 Dec/);
		assert.match(en, /Never shown here: secret values or their names/);
		assert.doesNotMatch(html, /<form|<input/);
		await i18n.setLocale('zh-CN');
		assert.match(text(page(answer())), /似乎卡在：让部署成功 部署失败 2 次，最近一次：.*。记录的原因：无法拉取镜像。.*尝试部署服务 2 次，均失败。 · 通过 AI agent/);
		await i18n.setLocale('zh-TW');
		assert.match(text(page(answer())), /似乎卡在：讓部署成功 部署失敗 2 次，最近一次：.*。記錄的原因：無法拉取映像檔。.*嘗試部署服務 2 次，均失敗。 · 透過 AI agent/);
	});

	test('someone with nothing, and someone with every step, get no box they do not need', () => {
		const joined = '2026-12-18T12:00:00Z';
		assert.equal(stuck(progress({ reached: [...STEPS] }), joined, NOW), null);
		assert.equal(stuck(progress({ lastActiveAt: '2026-12-27T11:00:00Z' }), joined, NOW), null);
		assert.deepEqual(stuck(progress(), joined, NOW), { title: 'Seems stuck at: confirm email', text: 'Quiet for 9 days.' });
		const refused = progress({ problem: { kind: 'refused', count: 3, lastAt: '2026-12-26T09:00:00Z', action: 'host_approved', code: 'forbidden' } });
		assert.deepEqual(stuck(refused, joined, NOW, 'UTC'), {
			title: 'Something they tried was refused',
			text: 'Tried to approve a host 3 times. All failed. Last on 26 Dec 2026, 09:00. Reason recorded: not allowed.'
		});
		const empty = { orgs: 0, projects: 0, hosts: 0, hosts_online: 0, services: 0, deploys_ok: 0, deploys_failed: 0, agents: 0 };
		const nothing = text(page(answer({ user: account({ name: '', progress: { reached: [], problem: null } }), step_dates: {}, agents: [], counts: empty, projects: [], days: [] })));
		assert.match(nothing, /Users mira@example\.com mira@example\.com Joined/);
		assert.match(nothing, /Next Email confirmed Not yet AI agent connected/);
		assert.match(nothing, /No projects yet\..*Nothing in the last 30 days\./);
		assert.doesNotMatch(nothing, /online|failed|gave themselves/);
	});

	test('a word the console does not know is never shown as it came', () => {
		assert.equal(knownKind('env_set.steal'), 'other');
		const parsed = parseUserActivity(
			answer({
				user: account({ progress: { reached: ['email_confirmed', 'moon'], problem: { kind: 'deploy_failed', count: 1, last_at: '2026-12-27T09:14:02Z', outcome: 'weird-word' } } }),
				days: [{ day: '2026-12-27', events: [{ kind: 'weird-word', count: 1, failed: 0, via: ['weird-word'] }] }]
			})
		);
		assert.deepEqual(parsed?.user.progress.reached, ['email_confirmed']);
		assert.deepEqual(dayEntry(parsed!.days[0]!), { text: 'Did something else.', outcome: undefined, time: '27 Dec' });
		assert.doesNotMatch(JSON.stringify(parsed), /weird-word"[^\]]/);
		assert.equal(parseUserActivity({ user: account() }), null);
	});

	test('every kind of action has its sentences in three languages', async () => {
		for (const locale of ['en', 'zh-CN', 'zh-TW'] as const) {
			await i18n.setLocale(locale);
			for (const kind of KINDS) {
				for (const count of [1, 4]) {
					for (const said of [t(`uact_did_${kind}`, { count }), t(`uact_tried_${kind}`, { count })]) assert.match(said, locale === 'en' ? /^[A-Z].*\.$/ : /。$/);
				}
			}
		}
	});
});
