// The time range buttons above a host's charts (DD wzr5): a tap shows at once, and no re-read drops it.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import LineChart from '../src/lib/components/LineChart.svelte';
import { pendingCharts } from '../src/lib/host-view.ts';
import { PendingNavigation } from '../src/lib/pending-navigation.svelte.ts';
import OverviewTab from '../src/routes/hosts/[id]/OverviewTab.svelte';
import type { Host } from '../src/lib/api-types.ts';

const HOST_ID = '00000000-0000-4000-8000-0000000000d2';
const at = (query: string, id = HOST_ID) => new URL(`http://console.example/hosts/${id}${query}`);
const HOST = { id: HOST_ID, org_id: HOST_ID, name: 'us1', status: 'online', programs: null, revoked_at: null } as unknown as Host;

function leaving(url: URL) {
	let finish = () => {};
	let drop = () => {};
	const complete = new Promise<void>((resolve, reject) => {
		finish = resolve;
		drop = () => reject(new Error('navigation aborted'));
	});
	return { navigation: { to: { url }, willUnload: false, complete }, finish, drop };
}
const search = (pending: PendingNavigation) => pending.to?.search ?? null;
const settle = () => new Promise((resolve) => setImmediate(resolve));

describe('a navigation that is still loading', () => {
	test('is known until it arrives, also when it is dropped', async () => {
		for (const end of ['finish', 'drop'] as const) {
			const pending = new PendingNavigation();
			assert.equal(search(pending), null);
			const tap = leaving(at('?range=7d'));
			pending.start(tap.navigation);
			assert.equal(search(pending), '?range=7d');
			tap[end]();
			await settle();
			assert.equal(search(pending), null, end);
		}
	});

	test('a second tap wins over the first, whichever settles first', async () => {
		const pending = new PendingNavigation();
		const first = leaving(at('?range=24h'));
		const second = leaving(at('?range=7d'));
		pending.start(first.navigation);
		pending.start(second.navigation);
		first.drop();
		await settle();
		assert.equal(search(pending), '?range=7d');
		second.finish();
		await settle();
		assert.equal(search(pending), null);
	});

	test('leaving the console is not a load in this page', () => {
		const pending = new PendingNavigation();
		pending.start({ ...leaving(at('')).navigation, willUnload: true });
		assert.equal(search(pending), null);
	});
});

test('only a new range or mount of the same host counts as loading charts', () => {
	assert.deepEqual(pendingCharts(at(''), at('?tab=overview&range=7d')), { range: '7d', diskPath: '/' });
	assert.deepEqual(pendingCharts(at('?range=6h'), at('?tab=overview&range=6h&disk=%2Fdata')), { range: '6h', diskPath: '/data' });
	assert.equal(pendingCharts(at(''), null), null);
	assert.equal(pendingCharts(at(''), at('?tab=overview&range=1h')), null);
	assert.equal(pendingCharts(at(''), at('?tab=processes')), null);
	assert.equal(pendingCharts(at('?tab=files'), at('?tab=overview&range=7d')), null);
	assert.equal(pendingCharts(at(''), at('?range=7d', '00000000-0000-4000-8000-0000000000d3')), null);
});

test('the tapped range is lit and the charts are busy before the new data is here', () => {
	const props = { host: HOST, range: '1h' as const, metrics: [], snapshot: null };
	const lit = (html: string) => [...html.replace(/<!--.*?-->/gs, '').matchAll(/<a\b([^>]*)>([^<]*)/g)].filter(([, attrs]) => attrs.includes('aria-current="page"')).map(([, , text]) => text.trim());
	const idle = render(OverviewTab, { props }).body;
	assert.deepEqual(lit(idle), ['1 hour']);
	assert.match(idle, /aria-busy="false"[^>]*data-charts/);
	const loading = render(OverviewTab, { props: { ...props, loading: { range: '7d', diskPath: '/' } } }).body;
	assert.deepEqual(lit(loading), ['7 days']);
	assert.match(loading, /aria-busy="true"[^>]*data-charts/);
});

test('neither the 30 second re-read nor Refresh runs over a tap that is loading', () => {
	const page = readFileSync(new URL('../src/routes/hosts/[id]/+page.svelte', import.meta.url), 'utf8');
	assert.match(page, /if \(!pending\.to\) void invalidate\('host:metrics'\)/);
	const button = readFileSync(new URL('../src/lib/components/RefreshButton.svelte', import.meta.url), 'utf8');
	assert.match(button, /navigation\.to \? undefined : invalidateAll\(\)/);
});

test('the last time label ends at the edge of the chart, so it is not cut off', () => {
	const chart = (times: string[]) =>
		render(LineChart, { props: { title: 'CPU', times, series: [{ label: 'Busy', color: 'var(--chart-1)', values: times.map(() => 1) }], format: String } }).body;
	const anchors = (html: string) => [...html.matchAll(/<text x="[^"]+" y="212" text-anchor="(\w+)"/g)].map(([, anchor]) => anchor);
	assert.deepEqual(anchors(chart(['2026-12-27T06:00:00Z', '2026-12-27T06:30:00Z', '2026-12-27T07:00:00Z'])), ['middle', 'middle', 'end']);
	assert.deepEqual(anchors(chart(['2026-12-27T06:00:00Z'])), ['middle']);
});
