// Help and feedback, and the owner's Feedback connection (docs/spec-support-agent.md, api-v1 v1.115). The cards and the
// list are the kit's, tested there; here is what the console sends, how it reads the answers, and who gets which page.
import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { endConnection, findReports, loadConnection, startConnection } from '../src/lib/feedback-connection.ts';
import { HELP_PAGE, pageBefore } from '../src/lib/help.ts';
import { i18n } from '../src/lib/i18n.ts';
import type { CredentialJson } from '../src/lib/passkey.ts';
import { addToReport, deleteReport, reportPages, sendReport, takesPicture } from '../src/lib/reports.ts';
import { ReportPictures } from '../src/lib/report-pictures.svelte.ts';
import { parseMe } from '../src/lib/shape.ts';
import HelpPage from '../src/routes/account/help/+page.svelte';
import ReportsPage from '../src/routes/account/reports/+page.svelte';
import { load as loadReports } from '../src/routes/account/reports/+page.ts';
import ConnectionPage from '../src/routes/feedback-connection/+page.svelte';
import { load } from '../src/routes/feedback-connection/+page.ts';
import { envelope, installFetch, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const ID = '00000000-0000-4000-8000-000000000001';
const DRAFT = { kind: 'defect', title: 'The log page is empty', details: 'It stays white' } as const;
const ROW = { id: ID, ...DRAFT, created_at: '2026-12-27T03:00:00Z' };
const PAGE = 'http://console.example/feedback-connection';
const savedFetch = globalThis.fetch;
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();
const refuse = (status: number, code: string) => installFetch(() => envelope(null, status, code, code));

describe('Help and feedback', { concurrency: false }, () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});
	afterEach(() => i18n.setLocale('en'));

	test('a report goes with the page and the console version, and with nothing about the person', async () => {
		const calls = installFetch(() => envelope(ROW, 201));
		assert.equal(await sendReport(ID, DRAFT, '/hosts/' + ID), 'sent');
		assert.equal(`${calls[0].method} ${calls[0].url.pathname}`, 'POST /v1/reports');
		const body = JSON.parse(String(calls[0].body)) as Record<string, string>;
		assert.match(body.app_version, /^v\d+\.\d+\.\d+$/);
		delete body.app_version;
		assert.deepEqual(body, { report_id: ID, ...DRAFT, client: 'web', route: '/hosts/' + ID });
	});

	test('pictures go as a form: the text first, then the files without their names', async () => {
		const forms: [string, FormDataEntryValue][][] = [];
		globalThis.fetch = async (_input, init) => {
			assert.equal(new Headers(init?.headers).has('content-type'), false); // the browser writes it
			forms.push([...(init?.body as FormData).entries()]);
			return envelope(ROW, 201);
		};
		const picture = new File(['x'], 'Mira at home.png', { type: 'image/png' });
		assert.equal(await sendReport(ID, DRAFT, '/', { files: [picture, picture], copies: [] }), 'sent');
		assert.equal(await addToReport(ID, ID, '', { files: [picture], copies: [] }), 'sent');
		// Their small copies come after them, in the same order (api-v1 v1.136).
		const copies = [new Blob(['1']), new Blob(['2'])];
		assert.equal(await sendReport(ID, DRAFT, '/', { files: [picture, picture], copies }), 'sent');
		const [report, addition, copied] = forms;
		assert.deepEqual(copied.map(([name]) => name), ['report', 'picture', 'picture', 'copy', 'copy']);
		assert.deepEqual(await Promise.all(copied.slice(3).map(([, file]) => (file as File).text())), ['1', '2']);
		assert.deepEqual(report.map(([name]) => name), ['report', 'picture', 'picture']);
		assert.equal(JSON.parse(String(report[0][1])).title, DRAFT.title);
		assert.equal((report[1][1] as File).name, 'picture');
		assert.deepEqual(addition.map(([name]) => name), ['addition', 'picture']);
		assert.deepEqual(JSON.parse(String(addition[0][1])), { addition_id: ID, note: '' });
	});

	test('a file that is no picture or is too large is not taken', () => {
		const file = (type: string, size: number) => new Blob([new Uint8Array(size)], { type });
		for (const type of ['image/png', 'image/jpeg', 'image/webp']) assert.equal(takesPicture(file(type, 5 * 1024 * 1024)), true, type);
		assert.equal(takesPicture(file('image/png', 5 * 1024 * 1024 + 1)), false);
		assert.equal(takesPicture(file('image/png', 0)), false);
		for (const type of ['image/gif', 'image/svg+xml', '']) assert.equal(takesPicture(file(type, 1)), false, type);
	});

	test('the page before: opened from a link in an email there is none', () => {
		assert.equal(pageBefore({ url: new URL('http://console.example/hosts/' + ID + '?tab=programs') }), '/hosts/' + ID);
		for (const from of [null, undefined, { url: null }]) assert.equal(pageBefore(from), HELP_PAGE);
	});

	test('a refusal keeps the card open, and says which kind it is', async () => {
		refuse(429, 'rate_limited');
		assert.equal(await sendReport(ID, DRAFT, '/'), 'limited');
		assert.equal(await addToReport(ID, ID, 'x'), 'limited');
		for (const [status, code] of [[502, 'report_not_sent'], [503, 'reports_unavailable'], [401, 'unauthorized']] as const) {
			refuse(status, code);
			assert.equal(await sendReport(ID, DRAFT, '/'), 'failed', code);
			assert.equal(await addToReport(ID, ID, 'x'), 'failed', code);
			assert.equal(await deleteReport(ID), false, code);
		}
		for (const [status, code] of [[409, 'report_closed'], [409, 'report_full'], [410, 'report_gone'], [404, 'report_not_found']] as const) {
			refuse(status, code);
			assert.equal(await addToReport(ID, ID, 'x'), 'closed', code);
		}
		// Gone already is what Delete was for.
		assert.equal(await deleteReport(ID), true);
	});

	test('My reports goes on page by page', async () => {
		const calls = installFetch((call) => envelope(call.url.search ? { items: [], next_cursor: null } : { items: [ROW, { id: 'odd' }], next_cursor: 'a/b' }));
		const read = reportPages(fetch);
		const first = await read();
		assert.deepEqual(first, { reports: [{ id: ID, ...DRAFT, createdAt: ROW.created_at, pictures: [], additions: [] }], hasMore: true });
		assert.deepEqual(await read(first.reports[0]), { reports: [], hasMore: false });
		assert.deepEqual(calls.map((call) => call.url.pathname + call.url.search), ['/v1/reports', '/v1/reports?before=a%2Fb']);
	});

	test('My reports keeps the line breaks of a report, and shows other control characters as such', async () => {
		installFetch(() => envelope({ items: [{ ...ROW, details: 'One\n\nTwo\r\n\tThree\u001b[31m' }], next_cursor: null }));
		assert.equal((await reportPages(fetch)()).reports[0].details, 'One\n\nTwo\n Three\uFFFD[31m');
	});

	test('My reports has what was added later, and skips what it cannot read', async () => {
		const at = '2026-12-28T03:00:00Z';
		const additions = [{ note: 'At night\r\ntoo\u001b', created_at: at }, { note: '', created_at: at }, { note: 'no date', created_at: 'x' }, null];
		installFetch(() => envelope({ items: [{ ...ROW, additions }, { ...ROW, additions: 'odd' }], next_cursor: null }));
		const { reports } = await reportPages(fetch)();
		assert.deepEqual(reports.map((report) => report.additions), [[{ note: 'At night\ntoo\uFFFD', createdAt: at }, { note: '', createdAt: at, pictures: 1 }], []]);
	});

	test('My reports shows the small copies that were kept, from our own address', async () => {
		const at = '2026-12-28T03:00:00Z';
		const [one, two] = ['00000000-0000-4000-8000-00000000000a', '00000000-0000-4000-8000-00000000000b'];
		const additions = [{ note: 'x', created_at: at, pictures: [{ id: two }] }, { note: '', created_at: at, pictures: [{ id: two }] }, { note: '', created_at: at, pictures: [] }];
		installFetch(() => envelope({ items: [{ ...ROW, pictures: [{ id: one }, { id: '../x' }, null, { id: two }], additions }], next_cursor: null }));
		const [report] = (await reportPages(fetch)()).reports;
		const shown = (id: string, n: number) => ({ id, src: `/v1/reports/${ID}/pictures/${id}`, label: `Picture ${n}` });
		assert.deepEqual(report.pictures, [shown(one, 1), shown(two, 2)]);
		assert.deepEqual(report.additions?.map(({ pictures, pictureList }) => [pictures, pictureList]), [[undefined, [shown(two, 1)]], [undefined, [shown(two, 1)]], [1, undefined]]);
	});

	test('without copies from every picture none is sent, and none is made where the server keeps none', async () => {
		const pictures = new ReportPictures();
		assert.deepEqual(await pictures.toSend(true), { files: [], copies: [] });
		// Node has no canvas, as a browser that cannot read the file: the report goes without copies.
		const reader = globalThis.FileReader;
		globalThis.FileReader = class { result = 'data:,'; onload = () => {}; readAsDataURL() { queueMicrotask(() => this.onload()); } } as never;
		const file = new File(['x'], 'a.png', { type: 'image/png' });
		await pictures.add([file]);
		globalThis.FileReader = reader;
		for (const keep of [true, false]) assert.deepEqual(await pictures.toSend(keep), { files: [file], copies: [] });
	});

	test('the page: a way to My reports above the form, or the support address where the server takes none', async () => {
		setPageUrl('http://console.example/account/help');
		const show = (reports: boolean) => text(render(HelpPage as never, { props: { data: { reports } } as never }).body);
		assert.match(show(true), /Help and feedback.*My reports.*Send a report.*Problem.*Idea.*Add pictures \(up to 4\).*or paste a screenshot.*Don't paste passwords, keys or secret values\. We can't hide what a picture shows, so check it first\..*Send/);
		assert.match(render(HelpPage as never, { props: { data: { reports: true } } as never }).body, /<a\b[^>]*href="\/account\/reports"/);
		assert.match(show(false), /This server takes no reports right now\. Write to support@deploybot\.dev instead\./);
		assert.doesNotMatch(show(false), /Send a report|My reports/);
		// Said only where a copy is kept.
		const says = (reportPictures: boolean) => /We keep a small copy of your pictures, so that you can see them in My reports\./.test(text(render(HelpPage as never, { props: { data: { reports: true, reportPictures } } as never }).body));
		assert.deepEqual([says(true), says(false)], [true, false]);
		await i18n.setLocale('zh-CN');
		assert.match(show(true), /帮助与反馈.*我的反馈.*发送反馈.*请不要粘贴密码、密钥或机密值。/);
		await i18n.setLocale('zh-TW');
		assert.match(show(true), /說明與意見回饋.*我的意見回饋.*傳送意見回饋.*請不要貼上密碼、金鑰或機密值。/);
	});

	test('My reports is a page of its own, under Help and feedback, only where the server takes reports', async () => {
		setPageUrl('http://console.example/account/reports');
		const { body } = render(ReportsPage as never, { props: { data: {} } as never });
		assert.match(body, /<a\b[^>]*href="\/account\/help"/);
		assert.match(text(body), /Help and feedback.*My reports.*Loading your reports…/);
		const open = (session: object) => (loadReports as unknown as (event: object) => Promise<unknown>)({ url: new URL('http://console.example/account/reports'), parent: async () => session });
		const goes = (to: string) => (err: unknown) => isRedirect(err) && err.location === to;
		await assert.rejects(open({ user: USER, reports: false }), goes('/account/help'));
		await assert.rejects(open({ user: null, reports: true }), goes('/signin?next=%2Faccount%2Freports'));
		assert.equal(await open({ user: USER, reports: true }), undefined);
	});

	test('the session says whether the server takes reports', () => {
		const me = { user: USER, projects: [], orgs: [] };
		assert.equal(parseMe({ ...me, reports: { available: true } })?.reports, true);
		for (const reports of [undefined, null, true, { available: 'yes' }]) assert.equal(parseMe({ ...me, reports })?.reports, false);
		const pictures = (reports: unknown) => parseMe({ ...me, reports })?.reportPictures;
		assert.deepEqual([{ available: true, pictures: true }, { available: true }, { available: true, pictures: 'yes' }, { pictures: true }].map(pictures), [true, false, false, false]);
	});
});

