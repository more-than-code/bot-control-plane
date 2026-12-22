import assert from 'node:assert/strict';
import { test } from 'node:test';
import { render } from 'svelte/server';
import type { CatalogEntry, ImageSpec } from '../src/lib/api-types.ts';
import { catalogKindOptions, catalogKindInfo } from '../src/lib/catalog.ts';
import { forcePhone } from '@more-than-code/product-kit-web';
import CatalogSection from '../src/routes/projects/[id]/CatalogSection.svelte';
import { entryRowOf } from './copies.ts';
import { PROJECT, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const HASH = 'ab'.repeat(32);
const PROGRAM_TIP = 'A program on the host, run as a systemd unit: Run, Stop, Restart, Logs.';
const SERVICE_TIP = 'A long-running container: Deploy creates it from the image; it can have a health check.';
const JOB_TIP = 'A container that runs once to completion: Deploy runs the job.';

function imageSpec(kind: 'service' | 'job'): ImageSpec {
	return {
		kind,
		image: 'ghcr.io/acme/web:1',
		command: null,
		entrypoint: null,
		ports: [],
		env: {},
		env_sets: [],
		secret_env: {},
		volumes: [],
		files: [],
		restart: kind === 'job' ? 'no' : 'unless-stopped',
		user: 'app',
		healthy_after_sec: 30,
		memory_mb: null,
		timeout_sec: 600,
		healthcheck: null,
		logging: null,
		health_policy: null
	};
}

function base(id: string, name: string, command: string) {
	return {
		id: `00000000-0000-4000-8000-0000000000${id}`,
		project_id: PROJECT.id,
		name,
		spec_hash: HASH,
		command_display: command,
		created_by: USER.id,
		created_at: '2026-10-14T00:00:00Z',
		updated_at: '2026-10-14T00:00:00Z',
		my_actions: [] as never[]
	};
}

function image(id: string, name: string, kind: 'service' | 'job'): CatalogEntry {
	return { ...base(id, name, 'ghcr.io/acme/web:1'), kind: 'image', spec: imageSpec(kind) };
}

function program(id: string, name: string): CatalogEntry {
	return {
		...base(id, name, 'npm run dev'),
		kind: 'program',
		spec: { dir: '/srv/app', exec: 'npm', args: ['run', 'dev'], shell: false, run_as: 'joe', env: {}, env_sets: [], secret_env: {}, port: 3031, restart: 'on-failure' }
	};
}

function unknownImage(id: string, name: string): CatalogEntry {
	return { ...base(id, name, 'ghcr.io/acme/web:1'), kind: 'image', spec: { ...imageSpec('service'), kind: 'cron' as never } };
}

// Names avoid the words program, service and job so a kind search only matches the label.
const ENTRIES = [
	image('c1', 'alpha', 'job'),
	program('c2', 'bravo'),
	image('c3', 'charlie', 'service'),
	program('c4', 'delta'),
	unknownImage('c5', 'echo')
];
const ALL = ['alpha', 'bravo', 'charlie', 'delta', 'echo'];
/** Sortable columns and their header index; the arrow (0), Services (4) and Actions (6) are not sortable. */
const SORTABLE = [
	['name', 'Name', 1],
	['kind', 'Kind', 2],
	['command', 'Command', 3],
	['last_deployed', 'Last deployed', 5]
] as const;

function section(query = ''): string {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=catalog${query}`);
	return decode(
		render(CatalogSection, {
			props: { canOwner: false, entries: ENTRIES, omitted: 0, truncated: false, message: null, hosts: [], members: [] }
		}).body
	);
}

function decode(html: string): string {
	return html.replaceAll('&amp;', '&').replaceAll('&#39;', "'").replaceAll('&quot;', '"');
}

function tbody(html: string): string {
	const start = html.indexOf('<tbody');
	assert.ok(start >= 0, 'table body rendered');
	return html.slice(start, html.indexOf('</tbody>', start));
}

/** Entry names in table order (the Name cell of each entry row). */
function rowNames(html: string): string[] {
	return [...tbody(html).matchAll(/data-entry="([^"]+)"/g)].map((match) => match[1]);
}

/** Header cells: [attributes, inner HTML]. */
function headers(html: string): Array<[string, string]> {
	return [...html.matchAll(/<th(?=[\s>])([^>]*)>([\s\S]*?)<\/th>/g)].map((match) => [match[1], match[2]]);
}

function classOf(attrs: string): string {
	return attrs.match(/class="([^"]*)"/)?.[1] ?? '';
}

/** The Kind select's trigger text. */
function kindShown(html: string): string {
	const at = html.indexOf('id="catalog-kind"');
	const value = html.slice(at).match(/data-select-value="">([\s\S]*?)<\/span>/)?.[1] ?? '';
	return value.replace(/<[^>]+>/g, '').trim();
}

test('catalog kind labels: program, image service, image job, and an unknown value', () => {
	assert.deepEqual(catalogKindInfo(program('a1', 'a')), { kind: 'program', label: 'Program', tip: PROGRAM_TIP, order: 0 });
	assert.deepEqual(catalogKindInfo(image('a2', 'b', 'service')), { kind: 'service', label: 'Service', tip: SERVICE_TIP, order: 1 });
	assert.deepEqual(catalogKindInfo(image('a3', 'c', 'job')), { kind: 'job', label: 'Job', tip: JOB_TIP, order: 2 });
	assert.deepEqual(catalogKindInfo({ kind: 'widget' }), { kind: 'widget', label: 'widget', tip: '', order: 3 });
	assert.deepEqual(catalogKindInfo({ kind: 'image', spec: { kind: 'cron' } }), { kind: 'cron', label: 'cron', tip: '', order: 3 });
	assert.equal(catalogKindInfo({ kind: 'constructor' }).label, 'constructor');
	assert.deepEqual(catalogKindOptions(), [
		{ value: 'program', label: 'Programs' },
		{ value: 'service', label: 'Services' },
		{ value: 'job', label: 'Jobs' }
	]);
});

test('catalog has a Kind column after Name with a badge, tooltip and accessible description', () => {
	const html = section();
	const heads = headers(html);
	assert.equal(heads.length, 7);
	// The arrow column comes first (its label is for screen readers only).
	assert.match(heads[0][1], /<span class="sr-only">/);
	assert.match(heads[1][1], /Name/);
	assert.match(heads[2][1], /Kind/);
	assert.match(heads[3][1], /Command/);
	for (const [label, tip] of [
		['Program', PROGRAM_TIP],
		['Service', SERVICE_TIP],
		['Job', JOB_TIP]
	]) {
		assert.ok(html.includes(`title="${tip}"`), `${label} title`);
		assert.ok(html.includes(`<span aria-hidden="true">${label}</span><span class="sr-only">${label}: ${tip}</span>`), `${label} accessible text`);
	}
	assert.equal((html.match(/data-kind="program"/g) ?? []).length, 2);
	assert.equal((html.match(/data-kind="service"/g) ?? []).length, 1);
	assert.equal((html.match(/data-kind="job"/g) ?? []).length, 1);
	// An unknown kind shows as returned, with no tooltip and no description.
	const unknown = html.match(/<span data-kind="cron">[\s\S]*?<\/td>/)?.[0];
	assert.ok(unknown, 'unknown kind cell');
	assert.doesNotMatch(unknown, /title=|sr-only/);
	assert.match(unknown, />cron</);
	assert.match(html, /placeholder="Search name, kind, command, host or label"/);
});

test('catalog Kind sorts Program, Service, Job, unknown, then by name', () => {
	assert.deepEqual(rowNames(section('&catalog.sort=kind&catalog.dir=asc')), ['bravo', 'delta', 'charlie', 'alpha', 'echo']);
	assert.deepEqual(rowNames(section('&catalog.sort=kind&catalog.dir=desc')), ['echo', 'alpha', 'charlie', 'delta', 'bravo']);
});

test('catalog search matches the kind label, name and command, case-insensitively', () => {
	assert.deepEqual(rowNames(section('&catalog.q=job')), ['alpha']);
	assert.deepEqual(rowNames(section('&catalog.q=JOB')), ['alpha']);
	assert.deepEqual(rowNames(section('&catalog.q=program')), ['bravo', 'delta']);
	assert.deepEqual(rowNames(section('&catalog.q=service')), ['charlie']);
	assert.deepEqual(rowNames(section('&catalog.q=Delta')), ['delta']);
	assert.deepEqual(rowNames(section('&catalog.q=npm')), ['bravo', 'delta']);
	assert.deepEqual(rowNames(section('&catalog.q=cron')), ['echo']);
});

test('catalog Kind filter: the select shows and writes catalog.kind; an unknown value is no filter', () => {
	const plain = section();
	assert.equal(kindShown(plain), 'All kinds');
	assert.deepEqual(rowNames(plain), ALL);
	assert.match(plain, /role="status"[^>]*>5 of 5</);

	const jobs = section('&catalog.kind=job');
	assert.deepEqual(rowNames(jobs), ['alpha']);
	assert.equal(kindShown(jobs), 'Jobs');
	assert.match(jobs, /role="status"[^>]*>1 of 5</);

	// Each option excludes the unknown kind; an unrecognised value shows every row.
	assert.deepEqual(rowNames(section('&catalog.kind=program')), ['bravo', 'delta']);
	assert.deepEqual(rowNames(section('&catalog.kind=service')), ['charlie']);
	const unknown = section('&catalog.kind=cron');
	assert.deepEqual(rowNames(unknown), ALL);
	assert.equal(kindShown(unknown), 'All kinds');
});

test('the Kind filter works with sort and search', () => {
	assert.deepEqual(rowNames(section('&catalog.kind=program&catalog.sort=name&catalog.dir=desc')), ['delta', 'bravo']);
	assert.deepEqual(rowNames(section('&catalog.kind=program&catalog.q=delta')), ['delta']);
});

test('zero matches with a filter or search say so; an empty catalog says it has no entries', () => {
	const none = section('&catalog.kind=job&catalog.q=bravo');
	assert.match(none, /data-slot="data-table-empty"[^>]*>(?:<!--[^>]*-->|\s)*No entries match this search or filter\./);
	assert.doesNotMatch(none, /No catalog entries\./);
	assert.match(section('&catalog.q=zzz'), /No entries match this search or filter\./);

	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=catalog`);
	const empty = render(CatalogSection, {
		props: { canOwner: false, entries: [], omitted: 0, truncated: false, message: null, hosts: [], members: [] }
	}).body;
	assert.match(empty, /No catalog entries\./);
	assert.doesNotMatch(empty, /<table/);
});

