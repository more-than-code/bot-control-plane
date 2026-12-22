<script lang="ts">
	import AgentVersion from '$lib/components/AgentVersion.svelte';
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import CommandText from '$lib/components/CommandText.svelte';
	import DiskUsageCard from './DiskUsageCard.svelte';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import LineChart from '$lib/components/LineChart.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import type { AgentUpgrade, Host, HostDisk, SnapshotView } from '$lib/api-types';
	import type { DockerUsage } from '$lib/disk-usage';
	import { upgradeLine } from '$lib/agent-upgrade';
	import { formatBytes, formatCapacity, formatLoad, formatPercent, formatRate, formatTemp, formatUptime } from '$lib/format';
	import { alignSeries, hostPolicyLine, hostPrivateAddress, hostSharedNetworks, METRIC_SPECS, overviewHref, type MetricChart, type MetricFormat } from '$lib/host-view';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import { RANGES, type RangeKey } from '$lib/ranges';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';

	let {
		host,
		range,
		metrics,
		snapshot,
		canUpgrade = false,
		upgrades = [],
		upgradesMessage = null,
		disks = [],
		diskPath = '/',
		dockerUsage = null,
		dockerUsageMessage = null
	}: {
		host: Host;
		range: RangeKey;
		metrics: MetricChart[];
		snapshot: SnapshotView | null;
		/** Org owner or admin of the host's org: the Upgrade action (api-v1 v1.48). */
		canUpgrade?: boolean;
		/** The host's agent upgrades, newest first. */
		upgrades?: AgentUpgrade[];
		upgradesMessage?: string | null;
		/** The host's mounts (api-v1 v1.49 item 4); the picker shows with more than one. */
		disks?: HostDisk[];
		diskPath?: string;
		/** The Check Docker usage answer or its error (api-v1 v1.59); the button shows when canUpgrade. */
		dockerUsage?: DockerUsage | null;
		dockerUsageMessage?: string | null;
	} = $props();

	const formatters: Record<MetricFormat, (value: number) => string> = {
		percent: (value) => formatPercent(value),
		rate: (value) => formatRate(value),
		load: (value) => formatLoad(value),
		temp: (value) => formatTemp(value)
	};

	const charts = $derived(
		METRIC_SPECS.map((spec) => {
			const chart = metrics.find((item) => item.m === spec.m) ?? null;
			const aligned = alignSeries(chart?.series ?? []);
			const drawn = spec.series.map((series) => {
				const index = chart?.series.findIndex((item) => item.name === series.name) ?? -1;
				return {
					label: series.label,
					color: series.color,
					values: index >= 0 ? (aligned.columns[index] ?? []) : aligned.times.map(() => null)
				};
			});
			const title = spec.m === 'disk' && disks.length > 1 ? `${spec.title} ${diskPath}` : spec.title;
			return { spec, title, chart, times: aligned.times, drawn };
		})
	);

	const rangeKeys = Object.keys(RANGES) as RangeKey[];
	type Disk = SnapshotView['disks'][number];
	type Top = SnapshotView['top'][number];
	const diskColumns: Column<Disk>[] = [
		{ key: 'path', label: 'Disk' },
		{ key: 'used', label: 'Used' }
	];
	const topColumns: Column<Top>[] = [
		{ key: 'pid', label: 'PID' },
		{ key: 'process', label: 'Process', phoneTitle: true },
		{ key: 'user', label: 'User' },
		{ key: 'cpu', label: 'CPU', numeric: true },
		{ key: 'rss', label: 'RSS', numeric: true }
	];
	const diskTable = tableUrl('snapshot-disks');
	const topTable = tableUrl('snapshot-top');

	function rawNumber(value: number | null): string {
		if (value == null || !Number.isFinite(value)) return 'n/a';
		return String(value);
	}

	const policyLine = $derived(hostPolicyLine(host));
	const sharedNetworks = $derived(hostSharedNetworks(host));
	const privateAddress = $derived(hostPrivateAddress(host));
</script>