describe('the Feedback connection page', { concurrency: false }, () => {
	const credential = { id: 'x' } as unknown as CredentialJson;
	const open = (session: object) =>
		Promise.resolve().then(() => (load as unknown as (event: object) => Promise<Record<string, unknown>>)({ url: new URL(PAGE + '?result=denied'), fetch, depends() {}, parent: async () => session }));
	after(() => {
		globalThis.fetch = savedFetch;
	});
	afterEach(() => i18n.setLocale('en'));

	test('only the owner gets it', async () => {
		const calls = installFetch(() => envelope({ status: 'connected', connected_at: ROW.created_at, project_name: 'Deploybot' }));
		await assert.rejects(open({ user: USER, owner: false }), (err) => isHttpError(err) && err.status === 404);
		await assert.rejects(open({ user: null }), (err) => isRedirect(err) && err.location.startsWith('/signin?next='));
		assert.equal(calls.length, 0);
		assert.deepEqual(await open({ user: USER, owner: true }), { connection: { status: 'connected', connectedAt: ROW.created_at, project: 'Deploybot' }, message: null, result: 'denied' });
	});

	test('connecting goes only to an https address, and disconnecting says when it was not confirmed', async () => {
		let calls = installFetch(() => envelope({ url: 'https://dd.example.com/oauth/authorize?state=s' }));
		assert.equal(await startConnection(credential), 'https://dd.example.com/oauth/authorize?state=s');
		assert.equal(`${calls[0].method} ${calls[0].url.pathname} ${calls[0].body}`, 'POST /v1/feedback-connection/connect {"credential":{"id":"x"}}');
		installFetch(() => envelope({ url: 'javascript:alert(1)' }));
		await assert.rejects(startConnection(credential));
		calls = installFetch(() => envelope({ revoked: false }));
		assert.equal(await endConnection(credential), false);
		assert.equal(calls[0].method, 'DELETE');
		installFetch(() => envelope({ status: 'odd' }));
		await assert.rejects(loadConnection(fetch));
	});

	test('a code finds who sent the report', async () => {
		const calls = installFetch(() => envelope({ items: [{ ...ROW, code: '7K4Q-M2XD', item_id: 'DEF-1', deleted: false, user: { name: 'Mira', email: 'mira@example.com' } }] }));
		const [found] = await findReports(' 7k4q-m2xd ');
		assert.equal(calls[0].url.pathname, '/v1/feedback-connection/reports/7K4Q-M2XD');
		assert.deepEqual([found.name, found.email, found.title], ['Mira', 'mira@example.com', DRAFT.title]);
		refuse(404, 'report_not_found');
		assert.deepEqual(await findReports('AAAA-BBBB'), []);
	});

	test('what each state shows', async () => {
		setPageUrl(PAGE);
		const html = (status: string, result: string | null = null) =>
			render(ConnectionPage as never, { props: { data: { connection: { status, connectedAt: ROW.created_at, project: 'Deploybot' }, message: null, result } } as never }).body;
		const show = (status: string, result: string | null = null) => text(html(status, result));
		assert.match(show('connected'), /Defect Drainer.*Connected.*Disconnect.*Connected since.*Read the reports in Defect Drainer.*Find a report by its code/);
		const link = (status: string) => /<a [^>]*href="https:\/\/console\.defectdrainer\.com\/"[^>]*>/.exec(html(status))?.[0] ?? '';
		assert.match(link('connected'), /rel="noopener noreferrer"/);
		assert.equal(link('disconnected') + link('off'), '');
		assert.match(show('ended'), /Ended.*Connect again.*so nobody can send a report/);
		assert.match(show('disconnected', 'denied'), /Not connected.*because access was not allowed there/);
		assert.doesNotMatch(show('disconnected', '<b>x</b>'), /&lt;b/);
		assert.match(show('off'), /Reports are off on this server\. To turn them on, set BOT_FEEDBACK_URL/);
		assert.doesNotMatch(show('off'), /Find a report/);
		await i18n.setLocale('zh-CN');
		assert.match(show('connected'), /反馈连接.*已连接.*断开连接.*按代码查找反馈/);
		await i18n.setLocale('zh-TW');
		assert.match(show('connected'), /意見回饋連線.*已連線.*中斷連線.*依代碼尋找意見回饋/);
	});
});