test('every sortable header shows aria-sort and its aria-hidden icon in asc and desc', () => {
	const unsorted = headers(section());
	for (const [, label, index] of SORTABLE) {
		const [attrs, inner] = unsorted[index];
		assert.match(attrs, /aria-sort="none"/, label);
		assert.match(inner, new RegExp(`<button[^>]*>(?:<!--[^>]*-->)*${label}`));
		assert.match(inner, /<svg[^>]*aria-hidden="true"[^>]*data-sort-icon="none"/, label);
	}
	for (const index of [0, 4, 6]) {
		assert.doesNotMatch(unsorted[index][1], /<button|data-sort-icon/);
		assert.equal(unsorted[index][0].includes('aria-sort'), false);
	}

	for (const dir of ['asc', 'desc'] as const) {
		for (const [key, activeLabel, activeIndex] of SORTABLE) {
			const heads = headers(section(`&catalog.sort=${key}&catalog.dir=${dir}`));
			for (const [, , index] of SORTABLE) {
				const [attrs, inner] = heads[index];
				if (index === activeIndex) {
					assert.match(attrs, new RegExp(`aria-sort="${dir === 'asc' ? 'ascending' : 'descending'}"`), `${activeLabel} ${dir}`);
					assert.match(inner, new RegExp(`data-sort-icon="${dir}"`));
				} else {
					assert.match(attrs, /aria-sort="none"/);
					assert.match(inner, /data-sort-icon="none"/);
				}
			}
		}
	}
});

