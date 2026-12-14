import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import type { ProjectServiceRow } from '../src/lib/api-types.ts';
import { serviceDomId } from '../src/lib/host-view.ts';
import { copyHost, copyRow, renderCopies } from './copies.ts';
import { PROJECT } from './harness.ts';

const HOST_ID = '00000000-0000-4000-8000-0000000000aa';
const SHARED_ID = '00000000-0000-4000-8000-0000000000ab';
const VIEW_ID = '00000000-0000-4000-8000-0000000000ac';
const OWNED = '00000000-0000-4000-8000-0000000000b1';
const PRESENT = '00000000-0000-4000-8000-0000000000b4';
const GONE = '2026-10-15T14:00:00Z';

function row(id: string, goneAt: string | null, status: 'up' | 'down', entry: string): ProjectServiceRow {
	return copyRow({
		id,
		name: entry,
		kind: 'process',
		ports: [80],
		health: { status, last_checked_at: null, latency_ms: 1, source: null },
		last_seen_at: GONE,
		gone_at: goneAt,
		display_name: null,
		owner_user: null,
		catalog_entry: entry,
		container_name: null
	});
}

function decode(value: string): string {
	return value.replaceAll('&amp;', '&').replaceAll('&quot;', '"').replaceAll('&#39;', "'");
}

function textOf(html: string): string {
	return decode(html)
		.replace(/<[^>]+>/g, ' ')
		.replace(/\s+/g, ' ')
		.trim();
}

function renderServices(url: string, rows: ProjectServiceRow[], hosts = [copyHost()]): string {
	return decode(renderCopies({ rows, url, hosts }));
}

function rowText(html: string, id: string): string {
	const marker = `id="${serviceDomId(id)}"`;
	const start = html.indexOf(marker);
	assert.ok(start >= 0, marker);
	const end = html.indexOf('</tr>', start);
	assert.ok(end > start);
	return textOf(html.slice(start, end));
}

function triggerText(html: string, id: string): string {
	const marker = `id="${id}"`;
	const at = html.indexOf(marker);
	assert.ok(at >= 0, id);
	const start = html.lastIndexOf('<button', at);
	const end = html.indexOf('</button>', at);
	assert.ok(start >= 0 && end > start);
	return textOf(html.slice(start, end));
}

test('a stopped copy stays under its entry and says Stopped; a live one with health down says Unhealthy', () => {
	const url = `http://console.example/projects/${PROJECT.id}?tab=catalog`;
	const html = renderServices(url, [row(OWNED, GONE, 'up', 'api'), row(PRESENT, null, 'down', 'web')]);
	const owned = rowText(html, OWNED);
	const present = rowText(html, PRESENT);
	assert.equal(owned.split(' ').includes('Stopped'), true);
	assert.equal(owned.split(' ').includes('Running'), false);
	assert.equal(html.slice(html.indexOf(serviceDomId(OWNED)), html.indexOf('</tr>', html.indexOf(serviceDomId(OWNED)))).includes('text-status-offline'), true);
	assert.equal(present.split(' ').includes('Unhealthy'), true);
	assert.equal(present.split(' ').includes('Stopped'), false);
});

test('there is no Show select and no discovered listeners link', () => {
	const source = readFileSync(new URL('../src/routes/projects/[id]/CatalogSection.svelte', import.meta.url), 'utf8');
	assert.equal(source.includes('services-show'), false);
	assert.equal(source.includes('discovered'), false);
	const html = renderServices(`http://console.example/projects/${PROJECT.id}?tab=catalog`, []);
	assert.equal(html.includes('Show discovered listeners'), false);
	assert.equal(html.includes('No catalog entries.'), true);
});

test('the host select lists hosts with deploy access and writes catalog.host', () => {
	const source = readFileSync(new URL('../src/routes/projects/[id]/CatalogSection.svelte', import.meta.url), 'utf8');
	assert.equal(source.includes('<select'), false);
	assert.match(source, /id="catalog-host"/);
	assert.match(source, /<Select\.Value[^>]*>\{hostLabel\}<\/Select\.Value>/);
	// A filter bar field (a bottom sheet below sm); a change writes `catalog.host` in place, with no form.
	assert.match(source, /\{#snippet fields\(\)\}/);
	assert.match(source, /table\.values\.host = value === 'all' \? '' : value/);

	const hosts = [
		copyHost(),
		copyHost({ id: SHARED_ID, name: 'hk', access_level: 'deploy' }),
		copyHost({ id: VIEW_ID, name: 'peek', access_level: 'metrics' })
	];
	const base = `http://console.example/projects/${PROJECT.id}?tab=catalog&catalog.q=api&catalog.sort=name&catalog.page=2`;
	const html = renderServices(`${base}&catalog.host=${HOST_ID}`, [row(PRESENT, null, 'up', 'api')], hosts);
	assert.equal(triggerText(html, 'catalog-host'), 'pi1');
	assert.equal(html.includes('method="GET"'), false);

	const all = renderServices(base, [row(PRESENT, null, 'up', 'api')], hosts);
	assert.equal(triggerText(all, 'catalog-host'), 'All hosts');
	// A host the project cannot deploy to is not a choice: it is ignored with a notice.
	const peek = renderServices(`${base}&catalog.host=${VIEW_ID}`, [row(PRESENT, null, 'up', 'api')], hosts);
	assert.equal(triggerText(peek, 'catalog-host'), 'All hosts');
	assert.match(peek, /That host is not available for this project\./);
});

