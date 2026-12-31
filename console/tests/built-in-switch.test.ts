import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import type { BuiltInSwitches, Project } from '../src/lib/api-types.ts';
import type { Database } from '../src/lib/database-shape.ts';
import { parseJob, type Job } from '../src/lib/jobs.ts';
import { parseProject } from '../src/lib/shape.ts';
import DatabasesSection from '../src/routes/projects/[id]/DatabasesSection.svelte';
import { copyRow, entryDetail, entryRowOf, renderCopies } from './copies.ts';
import { PROJECT } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// Deploybot's built-in services off for one project (docs/spec-builtin-switch.md).

const ON = { on: true, off_at: null, off_by: '' };
const OFF = { on: false, off_at: '2026-12-31T01:20:00Z', off_by: 'Ada' };
const all = (overrides: Partial<BuiltInSwitches> = {}): BuiltInSwitches => ({ database_jobs: ON, file_copy: ON, web: ON, ...overrides });
const project = (built_in: BuiltInSwitches | null): Project => ({ ...(PROJECT as unknown as Project), name: 'Shop', built_in });
const DB = 'built-in:database-jobs';
const text = (html: string) => html.replace(/<!--.*?-->/gs, '');
/** The attribute, not a class such as `disabled:opacity-50`. */
const DISABLED = /\sdisabled(=""|[\s>])/;
const JOB: Job = {
	kind: 'backup', project_id: PROJECT.id, name: 'main', from: '', mode: null, host: null, to_host: null, state: 'succeeded', wait: null, reason: null,
	created_at: '2026-12-30T17:00:00Z', started_at: null, finished_at: '2026-12-30T17:01:00Z', bytes: 1, next_run_at: null, off: true
};

test('a project read keeps the three switches, or none', () => {
	const base = PROJECT as unknown as Record<string, unknown>;
	const read = (built_in: unknown) => parseProject({ ...base, built_in })?.built_in;
	assert.deepEqual(read({ database_jobs: { on: false, off_at: OFF.off_at, off_by: 'Ada' }, file_copy: { on: true, off_at: null }, web: { on: true, off_at: null } }), all({ database_jobs: OFF }));
	for (const odd of [undefined, null, 'on', {}, { database_jobs: ON, web: ON }, { ...all(), web: { on: 'yes' } }]) assert.equal(read(odd), null);
	assert.equal(parseJob({ ...JOB, off: undefined })?.off, false);
	assert.equal(parseJob(JOB)?.off, true);
});

describe('Catalog & services', () => {
	const page = (built_in: BuiltInSwitches | null, props: Record<string, unknown> = {}) =>
		renderCopies({ rows: [copyRow()], builtInHosts: [], jobs: [JOB], canAdmin: true, project: project(built_in), initialOpen: [DB], ...props });

	test('each entry has one switch, for owners and admins of the project', () => {
		const html = page(all());
		for (const [id, name] of [['web-server', 'Web server'], ['database-jobs', 'Database jobs'], ['file-copy', 'File copy']]) {
			assert.match(entryRowOf(html, `built-in:${id}`), new RegExp(`aria-label="Turn off ${name} for this project"`));
		}
		assert.doesNotMatch(page(all(), { canAdmin: false }), /Turn off/);
		assert.doesNotMatch(page(null), /Turn off/);
	});

	test('off: the state in place of the counts, who did it, and Turn on; the others stay', () => {
		const html = page(all({ database_jobs: OFF }));
		const row = entryRowOf(html, DB);
		assert.match(row, /Off for this project/);
		assert.doesNotMatch(row, /1 done/);
		assert.match(row, /aria-label="Turn on Database jobs for this project"/);
		assert.match(entryRowOf(html, 'built-in:file-copy'), /aria-label="Turn off File copy/);
		const body = text(entryDetail(html, DB).body);
		assert.match(body, /Turned off by Ada on/);
		assert.doesNotMatch(body, /Only when you ask/);
		const viewer = page(all({ database_jobs: OFF }), { canAdmin: false });
		assert.match(entryRowOf(viewer, DB), /Off for this project/);
		assert.doesNotMatch(viewer, /Turn on/);
	});
});

describe('the Databases tab', () => {
	const run = { id: '00000000-0000-4000-8000-0000000000c1', kind: 'backup', reason_names: [], source_at: null, checking: false, services: [], trigger: 'schedule', state: 'succeeded', wait: null, reason: null, error_code: '', created_at: '2026-12-30T17:00:00Z', finished_at: '2026-12-30T17:01:00Z', stored: true, left_out: [] };
	const database = {
		name: 'main', host_id: '00000000-0000-4000-8000-0000000000aa', host_name: 'pi1', url_ref: 'app.DATABASE_URL', read_url_ref: '', network: 'project', networks: [], schemas: ['public'],
		schedule: { every: 'daily', at: '03:00', day: '' }, keep: { hourly_days: 2, daily_days: 31 }, test: 'weekly', next_run_at: null, last_run: run, last_good: run, last_test: null, last_restore: null,
		missing: []
	} as unknown as Database;
	const tab = (built_in: BuiltInSwitches | null) => {
		setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=databases`);
		return render(DatabasesSection, {
			props: { databases: [database, { ...database, name: 'other' }], canAdmin: true, canOrgAdmin: true, hosts: [], envSets: [], project: { ...project(built_in), org_id: null } }
		}).body;
	};
	const button = (html: string, label: string) => html.match(new RegExp(`<button[^>]*aria-label="${label}"[^>]*>`))?.[0] ?? '';

	test('off: a notice with Turn on, and nothing starts', () => {
		const html = text(tab(all({ database_jobs: OFF })));
		assert.match(html, /Backups are off for this project/);
		assert.match(html, /Turned off by Ada on/);
		assert.match(html, /aria-label="Turn on Database jobs for this project"/);
		for (const label of ['Back up main now', 'Test a restore of main now', 'Restore the newest backup of main']) assert.match(button(html, label), DISABLED, label);
		assert.doesNotMatch(html, /Move/);
	});

	test('on: no notice', () => {
		for (const state of [all(), null]) {
			const html = tab(state);
			assert.doesNotMatch(html, /Backups are off/);
			assert.doesNotMatch(button(html, 'Back up main now'), DISABLED);
		}
	});
});
