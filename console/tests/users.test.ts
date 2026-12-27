// The Users page (docs/spec-users-page.md, api-v1 v1.98). The list itself is the kit's UserList, tested there; here is
// who gets the page and what the console passes the list. The menu item is in phone.test.ts.
import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { formatDay } from '../src/lib/format.ts';
import { i18n } from '../src/lib/i18n.ts';
import { parseMe, parseUserListing } from '../src/lib/shape.ts';
import UsersPage from '../src/routes/users/+page.svelte';
import { load } from '../src/routes/users/+page.ts';
import { envelope, installFetch, runPageLoad, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const URL_USERS = 'http://console.example/users';
const savedFetch = globalThis.fetch;
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/ class="[^"]*"/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();
const row = (n: number, more: object = {}) => ({
	id: `00000000-0000-4000-8000-00000000000${n}`,
	name: `Person ${n}`,
	email: `p${n}@example.com`,
	joined_at: `2026-12-0${n}T09:30:00Z`,
	last_used_at: `2026-12-1${n}T21:04:11Z`,
	owner: false,
	you: false,
	verified: true,
	blocked: false,
	...more
});
const runLoad = (user?: null) => Promise.resolve().then(() => runPageLoad(load as never, { url: URL_USERS, ...(user === null ? { user } : {}) }));

describe('the Users page', { concurrency: false }, () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});
	afterEach(() => i18n.setLocale('en'));

	test('the owner reads the list with one call and no query', async () => {
		const calls = installFetch(() => envelope({ users: [row(2, { owner: true, you: true }), row(1, { last_used_at: null })], total: 2 }));
		const data = (await runLoad()) as { list: { users: Array<Record<string, unknown>>; total: number }; message: string | null };
		assert.deepEqual(calls.map((call) => call.method + ' ' + call.url.pathname + call.url.search), ['GET /v1/users']);
		assert.equal(data.message, null);
		assert.equal(data.list.total, 2);
		assert.deepEqual(data.list.users[0], {
			id: row(2).id, name: 'Person 2', email: 'p2@example.com', joinedAt: row(2).joined_at, lastUsedAt: row(2).last_used_at,
			owner: true, you: true, verified: true, blocked: false, progress: null
		});
		assert.equal(data.list.users[1]?.lastUsedAt, null);
	});

	test('anyone else gets the page of an address that does not exist, and signed out goes through sign-in', async () => {
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		await assert.rejects(runLoad(), (err) => isHttpError(err) && err.status === 404 && err.body.message === 'Not Found');
		const calls = installFetch(() => envelope(null, 401, 'unauthorized', 'unauthorized'));
		const toSignIn = (err: unknown) => isRedirect(err) && err.location === '/signin?next=%2Fusers';
		await assert.rejects(runLoad(null), toSignIn);
		assert.equal(calls.length, 0);
		await assert.rejects(runLoad(), toSignIn);
	});

	test('a failed read or a wrong shape is a message, not an empty list', async () => {
		installFetch(() => envelope(null, 500, 'error', 'internal error'));
		const failed = (await runLoad()) as { list: null; message: string };
		assert.deepEqual([failed.list, failed.message], [null, 'internal error']);
		installFetch(() => envelope({ users: 'no' }));
		const wrong = (await runLoad()) as { list: null; message: string };
		assert.match(wrong.message, /unexpected response/);
		const page = text(render(UsersPage as never, { props: { data: wrong } as never }).body);
		assert.match(page, /unexpected response/);
		assert.doesNotMatch(page, /No users yet/);
	});

	test('a name with control characters is shown clean, and a row without an id is left out', () => {
		const list = parseUserListing({ users: [row(1, { name: 'A\u0007lex' }), row(2, { id: 'x' })], total: 2 });
		assert.deepEqual(list?.users.map((user) => user.name), ['A\uFFFDlex']);
	});

	test('names, emails, dates and badges, in three languages, with nothing to change a person', async () => {
		setPageUrl(URL_USERS);
		const list = parseUserListing({
			users: [row(3, { owner: true, you: true }), row(2, { name: '', verified: false, last_used_at: null }), row(1, { blocked: true, last_used_at: null })],
			total: 1200
		});
		const html = () => render(UsersPage as never, { props: { data: { list, message: null } } as never }).body;
		const en = text(html());
		assert.match(en, /Users Everyone who has an account on this server, and how far each got\. Only you see this page\./);
		assert.match(en, /Person 3 owner you p3@example\.com.*3 Dec 2026.*13 Dec 2026.*p2@example\.com not verified .*Signed out.*Person 1 blocked/);
		assert.match(en, /Only the 3 newest users are listed and searched\./);
		assert.doesNotMatch(html(), /<form/);
		await i18n.setLocale('zh-CN');
		assert.match(text(html()), /用户 在这台服务器上有账号的所有人，以及各自的进度。只有你能看到此页面。.*所有者 你 .*邮箱未确认.*已退出登录.*已封禁/);
		await i18n.setLocale('zh-TW');
		assert.match(text(html()), /使用者 在這台伺服器上有帳號的所有人，以及各自的進度。只有你能看到此頁面。.*擁有者 你 .*電子郵件未確認.*已登出.*已封鎖/);
	});

	test("a day is the console's own format in the viewer's time zone", () => {
		assert.equal(formatDay('2026-12-25T21:04:11Z', 'UTC'), '25 Dec 2026');
		assert.equal(formatDay('2026-12-25T21:04:11Z', 'Pacific/Auckland'), '26 Dec 2026');
		assert.equal(formatDay('no'), '');
	});

	test('the session says who the owner is only with a real true', () => {
		const me = { user: USER, projects: [], orgs: [] };
		assert.deepEqual([undefined, false, 'true', 1, true].map((owner) => parseMe({ ...me, owner })?.owner), [false, false, false, false, true]);
	});
});
