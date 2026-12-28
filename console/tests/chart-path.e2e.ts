// The console's end of the `charts` check (api/internal/chartpath): the host page, loaded from a real API that holds a
// real host's readings, draws every chart in every time range. Not part of `pnpm test`; `bash scripts/gates.sh charts`.
import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import HostPage from '../src/routes/hosts/[id]/+page.svelte';
import { load } from '../src/lib/host-page.ts';
import { METRIC_SPECS, type MetricPoint } from '../src/lib/host-view.ts';
import { RANGES } from '../src/lib/ranges.ts';
import { fakeEvent, installFetch, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const { CHART_API, CHART_TOKEN, CHART_HOSTS } = process.env;
assert.ok(CHART_API && CHART_TOKEN && CHART_HOSTS, 'started by api/internal/chartpath');
const hosts = JSON.parse(CHART_HOSTS) as Array<{ id: string; name: string; full: boolean }>;

/** A chart of a host with readings for the whole range has a value in nearly every bucket. */
const FILLED = 0.9;

const apiFetch = globalThis.fetch;
installFetch((call) => apiFetch(new URL(call.url.pathname + call.url.search, CHART_API), { headers: { authorization: `Bearer ${CHART_TOKEN}` } }));

for (const host of hosts) {
	describe(host.name, { concurrency: false }, () => {
		for (const range of Object.keys(RANGES)) {
			test(range, async (t) => {
				const url = `http://console.example/hosts/${host.id}?tab=overview&range=${range}`;
				const data = await load(fakeEvent({ url, session: TOKEN, user: USER, params: { id: host.id } }).event as never);
				assert.equal(data.message, null);
				setPageUrl(url);
				const html = render(HostPage, { props: { data: data as never, form: null } }).body;
				const figures = html.split('<figure').slice(1);
				assert.equal(figures.length, METRIC_SPECS.length);

				for (const [index, spec] of METRIC_SPECS.entries()) {
					await t.test(spec.m, () => {
						const chart = data.metrics.find((item) => item.m === spec.m);
						assert.ok(chart);
						assert.equal(chart.message, null);
						for (const { name } of spec.series) {
							const points: MetricPoint[] = chart.series.find((item) => item.name === name)?.points ?? [];
							const filled = points.filter((point) => point.value != null).length;
							assert.ok(filled > 0, `${name}: no data`);
							if (host.full) assert.ok(filled >= points.length * FILLED, `${name}: ${filled} of ${points.length} buckets have a value`);
						}
						const lines = figures[index].split('<polyline').length - 1;
						assert.ok(lines >= spec.series.length, `${lines} lines drawn for ${spec.series.length} series`);
					});
				}
			});
		}
	});
}
