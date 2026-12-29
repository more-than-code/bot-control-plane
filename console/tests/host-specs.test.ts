import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import type { Host, HostDisk, HostSpecs } from '../src/lib/api-types.ts';
import { hostCardFacts } from '../src/lib/host-specs.ts';
import { countryName, cpuName } from '../src/lib/server-facts.ts';
import { diskIoNotReported, memoryTotal, type MetricChart } from '../src/lib/host-view.ts';
import { parseHost } from '../src/lib/shape.ts';
import OverviewTab from '../src/routes/hosts/[id]/OverviewTab.svelte';
import { PROJECT } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const HOST_ID = '22222222-2222-4222-8222-222222222222';
const SPECS: HostSpecs = {
	machine: 'Google Compute Engine',
	cpu_model: 'Intel(R) Xeon(R) CPU @ 2.20GHz',
	cpus: 2,
	cpu_mhz: 2200,
	memory_bytes: 2072449024,
	os_name: 'Debian GNU/Linux 12 (bookworm)',
	kernel: '6.1.0-28-cloud-amd64',
	provider: 'gcp',
	region: 'us-west1',
	place: { city: 'The Dalles', country: 'US' }
};
const NONE: HostSpecs = {
	machine: null, cpu_model: null, cpus: null, cpu_mhz: null, memory_bytes: null, os_name: null, kernel: null, provider: null, region: null, place: null
};
const DISKS: HostDisk[] = [
	{ path: '/boot/efi', fstype: 'vfat', total: 129718272 },
	{ path: '/', fstype: 'ext4', total: 42025213952 }
];

function host(specs: HostSpecs | null): Host {
	return {
		id: HOST_ID, org_id: PROJECT.org_id, name: 'vm', node_type: 'pi', os: 'linux', arch: 'amd64', always_on: true,
		agent_version: '0.2.26', status: 'online', last_seen_at: '2026-12-26T00:00:00Z', enrolled_at: '2026-12-01T00:00:00Z',
		revoked_at: null, access_level: 'deploy', access: null, programs: null, specs
	};
}

const card = (specs: HostSpecs | null, memory: number | null = null, disks = DISKS, over: Partial<Host> = {}) =>
	hostCardFacts({ ...host(specs), ...over }, memory, disks);
const values = (rows: ReadonlyArray<{ label: string; value?: string | null }>) => rows.map((row) => [row.label, row.value]);

