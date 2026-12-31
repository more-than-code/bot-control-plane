import assert from 'node:assert/strict';
import { after, describe, test } from 'node:test';
import { render } from 'svelte/server';
import { builtInInsideFound, hostJobsRows, jobsSummary, projectJobsRows } from '../src/lib/built-in.ts';
import { load as hostLoad } from '../src/lib/host-page.ts';
import { i18n } from '../src/lib/i18n.ts';
import { jobCounts, jobOnRequest, jobSize, jobWhy, mainJob, parseJob, parseJobs, type Job } from '../src/lib/jobs.ts';
import { load as projectLoad } from '../src/lib/project-page.ts';
import HostPage from '../src/routes/hosts/[id]/+page.svelte';
import { copyHost, copyRow, entryDetail, entryRowOf, renderCopies } from './copies.ts';
import { envelope, fakeEvent, installFetch, ORG, PROJECT, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const DB = 'built-in:database-jobs';
const COPY = 'built-in:file-copy';
const HOST = copyHost();
const HERE = { id: HOST.id, name: HOST.name };
const THERE = { id: '00000000-0000-4000-8000-0000000000ab', name: 'pi2' };

function job(overrides: Partial<Job> = {}): Job {
	return {
		kind: 'backup', project_id: PROJECT.id, name: 'main', from: '', mode: null, host: HERE, to_host: null, state: 'succeeded', wait: null, reason: null,
		created_at: '2026-12-30T17:00:00Z', started_at: '2026-12-30T17:00:01Z', finished_at: '2026-12-30T17:01:00Z', bytes: 84_000_000, next_run_at: '2026-12-31T17:00:00Z', off: false,
		...overrides
	};
}
const never = { state: 'never', created_at: null, started_at: null, finished_at: null, bytes: 0, next_run_at: null } as const;
const copy = (overrides: Partial<Job> = {}) => job({ kind: 'copy', name: 'uploads', mode: 'final', to_host: THERE, bytes: 0, next_run_at: null, ...overrides });
const failed = job({ kind: 'test', state: 'failed', bytes: 0, reason: { code: 'x', msg: 'The backup could not be read.' } });

describe('reading a job', () => {
	test('a job of the contract is read as it is', () => {
		assert.deepEqual(parseJob(job()), job());
		assert.deepEqual(parseJob(copy({ host: null })), copy({ host: null }));
	});

	test('anything else is refused', () => {
		for (const bad of [null, {}, { ...job(), kind: 'sql' }, { ...job(), state: 'odd' }, { ...job(), project_id: 'x' }, { ...job(), host: { id: 'x', name: 'pi1' } }, { ...job(), bytes: -1 }, { ...job(), next_run_at: 'soon' }]) {
			assert.equal(parseJob(bad), null, JSON.stringify(bad));
		}
		assert.equal(parseJobs({ code: 'ok' }), null);
	});
});

describe('what a job says', () => {
	test('a reason shows only while it counts, and a size only for a good backup', () => {
		assert.equal(jobWhy(failed), 'The backup could not be read.');
		assert.equal(jobWhy(job({ state: 'queued', wait: { code: 'host_offline', msg: 'The host is offline.' } })), 'The host is offline.');
		assert.equal(jobWhy(job({ wait: { code: 'host_offline', msg: 'The host is offline.' } })), '');
		assert.equal(jobSize(job()), '84 MB');
		assert.equal(jobSize(job({ state: 'failed' })), '');
	});

	test('without a next run it runs on request, but not a backup that is running now', () => {
		assert.equal(jobOnRequest(job()), false);
		assert.equal(jobOnRequest(job({ next_run_at: null })), true);
		assert.equal(jobOnRequest(job({ state: 'running', next_run_at: null })), false);
		assert.equal(jobOnRequest(copy({ state: 'running' })), true);
	});

	test('the main one is running, else failed, else the newest', () => {
		const old = job({ kind: 'restore', finished_at: '2026-12-01T00:00:00Z' });
		const running = job({ state: 'running', finished_at: null });
		assert.equal(mainJob([old, failed, running]), running);
		assert.equal(mainJob([old, job(), failed]), failed);
		assert.deepEqual(mainJob([old, job()]), job());
		assert.equal(mainJob([]), null);
	});

	test('counts come worst first, and leave out what never ran unless nothing did', () => {
		assert.deepEqual(jobCounts([job(), failed, job(never)]).map((count) => count.text), ['1 failed', '1 done']);
		assert.deepEqual(jobCounts([job(never)]).map((count) => count.text), ['Never run']);
	});
});

describe('the rows', () => {
	test('a project always has both, also with nothing in them', () => {
		const rows = projectJobsRows(PROJECT.id, []);
		assert.deepEqual(rows.map((row) => row.id), [DB, COPY]);
		assert.deepEqual(rows.flatMap(jobsSummary).map((count) => count.text), ['Not set up', 'Never run']);
		assert.deepEqual(projectJobsRows(PROJECT.id, null).flatMap(jobsSummary).map((count) => count.text), ['No status', 'No status']);
	});

	test('with a host chosen: what ran there, a copy on both of its hosts', () => {
		const ids = (host: string) => projectJobsRows(PROJECT.id, [job(), copy()], host).map((row) => row.id);
		assert.deepEqual(ids(HERE.id), [DB, COPY]);
		assert.deepEqual(ids(THERE.id), [COPY]);
	});

	test('a host has one for each project and kind', () => {
		const other = job({ project_id: '00000000-0000-4000-8000-0000000000cd' });
		assert.equal(hostJobsRows([job(), failed, copy(), other]).length, 3);
		assert.deepEqual(hostJobsRows([]), []);
	});

	test('a search for a database or a volume opens its entry', () => {
		const [db, files] = projectJobsRows(PROJECT.id, [job(), copy()]);
		assert.equal(builtInInsideFound(db, 'main'), true);
		assert.equal(builtInInsideFound(files, 'uploads'), true);
		assert.equal(builtInInsideFound(files, 'main'), false);
	});
});

describe('Catalog & services', () => {
	const page = (props: Record<string, unknown> = {}) => renderCopies({ rows: [copyRow()], builtInHosts: [HOST], jobs: [job(), failed, copy()], initialOpen: [DB, COPY], ...props });

	test('shows how each job went, why it failed, and offers nothing to start or stop', () => {
		const html = page();
		assert.match(entryRowOf(html, DB), /1 failed/);
		const detail = entryDetail(html, DB).body;
		for (const text of [/Backup · main/, /84 MB/, /The backup could not be read\./, /Never run/, /Only when you ask/]) assert.match(detail, text);
		const lines = detail.slice(detail.indexOf('data-built-in-lines='), detail.indexOf('</table>'));
		assert.match(lines, /data-job="move"/);
		assert.doesNotMatch(lines, /<button/);
		const files = entryDetail(html, COPY).body;
		assert.match(files, /uploads/);
		assert.match(files, new RegExp(`/hosts/${THERE.id}`));
	});

	test('only a project admin is asked to set up backups; everyone can open Databases', () => {
		const link = new RegExp(`href="/projects/${PROJECT.id}\\?tab=databases"`);
		assert.match(entryRowOf(page({ jobs: [], canAdmin: true }), DB), /Set up backups/);
		const member = entryRowOf(page({ jobs: [], canAdmin: false }), DB);
		assert.doesNotMatch(member, /Set up backups/);
		assert.match(member, link);
	});

	test('jobs that could not be read say so', () => {
		assert.match(entryDetail(page({ jobs: null }), DB).body, /could not be read/);
	});

	test('the demo has no built-in entries', () => {
		assert.doesNotMatch(page({ builtInHosts: null }), /database-jobs/);
	});
});

describe('the pages read the jobs', { concurrency: false }, () => {
	const originalFetch = globalThis.fetch;
	after(() => {
		globalThis.fetch = originalFetch;
	});

	const list = (items: unknown[]) => envelope({ items, next_cursor: null });

	test('a project reads them on Catalog & services only, and a failed read keeps the page', async () => {
		const load = async (tab: string, jobs: Response) => {
			const calls = installFetch((call) => {
				const path = call.url.pathname;
				if (path === `/v1/projects/${PROJECT.id}`) return envelope(PROJECT);
				if (path === `/v1/projects/${PROJECT.id}/jobs`) return jobs;
				return list([]);
			});
			const url = `http://console.example/projects/${PROJECT.id}?tab=${tab}`;
			const data = (await projectLoad(fakeEvent({ url, session: TOKEN, user: USER, projects: [PROJECT], params: { id: PROJECT.id } }).event as never)) as { jobs: Job[] | null; catalogMessage: string | null };
			return { data, asked: calls.some((call) => call.url.pathname.endsWith('/jobs')) };
		};
		const read = await load('catalog', list([job()]));
		assert.deepEqual(read.data.jobs, [job()]);
		const down = await load('catalog', envelope(null, 503, 'unavailable', 'down'));
		assert.equal(down.data.jobs, null);
		assert.equal(down.data.catalogMessage, null);
		assert.equal((await load('hosts', list([job()]))).asked, false);
	});

	async function hostTab(jobs: Response) {
		const host = copyHost({ org_id: ORG.id });
		const url = `http://console.example/hosts/${host.id}?tab=services`;
		installFetch((call) => {
			const path = call.url.pathname;
			if (path === `/v1/hosts/${host.id}`) return envelope(host);
			if (path === `/v1/hosts/${host.id}/services`) return list([]);
			if (path === `/v1/hosts/${host.id}/jobs`) return jobs;
			if (path === `/v1/orgs/${ORG.id}/projects`) return list([PROJECT]);
			return envelope(null, 503, 'unavailable', 'down');
		});
		const data = await hostLoad(fakeEvent({ url, session: TOKEN, user: USER, orgs: [ORG], projects: [], params: { id: host.id } }).event as never);
		setPageUrl(url);
		return render(HostPage, { props: { data: data as never, form: null } }).body;
	}

	test('a host lists them with their project, the main one first in line, and counts them', async () => {
		const html = await hostTab(list([job(), failed, copy()]));
		assert.match(html, /data-built-in="database-jobs"/);
		assert.match(html, /data-built-in="file-copy"/);
		assert.match(html, new RegExp(`href="/projects/${PROJECT.id}\\?tab=catalog"`));
		assert.match(html, /Restore test ·/);
		assert.match(html, /2 built-in/);
	});

	test('a host says when they could not be read', async () => {
		assert.match(await hostTab(envelope(null, 503, 'unavailable', 'down')), /jobs could not be read/);
	});
});

test('their names follow the language', async () => {
	try {
		await i18n.setLocale('zh-TW');
		assert.match(jobCounts([job()])[0].text, /\p{Script=Han}/u);
	} finally {
		await i18n.setLocale('en');
	}
});