<dl class="mb-4 grid gap-3 sm:grid-cols-2">
	<div><dt class="text-muted-foreground text-sm">Status</dt><dd><StatusBadge status={host.status} /></dd></div>
	<div><dt class="text-muted-foreground text-sm">Last seen</dt><dd><LocalTime iso={host.last_seen_at} /></dd></div>
	<!-- The bell's agent_upgrade problem links here (/hosts/{id}#agent-upgrade, DD 9cca); the sticky phone header must not cover it. -->
	<div id="agent-upgrade" class="scroll-mt-16"><dt class="text-muted-foreground text-sm">Agent</dt><dd><AgentVersion {host} {canUpgrade} /></dd></div>
	<div><dt class="text-muted-foreground text-sm">System</dt><dd>{host.os}/{host.arch}</dd></div>
	<div><dt class="text-muted-foreground text-sm">Always on</dt><dd>{host.always_on ? 'yes' : 'no'}</dd></div>
	{#if policyLine}
		<div><dt class="text-muted-foreground text-sm">Host policy</dt><dd class="break-words">{policyLine}</dd></div>
	{/if}
	{#if upgrades.length > 0 || upgradesMessage}
		<div class="sm:col-span-2">
			<dt class="text-muted-foreground text-sm">Agent upgrades</dt>
			<dd>
				{#if upgradesMessage}
					<Notice tone="error">{upgradesMessage}</Notice>
				{:else}
					<ul class="grid gap-0.5 text-sm">
						{#each upgrades.slice(0, 5) as row (row.id)}
							<li>
								<LocalTime iso={row.started_at} />: {upgradeLine(row)}{row.started_by.name ? `, by ${row.started_by.name}` : ''}
							</li>
						{/each}
					</ul>
				{/if}
			</dd>
		</div>
	{/if}
	{#if privateAddress}
		<div>
			<dt class="text-muted-foreground text-sm">Private address</dt>
			<dd class="flex min-w-0 flex-wrap items-center gap-2">
				<span class="min-w-0 break-words">{privateAddress.line}</span>
				{#if privateAddress.address}
					<CopyButton value={privateAddress.address} label="Copy private address" tip="Copy private address" iconOnly />
				{/if}
			</dd>
		</div>
	{/if}
	{#if sharedNetworks}
		<div>
			<dt class="text-muted-foreground text-sm">Shared networks</dt>
			<dd class="break-words">
				{#if 'networks' in sharedNetworks}
					<ul class="grid gap-0.5">
						{#each sharedNetworks.networks as line (line)}
							<li>{line}</li>
						{/each}
					</ul>
				{:else}
					{sharedNetworks.status}
				{/if}
			</dd>
		</div>
	{/if}
</dl>

<nav class="mb-3 flex flex-wrap gap-2" aria-label="Time range">
	{#each rangeKeys as key (key)}
		<Button
			href={overviewHref(key, diskPath)}
			variant={range === key ? 'default' : 'outline'}
			size="sm"
			aria-current={range === key ? 'page' : undefined}>{RANGES[key].label}</Button>
	{/each}
</nav>

<form method="POST" action={actionUrlFrom(page.url, 'snapshot')} class="mb-4" use:enhance>
	<Button type="submit">Snapshot</Button>
</form>

{#if snapshot}
	<Card.Root class="mb-4">
		<Card.Header>
			<Card.Title>Snapshot</Card.Title>
			<Card.Description>Sampled <LocalTime iso={snapshot.sampled_at} />.</Card.Description>
		</Card.Header>
		<Card.Content class="grid min-w-0 gap-3">
			<dl class="grid gap-2 sm:grid-cols-2">
				<div><dt class="text-muted-foreground text-sm">CPU</dt><dd>{formatPercent(snapshot.cpu_percent)}</dd></div>
				<div>
					<dt class="text-muted-foreground text-sm">Memory</dt>
					<dd>
						{snapshot.mem
							? formatCapacity(snapshot.mem.used, snapshot.mem.total, snapshot.mem.used_percent)
							: 'n/a'}
					</dd>
				</div>
				<div>
					<dt class="text-muted-foreground text-sm">Load</dt>
					<dd>
						{snapshot.load
							? `${formatLoad(snapshot.load[0])} ${formatLoad(snapshot.load[1])} ${formatLoad(snapshot.load[2])}`
							: 'n/a'}
					</dd>
				</div>
				<div><dt class="text-muted-foreground text-sm">Temp</dt><dd>{formatTemp(snapshot.temp_celsius)}</dd></div>
				<div><dt class="text-muted-foreground text-sm">Uptime</dt><dd>{formatUptime(snapshot.uptime_sec)}</dd></div>
			</dl>
			{#if snapshot.disks.length > 0}
				<DataTable
					rows={snapshot.disks}
					columns={diskColumns}
					label="Disks"
					empty="No disks."
					rowKey={(disk) => disk.path}
					pageSize={25}
					bind:page={() => diskTable.page, (next) => (diskTable.page = next)}
				>
					{#snippet cell(disk, column)}
						{#if column.key === 'path'}
							<span class="font-mono">{disk.path}</span>
						{:else}
							{formatCapacity(disk.used, disk.total, disk.used_percent)}
						{/if}
					{/snippet}
				</DataTable>
			{/if}
			{#if snapshot.top.length > 0}
				<DataTable
					rows={snapshot.top}
					columns={topColumns}
					label="Top processes"
					empty="No processes."
					rowKey={(row) => String(row.pid)}
					pageSize={25}
					bind:page={() => topTable.page, (next) => (topTable.page = next)}
				>
					{#snippet cell(row, column)}
						{#if column.key === 'pid'}
							<span class="font-mono">{row.pid}</span>
						{:else if column.key === 'process'}
							<span class="block sm:max-w-64"><CommandText value={row.cmdline || row.process_name || 'n/a'} /></span>
						{:else if column.key === 'user'}
							{row.user || 'n/a'}
						{:else if column.key === 'cpu'}
							<span class="font-mono">{rawNumber(row.cpu_usage)}</span>
						{:else}
							<span class="font-mono">{formatBytes(row.memory_rss)}</span>
						{/if}
					{/snippet}
				</DataTable>
			{/if}
		</Card.Content>
	</Card.Root>
{/if}

<DiskUsageCard
	{disks}
	canCheck={canUpgrade}
	hostStatus={host.status}
	revoked={host.revoked_at != null}
	usage={dockerUsage}
	message={dockerUsageMessage}
/>

<p class="text-muted-foreground mb-3 text-sm">Charts refresh every 30 seconds while this tab is visible.</p>

{#if disks.length > 1}
	<nav class="mb-3 flex min-w-0 flex-wrap items-center gap-2" aria-label="Disk mount" data-disk-picker>
		<span class="text-muted-foreground text-sm">Disk</span>
		{#each disks as disk (disk.path)}
			<Button
				href={overviewHref(range, disk.path)}
				variant={diskPath === disk.path ? 'default' : 'outline'}
				size="sm"
				class="max-w-full truncate font-mono"
				aria-current={diskPath === disk.path ? 'page' : undefined}>{disk.path}</Button>
		{/each}
	</nav>
{/if}

<div class="grid min-w-0 gap-4 md:grid-cols-2">
	{#each charts as item (item.spec.m)}
		{#if item.chart?.message}
			<figure class="bg-card min-w-0 rounded-xl p-3 ring-1 ring-foreground/10">
				<h2 class="mb-2 text-base font-medium">{item.title}</h2>
				<Notice tone="error">{item.chart.message}</Notice>
			</figure>
		{:else}
			<LineChart
				title={item.title}
				times={item.times}
				series={item.drawn}
				format={formatters[item.spec.format]}
				yMin={item.spec.yMin}
				yMax={item.spec.yMax}
				bucketMs={item.chart?.step ? item.chart.step * 1000 : 0}
			/>
		{/if}
	{/each}
</div>