test('Kind, Command, Services and Last deployed are hidden below sm on the header and every entry cell', () => {
	const html = section();
	const heads = headers(html).map(([attrs]) => classOf(attrs));
	const hidden = new Set([2, 3, 4, 5]);
	for (const [index, cls] of heads.entries()) {
		if (hidden.has(index)) assert.match(cls, /(^|\s)max-sm:hidden(\s|$)/, `th ${index}`);
		else assert.doesNotMatch(cls, /max-sm:hidden/, `th ${index}`);
	}
	assert.doesNotMatch(html, /max-sm:sr-only/);
	const rows = ALL.map((name) => entryRowOf(html, name));
	assert.equal(rows.length, 5);
	for (const row of rows) {
		const cells = [...row.matchAll(/<td\b([^>]*)>/g)].map((match) => classOf(match[1]));
		assert.equal(cells.length, 7);
		for (const [index, cls] of cells.entries()) {
			if (hidden.has(index)) assert.match(cls, /(^|\s)max-sm:hidden(\s|$)/, `td ${index}`);
			else assert.doesNotMatch(cls, /max-sm:hidden/, `td ${index}`);
		}
	}
	// Below sm the Name cell is bounded, so its command line truncates instead of widening the table.
	assert.match(html, /<td[^>]*class="[^"]*p-2 align-middle max-sm:w-full max-sm:max-w-0"/);
	// Below sm the Name cell carries the kind and the muted command instead.
	assert.match(html, /data-phone-kind/);
	// The command is cut to one line; on a phone a tap shows it in full (spec-console-phone rule 8).
	forcePhone(true);
	const small = section();
	forcePhone(null);
	const cut = /<div class="min-w-0 sm:hidden" data-phone-command="">(?:<!--[^>]*-->)*<span[^>]*data-cut-text-box[^>]*>(?:<!--[^>]*-->)*(<button[^>]*>)/.exec(small)?.[1] ?? '';
	assert.match(cut, /data-cut-text/);
	assert.match(cut, /class="[^"]*\btruncate\b[^"]*"/);
	assert.match(cut, /aria-expanded="false"/);
	// The actions are fixed icon slots, four from sm up; below sm only the 44 px ⋯ menu.
	const fieldset = /<fieldset[^>]*class="([^"]*)"/.exec(html)?.[1] ?? '';
	assert.match(fieldset, /(^|\s)grid(\s|$)/);
	assert.match(fieldset, /(^|\s)grid-cols-\[repeat\(4,1\.75rem\)\](\s|$)/);
	assert.match(fieldset, /(^|\s)max-sm:grid-cols-\[2\.75rem\](\s|$)/);
});
