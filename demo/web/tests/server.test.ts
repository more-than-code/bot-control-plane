import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { Host } from '../src/lib/demo.ts';
import en from '../src/lib/i18n/en.ts';
import zhCN from '../src/lib/i18n/zh-CN.ts';
import zhTW from '../src/lib/i18n/zh-TW.ts';
import type { Translate } from '../src/lib/i18n.ts';
import { runsOn, serverPlace, serverRows } from '../src/lib/server.ts';

/** `t()` in one language, with the forms of a count: node can't load the kit's own, which holds Svelte state. */
const say = (table: Record<string, string>): Translate => (key, values = {}) => {
	const text = table[key] ?? (values.count === 1 && table[`${key}_one`]) ?? undefined;
	return (text || table[`${key}_other`]).replace(/\{(\w+)\}/g, (_, name) => String(values[name]));
};
const t = say(en);

const AZURE: Host = {
	provider: 'azure', region: 'newzealandnorth', place: { city: 'Auckland', country: 'NZ' }, cpus: 2, cpu_model: 'AMD EPYC 7763 64-Core Processor',
	cpu_mhz: 3244, memory_bytes: 4106027008, disk_bytes: 36507222016, os_name: 'SUSE Linux Enterprise Server 16.0', online: true,
	cpu_percent: 1.3, memory_percent: 19.5, disk_percent: null
};
const UNKNOWN: Host = {
	provider: null, region: null, place: null, cpus: null, cpu_model: null, cpu_mhz: null, memory_bytes: null, disk_bytes: null, os_name: null, online: false,
	cpu_percent: null, memory_percent: null, disk_percent: null
};

test('the panel says where the server runs, how big it is and how busy', () => {
	assert.equal(serverPlace(AZURE, t, 'en'), 'Microsoft Azure, Auckland, New Zealand');
	assert.deepEqual(serverRows(AZURE, t), [
		{ label: 'Size', value: '2 CPUs, 3.8 GB RAM, 36.5 GB disk' },
		{ label: 'In use', value: 'CPU 1%, RAM 20%' },
		{ label: 'System', value: 'SUSE Linux Enterprise Server 16.0' }
	]);
	assert.equal(serverRows(AZURE, say(zhCN))[0].value, '2 个 CPU、3.8 GB 内存、36.5 GB 磁盘');
	assert.equal(serverPlace({ ...AZURE, place: { city: 'Singapore', country: 'SG' } }, t, 'en'), 'Microsoft Azure, Singapore');
	assert.equal(serverPlace({ ...AZURE, place: null }, t, 'en'), 'Microsoft Azure');
});

test('what is not known is left out, never 0', () => {
	assert.deepEqual(serverRows(UNKNOWN, t), []);
	assert.equal(serverRows({ ...UNKNOWN, cpus: 1, cpu_percent: 0 }, t).map((row) => row.value).join('; '), '1 CPU; CPU 0%');
	assert.equal(serverPlace(UNKNOWN, t, 'en'), 'Provider and location not reported');
	assert.equal(serverPlace({ ...UNKNOWN, provider: 'other' }, t, 'en'), 'Not at a known cloud provider');
	for (const table of [en, zhCN, zhTW]) assert.doesNotMatch(JSON.stringify([serverRows(AZURE, say(table)), serverPlace(AZURE, say(table), 'en')]), /undefined|[{]\w+[}]/);
});

test('the start page names the cloud and the place, or says nothing', () => {
	assert.equal(runsOn(AZURE, t, 'en'), 'Runs on Microsoft Azure in Auckland, New Zealand');
	assert.equal(runsOn({ ...AZURE, place: { city: 'Singapore', country: 'SG' } }, t, 'en'), 'Runs on Microsoft Azure in Singapore');
	assert.equal(runsOn({ ...AZURE, place: null }, t, 'en'), 'Runs on Microsoft Azure');
	assert.match(runsOn(AZURE, say(zhCN), 'zh-CN') ?? '', /Auckland, 新西兰/);
	for (const none of [null, UNKNOWN, { ...UNKNOWN, provider: 'other' } as Host]) assert.equal(runsOn(none, t, 'en'), null);
});