describe('host specs', () => {
	test('a cloud host: provider and place lead, and Machine leaves out what the provider says', () => {
		const aws = card({ ...SPECS, machine: 'Amazon EC2 t4g.medium', provider: 'aws', region: 'ap-southeast-2', place: { city: 'Sydney', country: 'AU' } });
		assert.deepEqual([aws.provider, aws.location, aws.region, aws.note], ['Amazon Web Services', ['Sydney', 'Australia'], 'ap-southeast-2', null]);
		assert.deepEqual(values(aws.sizes), [['CPU', '2 CPUs'], ['RAM', '1.9 GB'], ['Disk', '42 GB']]);
		assert.deepEqual(values(aws.facts), [
			['Machine', 't4g.medium'], ['Processor', 'Intel Xeon, 2.2 GHz'], ['System', 'Debian GNU/Linux 12 (bookworm), amd64, kernel 6.1.0']
		]);
		for (const [provider, machine] of [
			['gcp', 'Google Compute Engine'], ['azure', 'Microsoft Corporation Virtual Machine'], ['alibaba', 'Alibaba Cloud ECS'], ['aws', null]
		] as const) {
			assert.deepEqual(card({ ...SPECS, provider, machine }).facts.map((fact) => fact.label), ['Processor', 'System'], provider);
		}
	});

	test('a region the API does not know keeps its code', () => {
		const next = card({ ...SPECS, region: 'mars-north1', place: null });
		assert.deepEqual([next.location, next.region], [[], 'mars-north1']);
	});

	test('an own machine leads with its name; one that hides its hardware says that nothing was reported', () => {
		const pi = card({ ...SPECS, machine: 'Raspberry Pi 4 Model B Rev 1.4', provider: 'other', region: null, place: null });
		assert.deepEqual([pi.provider, pi.name, pi.noProvider, pi.note], [null, 'Raspberry Pi 4 Model B Rev 1.4', 'Not at a known cloud provider', null]);
		assert.deepEqual(pi.facts.map((fact) => fact.label), ['Processor', 'System']);
		const hidden = card(NONE, null, [], { update_available: true });
		assert.deepEqual([hidden.name, hidden.noProvider, hidden.note], ['Linux server', 'Provider and location not reported', null]);
		assert.deepEqual(values(hidden.sizes), [['CPU', null], ['RAM', 'No recent reading'], ['Disk', 'No recent reading']]);
		assert.deepEqual(values(hidden.facts), [['Processor', ''], ['System', 'linux, amd64']]);
		assert.equal(card({ ...NONE, cpus: 1 }).sizes[0].value, '1 CPU');
	});

	test('an older agent: what is known, and one line on what an update adds, only when there is one', () => {
		const before = { ...SPECS, provider: null, region: null, place: null };
		assert.match(card(before, null, DISKS, { update_available: true }).note ?? '', /^Update the agent to see the provider and the location/);
		assert.equal(card(before, null, DISKS, { update_available: false }).note, null);
		assert.equal(card(before, null, DISKS, { update_available: true, revoked_at: '2026-12-26T00:00:00Z' }).note, null);
		const oldest = card(null, 805306368);
		assert.deepEqual(values(oldest.sizes), [['CPU', null], ['RAM', '768 MB'], ['Disk', '42 GB']]);
		assert.deepEqual(values(oldest.facts), [['System', 'linux, amd64']]);
	});

	test('the main disk first, then others of 1 GB or more', () => {
		const disk = (disks: HostDisk[]) => card(SPECS, null, disks).sizes[2].value;
		assert.equal(disk([...DISKS, { path: '/data', fstype: 'ext4', total: 500e9 }]), '42 GB, /data 500 GB');
		assert.equal(disk([{ path: '/data', fstype: 'ext4', total: 500e9 }]), '500 GB');
	});

	test('country names in the reader\'s language', () => {
		assert.equal(countryName('NZ', 'en'), 'New Zealand');
		assert.equal(countryName('NZ', 'zh-CN'), '新西兰');
		assert.equal(countryName('HK', 'en'), 'Hong Kong');
		assert.equal(countryName('nonsense', 'en'), 'nonsense');
	});

	test('CPU names', () => {
		assert.equal(cpuName('Intel(R) Core(TM) i7-8550U CPU @ 1.80GHz'), 'Intel Core i7-8550U');
		assert.equal(cpuName('AMD EPYC 7B12'), 'AMD EPYC 7B12');
		assert.equal(cpuName('AMD EPYC 7763 64-Core Processor'), 'AMD EPYC 7763');
		assert.equal(cpuName('Cortex-A72'), 'Cortex-A72');
	});

	test('the newest memory size of the range', () => {
		const at = (value: number | null) => ({ t: 'x', value });
		assert.equal(memoryTotal([{ name: 'total', points: [at(1), at(2), at(null)] }]), 2);
		assert.equal(memoryTotal([{ name: 'used', points: [at(1)] }]), null);
	});

	test('parseHost reads specs, and an odd field never fails the host', () => {
		assert.deepEqual(parseHost(host(SPECS))?.specs, SPECS);
		assert.equal(parseHost({ ...host(null), specs: 'x' })?.specs, null);
		const odd = parseHost({ ...host(null), specs: { ...SPECS, cpus: 'two', kernel: 'a\u0000b', memory_bytes: -1 } })?.specs;
		assert.deepEqual(odd, { ...SPECS, cpus: null, kernel: null, memory_bytes: null });
		const place = (over: object) => parseHost({ ...host(null), specs: { ...SPECS, ...over } })?.specs;
		assert.deepEqual(place({ provider: 'moon', region: 'a b', place: { city: 'X', country: 'usa' } }), { ...SPECS, provider: null, region: null, place: null });
		const { provider: _, region: __, place: ___, ...older } = SPECS; // an API before v1.132
		assert.deepEqual(parseHost({ ...host(null), specs: older })?.specs, { ...SPECS, provider: null, region: null, place: null });
	});

	test('the Overview tab shows the card, the sizes in the chart titles, and one line for an older agent that is not revoked', () => {
		setPageUrl(`http://console.example/hosts/${HOST_ID}`);
		const mem: MetricChart = { m: 'mem', message: null, step: 60, series: [], total: 805306368 };
		const body = (specs: HostSpecs | null, revoked_at: string | null = null) =>
			render(OverviewTab, { props: { host: { ...host(specs), revoked_at }, range: '1h', metrics: [mem], snapshot: null, disks: DISKS } }).body;
		const now = body(SPECS);
		assert.match(now, /Memory, 1\.9 GB/);
		assert.match(now, /Disk \/, 42 GB/);
		assert.doesNotMatch(now, /Update the agent/);
		assert.match(now, /Google Cloud/);
		assert.match(now, /The Dalles, United States \(us-west1\)/);
		const old = body(null);
		assert.match(old, /Memory, 768 MB/);
		assert.equal(old.match(/Update the agent to see/g)?.length, 1);
		assert.doesNotMatch(body(null, '2026-12-26T00:00:00Z'), /Update the agent to see/);
	});

	test('a host that sends no disk counters says so on the Disk IO chart, others keep "No data"', () => {
		setPageUrl(`http://console.example/hosts/${HOST_ID}`);
		const chart = (m: MetricChart['m'], name: string, values: Array<number | null>, message: string | null = null): MetricChart => ({
			m, message, step: 10, series: [{ name, points: values.map((value, i) => ({ t: `2026-12-27T03:00:${i}0Z`, value })) }]
		});
		const cpu = chart('cpu', 'usage_percent', [null, 5, 6]);
		const none = chart('diskio', 'read_bps', [null, null, null]);
		assert.equal(diskIoNotReported([cpu, none]), true);
		assert.equal(diskIoNotReported([cpu, chart('diskio', 'read_bps', [null, 0, 0])]), false);
		assert.equal(diskIoNotReported([cpu, chart('diskio', 'read_bps', [], 'The API failed.')]), false);
		assert.equal(diskIoNotReported([chart('cpu', 'usage_percent', [null, null, 6]), none]), false);
		assert.equal(diskIoNotReported([chart('cpu', 'usage_percent', []), none]), false);
		const body = (metrics: MetricChart[]) =>
			render(OverviewTab, { props: { host: host(SPECS), range: '1h', metrics, snapshot: null, disks: DISKS } }).body;
		assert.match(body([cpu, none]), /This host doesn't report disk reads and writes\./);
		assert.doesNotMatch(body([none]), /report disk reads and writes/);
	});
});
