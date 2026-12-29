import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { Host } from '../src/lib/demo.ts';
import en from '../src/lib/i18n/en.ts';
import zhCN from '../src/lib/i18n/zh-CN.ts';
import zhTW from '../src/lib/i18n/zh-TW.ts';
import type { Translate } from '../src/lib/i18n.ts';
import { runsOn, serverCard } from '../src/lib/server.ts';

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

test("the server's card says where it runs, how big it is and how busy", () => {
	assert.deepEqual(serverCard(AZURE, t, 'en'), {
		provider: 'Microsoft Azure', location: ['Auckland', 'New Zealand'], region: 'newzealandnorth',
		name: 'Linux server', noProvider: 'Provider and location not reported',
		sizes: [
			{ label: 'CPU', value: '2 CPUs', usage: { percent: 1.3, text: '1% in use' } },
			{ label: 'RAM', value: '3.8 GB', usage: { percent: 19.5, text: '20% in use' } },
			{ label: 'Disk', value: '36.5 GB', usage: { percent: null, text: 'No recent reading' } }
		],
		facts: [{ label: 'Processor', value: 'AMD EPYC 7763, 3.2 GHz' }, { label: 'System', value: 'SUSE Linux Enterprise Server 16.0' }]
	});
});

test('what is not known stays empty, never 0', () => {
	const card = serverCard(UNKNOWN, t, 'en');
	assert.equal(card.provider, null);
	assert.deepEqual(card.sizes.map((size) => size.value), [null, null, null]);
	assert.equal(serverCard({ ...UNKNOWN, provider: 'other' }, t, 'en').noProvider, 'Not at a known cloud provider');
	for (const table of [en, zhCN, zhTW]) assert.doesNotMatch(JSON.stringify([serverCard(AZURE, say(table), 'en'), serverCard(UNKNOWN, say(table), 'en')]), /undefined|[{]\w+[}]/);
});

test('the start page names the cloud and the place, or says nothing', () => {
	assert.equal(runsOn(AZURE, t, 'en'), 'Runs on Microsoft Azure in Auckland, New Zealand');
	assert.equal(runsOn({ ...AZURE, place: { city: 'Singapore', country: 'SG' } }, t, 'en'), 'Runs on Microsoft Azure in Singapore');
	assert.equal(runsOn({ ...AZURE, place: null }, t, 'en'), 'Runs on Microsoft Azure');
	assert.match(runsOn(AZURE, say(zhCN), 'zh-CN') ?? '', /Auckland, 新西兰/);
	for (const none of [null, UNKNOWN, { ...UNKNOWN, provider: 'other' } as Host]) assert.equal(runsOn(none, t, 'en'), null);
});
