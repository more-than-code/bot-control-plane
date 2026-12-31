// SQL on a project's database (api-v1 v1.129 and v1.130, docs/spec-sql-runs.md): the SQL page, its shapes and the approval page's.
import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import { load } from '../src/lib/sql-request-page.ts';
import { parseSqlRequest } from '../src/lib/sql-request.ts';
import { lineAt, parseSqlOutcome, parseSqlOverview, resultText, tableSelect } from '../src/lib/sql-shape.ts';
import SqlPage from '../src/routes/projects/[id]/databases/[name]/sql/+page.svelte';
import SqlOutcomeView from '../src/lib/components/SqlOutcomeView.svelte';
import SqlResultTable from '../src/lib/components/SqlResultTable.svelte';
import SqlRunState from '../src/lib/components/SqlRunState.svelte';
import { envelope, installFetch, fakeEvent, PROJECT, SHELL, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const AT = '2026-12-29T02:00:00Z';
const ID = '77777777-7777-4777-8777-777777777777';
const HANDLE = `h-${'a'.repeat(64)}`;
const run = (over: object = {}) => ({
	id: ID, kind: 'read', sql: 'select 1', via: 'console', state: 'succeeded', wait: null, reason: null, error: null, login: 'full', privileged: false, unguarded: false,
	by_name: 'Ada', by_email: 'ada@example.com', client_name: '', created_at: AT, started_at: AT, finished_at: AT, statements: [{ row_count: 1, cut: false, affected: null, ms: 3 }], ...over
});
const outcome = (over: object = {}) => run({ results: [{ columns: ['a', 'a'], rows: [['1', null]] }], tables: [], tables_cut: false, rows_gone: false, ...over });
const overview = (over: object = {}) => ({ items: [run()], login: { which: 'full', ref: 'app.URL', privileged: false }, change_login: { which: 'full', ref: 'app.URL', privileged: null }, access: [], blocked: null, ...over });
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();

describe('the shapes', () => {
	test('a run with its rows, which stay text', () => {
		const parsed = parseSqlOutcome(outcome());
		assert.deepEqual(parsed?.results, [{ columns: ['a', 'a'], rows: [['1', null]] }]);
		assert.equal(parsed?.person, 'Ada');
	});

	test('anything unexpected fails closed', () => {
		for (const bad of [{ id: 'x' }, { state: 'paused' }, { statements: [{}] }, { results: [{ columns: ['a'], rows: [['1', '2']] }] }, { results: [{ columns: ['a'], rows: [[1]] }] }, { error: {} }, { rows_gone: undefined }, { kind: 'dump' }, { unguarded: undefined }]) {
			assert.equal(parseSqlOutcome(outcome(bad)), null, JSON.stringify(bad));
		}
		for (const bad of [{ login: { which: 'root', ref: 'app.URL', privileged: null } }, { login: { which: 'full', ref: 'postgres://x', privileged: null } }, { access: [{ id: 'x', client_name: 'Claude', until: AT }] }, { items: [{}] }, { change_login: null }]) {
			assert.equal(parseSqlOverview(overview(bad)), null, JSON.stringify(bad));
		}
	});

	test('a table name is written so that Postgres reads it as it is', () => {
		assert.equal(tableSelect({ schema: 'public', name: 'orders' }), 'select * from public.orders limit 50');
		assert.equal(tableSelect({ schema: 'user', name: 'Or"ders' }), 'select * from "user"."Or""ders" limit 50');
	});

	test('a copied result keeps one line a row, and an error says its line', () => {
		assert.equal(resultText({ columns: ['a', 'b'], rows: [['x\ty\nz', null]] }), 'a\tb\nx y z\t');
		assert.equal(lineAt('select 1;\nselect 😀 x', 11), 2);
		assert.equal(lineAt('😀\nx', 3), 2);
	});
});

describe('the SQL page', () => {
	const draw = (over: object = {}, data: object = {}) => {
		setPageUrl(`http://console.example/projects/${PROJECT.id}/databases/shop/sql`);
		return render(SqlPage as never, { props: { data: { ...SHELL, project: 'Lab', overview: parseSqlOverview(overview(over)), refused: false, message: null, ...data } } as never }).body;
	};

	test('the box, the login and the history with who ran what', () => {
		const agent = run({ id: '88888888-8888-4888-8888-888888888888', via: 'mcp', client_name: 'Claude', sql: 'select 2' });
		const html = text(draw({ items: [run(), agent] }));
		assert.match(html, /Login: app\.URL, the database's own login/);
		assert.match(html, /select 2 Claude, an AI agent, for Ada/);
		assert.match(html, /kept for 90 days/);
		assert.doesNotMatch(html, /superuser/);
	});

	test('it starts with reading, and the history says what a try and a change did', () => {
		const html = draw({ items: [run({ kind: 'try', sql: 'delete from a' }), run({ id: '88888888-8888-4888-8888-888888888888', kind: 'change', sql: 'delete from b' })] });
		assert.match(text(html), /Read only Allow changes/);
		assert.doesNotMatch(html, /Run and keep/);
		assert.match(text(html), /delete from a Ada .*?Tried, not kept/);
		assert.match(text(html), /delete from b Ada .*?Done, changes kept/);
	});

	test('what a try and a kept change did is said above the rows they touched', () => {
		const shown = (over: object) => text(render(SqlOutcomeView as never, { props: { outcome: parseSqlOutcome(outcome({ results: [{ columns: [], rows: [] }], statements: [{ row_count: 0, cut: false, affected: 1234, ms: 3 }], ...over })) } as never }).body);
		assert.match(shown({ kind: 'try' }), /nothing is kept.*Rows changed: 1,234/);
		assert.match(shown({ kind: 'try', unguarded: true }), /one of the safety checks/);
		assert.match(shown({ kind: 'change' }), /The changes are kept\..*Rows changed: 1,234/);
		assert.doesNotMatch(shown({ kind: 'change', state: 'failed', reason: { code: 'unknown', msg: 'nobody saw the end' }, results: [], statements: [] }), /are kept/);
	});

	test('a privileged login is a danger, and an agent that can read now can be ended by who allowed it', () => {
		const html = draw({ login: { which: 'full', ref: 'app.URL', privileged: true }, access: [{ id: HANDLE, client_name: '<b>Claude</b>', until: AT }, { id: '', client_name: 'Other', until: AT }] });
		assert.match(text(html), /superuser/);
		assert.match(html.replace(/<!--[\s\S]*?-->/g, ''), /&lt;b>Claude&lt;\/b> can read this database until/);
		assert.equal(html.match(/End now/g)?.length, 1);
	});

	test('someone who may not run SQL reads why, and gets no box', () => {
		const html = draw({}, { overview: null, refused: true, message: 'forbidden' });
		assert.match(text(html), /Only owners and admins of the project can run SQL\./);
		assert.doesNotMatch(html, /<textarea/);
	});

	test('a result names every column, shows NULL apart from empty text, and never draws a value as HTML', () => {
		const html = render(SqlResultTable as never, { props: { title: 'Result', result: { columns: ['id', 'note'], rows: [['1', '<img src=x>'], [null, '']] }, statement: { row_count: 2, cut: true, affected: null, ms: 12 } } as never }).body;
		assert.match(text(html), /2 rows, 12 ms/);
		assert.match(text(html), /Not every row is shown/);
		assert.match(html, /data-label="note"/);
		assert.match(html, />NULL</);
		assert.doesNotMatch(html, /<img/);
	});

	test('a failed run says why, what Postgres said and where', () => {
		const failed = parseSqlOutcome(outcome({ state: 'failed', sql: 'select 1;\nselect x', reason: { code: 'sql', msg: 'Postgres refused a statement' }, error: { code: '42703', message: 'column "x" does not exist', statement: 2, position: 18 }, results: [] }));
		const html = text(render(SqlRunState as never, { props: { run: failed } as never }).body);
		assert.match(html, /Failed Postgres refused a statement column "x" does not exist \(42703\) Statement 2, line 2/);
	});
});

describe('the approval page', () => {
	const request = {
		sql: '', run: null, request_id: HANDLE, project_id: PROJECT.id, kind: 'access', database: 'shop', state: 'pending', code: 'ABCD-EFGH', reason: 'why', created_at: AT, expires_at: AT, until: null, ended_at: null,
		project_name: 'Lab', org_name: 'Acme', login: { which: 'read', ref: 'app.READ', privileged: false }, blocked: '', minutes: 30, client: { name: 'Claude', connected_at: AT, last_used_at: null, new: false }
	};

	const at = (id: string) => fakeEvent({ url: `http://console.example/sql/${id}`, session: TOKEN, params: { id }, user: USER }).event as never;

	test('fails closed on anything unexpected', () => {
		assert.ok(parseSqlRequest(request));
		assert.equal(parseSqlRequest({ ...request, state: 'withdrawn' })?.state, 'withdrawn');
		for (const bad of [{ kind: 'change' }, { sql: 'select 1' }, { kind: 'other' }, { run: {} }, { state: 'approved' }, { code: 'x' }, { login: null }, { database: 'Shop' }, { client: null }, { blocked: undefined }, { minutes: 0 }]) {
			assert.equal(parseSqlRequest({ ...request, ...bad }), null, JSON.stringify(bad));
		}
	});

	test('a change comes with its statements and what became of them', () => {
		const change = { ...request, kind: 'change', sql: 'delete from a', state: 'approved', run: run({ kind: 'change' }) };
		assert.equal(parseSqlRequest(change)?.run?.kind, 'change');
		assert.equal(parseSqlRequest({ ...change, run: null })?.sql, 'delete from a');
	});

	test('the load reads the request once, and an unknown one is missing', async () => {
		const id = 'A'.repeat(43);
		const calls = installFetch(() => envelope(request));
		assert.equal((await load(at(id))).view, 'form');
		assert.deepEqual(calls.map((call) => call.url.pathname), [`/v1/sql-requests/${id}/page`]);
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		assert.equal((await load(at(id))).view, 'missing');
		assert.equal((await load(at('x'))).view, 'invalid');
	});
});
