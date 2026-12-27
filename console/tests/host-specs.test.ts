import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import type { Host, HostDisk, HostSpecs } from '../src/lib/api-types.ts';
import { cpuName, hostSpecRows } from '../src/lib/host-specs.ts';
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
	kernel: '6.1.0-28-cloud-amd64'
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

const values = (specs: HostSpecs | null, memory: number | null = null, disks = DISKS) =>
	Object.fromEntries(hostSpecRows(host(specs), memory, disks).map((row) => [row.key, row.value]));

describe('host specs', () => {
	test('five rows in a fixed order', () => {
		assert.deepEqual(hostSpecRows(host(SPECS), null, DISKS).map((row) => [row.label, row.value]), [
			['Machine', 'Google Compute Engine'],
			['CPU', '2 CPUs, Intel Xeon, 2.2 GHz'],
			['RAM', '1.9 GB'],
			['Disk', '42 GB'],
			['System', 'Debian GNU/Linux 12 (bookworm), amd64, kernel 6.1.0']
		]);
	});

	test('an older agent: RAM and disk from the stored readings, no machine or CPU row', () => {
		assert.deepEqual(values(null, 805306368), { ram: '768 MB', disk: '42 GB', system: 'linux, amd64' });
	});

	test('facts the host cannot tell, and no reading', () => {
		const none = { machine: null, cpu_model: null, cpus: null, cpu_mhz: null, memory_bytes: null, os_name: null, kernel: null };
		assert.deepEqual(values(none, null, []), {
			machine: 'Not reported', cpu: 'Not reported', ram: 'No recent reading', disk: 'No recent reading', system: 'linux, amd64'
		});
		assert.equal(values({ ...none, cpus: 1 }).cpu, '1 CPU');
	});

	test('the main disk first, then others of 1 GB or more', () => {
		assert.equal(values(SPECS, null, [...DISKS, { path: '/data', fstype: 'ext4', total: 500e9 }]).disk, '42 GB, /data 500 GB');
		assert.equal(values(SPECS, null, [{ path: '/data', fstype: 'ext4', total: 500e9 }]).disk, '500 GB');
	});

	test('CPU names', () => {
		assert.equal(cpuName('Intel(R) Core(TM) i7-8550U CPU @ 1.80GHz'), 'Intel Core i7-8550U');
		assert.equal(cpuName('AMD EPYC 7B12'), 'AMD EPYC 7B12');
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
