<script lang="ts">
	import { t, textParts } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import AgentVersion from '$lib/components/AgentVersion.svelte';
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import CommandText from '$lib/components/CommandText.svelte';
	import AgentUpgradesFold from './AgentUpgradesFold.svelte';
	import DiskUsageCard from './DiskUsageCard.svelte';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import LineChart from '$lib/components/LineChart.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { HostCard } from '@more-than-code/product-kit-web/host-card';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import type { AgentUpgrade, Host, HostDisk, SnapshotView } from '$lib/api-types';
	import type { DockerUsage } from '$lib/disk-usage';
	import { formatBytes, formatCapacity, formatDecimalBytes, formatLoad, formatPercent, formatRate, formatTemp, formatUptime } from '$lib/format';
	import { alignSeries, diskIoNotReported, hostPolicyLine, hostPrivateAddress, hostSharedNetworks, METRIC_SPECS, overviewHref, type MetricChart, type MetricFormat } from '$lib/host-view';
	import { hostCardFacts } from '$lib/host-specs';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import { cn } from '$lib/utils';
	import { RANGES, type RangeKey } from '$lib/ranges';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';

	let {
		host,
		range,
		metrics,
		loading = null,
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
		/** The range and mount just tapped, while their charts load. */
		loading?: { range: RangeKey; diskPath: string } | null;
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

	const memorySize = $derived(host.specs?.memory_bytes ?? metrics.find((item) => item.m === 'mem')?.total ?? null);
	const card = $derived(hostCardFacts(host, memorySize, disks));
	/** The public demo shows what its server is and its charts, and nothing to press. */
	const demo = $derived(page.data.demo != null);

	/** The size a percentage chart is measured against, for its title. */
	function chartSize(m: MetricChart['m']): string | null {
		if (m === 'mem') return memorySize == null ? null : formatBytes(memorySize);
		const total = m === 'disk' ? disks.find((disk) => disk.path === diskPath)?.total : null;
		return total ? formatDecimalBytes(total) : null;
	}

	const charts = $derived(
		METRIC_SPECS.map((spec) => {
			const chart = metrics.find((item) => item.m === spec.m) ?? null;
			const aligned = alignSeries(chart?.series ?? []);
			const drawn = spec.series.map((series) => {
				const index = chart?.series.findIndex((item) => item.name === series.name) ?? -1;
				return {
					label: series.label ? t(series.label) : series.name,
					color: series.color,
					values: index >= 0 ? (aligned.columns[index] ?? []) : aligned.times.map(() => null)
				};
			});
			const name = spec.m === 'disk' && disks.length > 1 ? `${t(spec.title)} ${diskPath}` : t(spec.title);
			const size = chartSize(spec.m);
			const title = size ? t('hspec_chart_title', { name, size }) : name;
			return { spec, title, chart, times: aligned.times, drawn };
		})
	);

	// The tapped button lights at once; the charts follow when their data is here.
	const shownRange = $derived(loading?.range ?? range);
	const shownDisk = $derived(loading?.diskPath ?? diskPath);
	const rangeKeys = Object.keys(RANGES) as RangeKey[];
	type Disk = SnapshotView['disks'][number];
	type Top = SnapshotView['top'][number];
	const diskColumns = $derived<Column<Disk>[]>([
		{ key: 'path', label: t('chart_disk') },
		{ key: 'used', label: t('chart_used') }
	]);
	const topColumns = $derived<Column<Top>[]>([
		{ key: 'pid', label: t('proc_pid') },
		{ key: 'process', label: t('proc_process'), phoneTitle: true },
		{ key: 'user', label: t('proc_user') },
		{ key: 'cpu', label: t('chart_cpu'), numeric: true },
		{ key: 'rss', label: t('proc_rss'), numeric: true }
	]);
	const diskTable = tableUrl('snapshot-disks');
	const topTable = tableUrl('snapshot-top');

	function rawNumber(value: number | null): string {
		if (value == null || !Number.isFinite(value)) return t('common_na');
		return String(value);
	}

	const policyLine = $derived(hostPolicyLine(host));
	const sharedNetworks = $derived(hostSharedNetworks(host));
	const privateAddress = $derived(hostPrivateAddress(host));
</script>

<dl class="mb-4 grid gap-3 sm:grid-cols-2">
	<div><dt class="text-muted-foreground text-sm">{t('common_status')}</dt><dd><StatusBadge status={host.status} /></dd></div>
	<div><dt class="text-muted-foreground text-sm">{t('host_last_seen')}</dt><dd><LocalTime iso={host.last_seen_at} /></dd></div>
	<!-- The bell's agent_upgrade problem links here (/hosts/{id}#agent-upgrade, DD 9cca); the sticky phone header must not cover it. -->
	{#if !demo}
		<div id="agent-upgrade" class="scroll-mt-16"><dt class="text-muted-foreground text-sm">{t('hpage_agent')}</dt><dd><AgentVersion {host} {canUpgrade} /></dd></div>
		<div><dt class="text-muted-foreground text-sm">{t('hpage_always_on')}</dt><dd>{host.always_on ? t('hpage_yes') : t('hpage_no')}</dd></div>
	{/if}
	{#if policyLine}
		<div><dt class="text-muted-foreground text-sm">{t('hpage_host_policy')}</dt><dd class="break-words">{policyLine}</dd></div>
	{/if}
	{#if privateAddress}
		<div>
			<dt class="text-muted-foreground text-sm">{t('hpage_private_address')}</dt>
			<dd class="flex min-w-0 flex-wrap items-center gap-2">
				<span class="min-w-0 break-words">{privateAddress.line}</span>
				{#if privateAddress.address}
					<CopyButton value={privateAddress.address} label={t('hpage_copy_private')} tip={t('hpage_copy_private')} iconOnly />
				{/if}
			</dd>
		</div>
	{/if}
	{#if sharedNetworks}
		<div>
			<dt class="text-muted-foreground text-sm">{t('hpage_networks')}</dt>
			<dd class="break-words">
				{#if 'networks' in sharedNetworks}
					<ul class="grid gap-0.5">
						{#each sharedNetworks.networks as line (line)}
							<li>{line}</li>
						{/each}
					</ul>
				{:else}
					{sharedNetworks.status === 'none' ? t('hpage_none') : t('hpage_not_reported')}
				{/if}
			</dd>
		</div>
	{/if}
</dl>

{#if upgradesMessage}
	<Notice tone="error" class="mb-4"><MessageText text={upgradesMessage} /></Notice>
{:else if upgrades.length > 0}
	<AgentUpgradesFold {upgrades} />
{/if}

{#snippet cardNote()}{card.note}{/snippet}
<HostCard
	class="mb-4"
	id="specs"
	data-host-specs
	title={t('hspec_title')}
	provider={card.provider}
	location={card.location}
	region={card.region}
	name={card.name}
	noProvider={card.noProvider}
	sizes={card.sizes}
	facts={card.facts}
	missing={t('hspec_not_reported')}
	children={card.note && !demo ? cardNote : undefined}
/>

{#if !demo}
	<form method="POST" action={actionUrlFrom(page.url, 'snapshot')} class="mb-4" use:enhance>
		<Button type="submit">{t('hpage_snapshot')}</Button>
	</form>
{/if}

{#if snapshot}
	<Card.Root id="snapshot" class="mb-4">
		<Card.Header>
			<Card.Title>{t('hpage_snapshot')}</Card.Title>
			<Card.Description>{#each textParts('hpage_sampled') as part, index (index)}{#if part.name}<LocalTime iso={snapshot.sampled_at} />{:else}{part.text}{/if}{/each}</Card.Description>
		</Card.Header>
		<Card.Content class="grid min-w-0 gap-3">
			<dl class="grid gap-2 sm:grid-cols-2">
				<div><dt class="text-muted-foreground text-sm">{t('chart_cpu')}</dt><dd>{formatPercent(snapshot.cpu_percent)}</dd></div>
				<div>
					<dt class="text-muted-foreground text-sm">{t('chart_memory')}</dt>
					<dd>
						{snapshot.mem
							? formatCapacity(snapshot.mem.used, snapshot.mem.total, snapshot.mem.used_percent)
							: t('common_na')}
					</dd>
				</div>
				<div>
					<dt class="text-muted-foreground text-sm">{t('chart_load')}</dt>
					<dd>
						{snapshot.load
							? `${formatLoad(snapshot.load[0])} ${formatLoad(snapshot.load[1])} ${formatLoad(snapshot.load[2])}`
							: t('common_na')}
					</dd>
				</div>
				<div><dt class="text-muted-foreground text-sm">{t('hpage_temp')}</dt><dd>{formatTemp(snapshot.temp_celsius)}</dd></div>
				<div><dt class="text-muted-foreground text-sm">{t('hpage_uptime')}</dt><dd>{formatUptime(snapshot.uptime_sec)}</dd></div>
			</dl>
			{#if snapshot.disks.length > 0}
				<DataTable
					rows={snapshot.disks}
					columns={diskColumns}
					label={t('hpage_disks')}
					empty={t('hpage_no_disks')}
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
					label={t('hpage_top')}
					empty={t('hpage_no_processes')}
					rowKey={(row) => String(row.pid)}
					pageSize={25}
					bind:page={() => topTable.page, (next) => (topTable.page = next)}
				>
					{#snippet cell(row, column)}
						{#if column.key === 'pid'}
							<span class="font-mono">{row.pid}</span>
						{:else if column.key === 'process'}
							<span class="block sm:max-w-64"><CommandText value={row.cmdline || row.process_name || t('common_na')} /></span>
						{:else if column.key === 'user'}
							{row.user || t('common_na')}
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

{#if !demo}
	<DiskUsageCard
		{disks}
		canCheck={canUpgrade}
		hostStatus={host.status}
		revoked={host.revoked_at != null}
		usage={dockerUsage}
		message={dockerUsageMessage}
	/>
{/if}

<h2 id="charts" class="mt-8 mb-3 text-lg font-semibold tracking-tight">{t('hpage_charts')}</h2>
<p class="text-muted-foreground mb-3 text-sm">{t('hpage_charts_refresh')}</p>

<!-- A choice changes the charts below it, so the page stays where it is. -->
<nav class="mb-3 flex flex-wrap gap-2" aria-label={t('hpage_time_range')} data-sveltekit-noscroll>
	{#each rangeKeys as key (key)}
		<Button
			href={overviewHref(key, shownDisk)}
			variant={shownRange === key ? 'default' : 'outline'}
			size="sm"
			aria-current={shownRange === key ? 'page' : undefined}>{t(`range_${key}`)}</Button>
	{/each}
</nav>

{#if disks.length > 1}
	<nav class="mb-3 flex min-w-0 flex-wrap items-center gap-2" aria-label={t('hpage_disk_mount')} data-disk-picker data-sveltekit-noscroll>
		<span class="text-muted-foreground text-sm">{t('chart_disk')}</span>
		{#each disks as disk (disk.path)}
			<Button
				href={overviewHref(shownRange, disk.path)}
				variant={shownDisk === disk.path ? 'default' : 'outline'}
				size="sm"
				class="max-w-full truncate font-mono"
				aria-current={shownDisk === disk.path ? 'page' : undefined}>{disk.path}</Button>
		{/each}
	</nav>
{/if}

<div class={cn('grid min-w-0 gap-4 md:grid-cols-2', loading && 'animate-pulse motion-reduce:animate-none motion-reduce:opacity-50')} aria-busy={loading != null} data-charts>
	{#each charts as item (item.spec.m)}
		{#if item.chart?.message}
			<figure class="bg-card min-w-0 rounded-xl p-3 ring-1 ring-foreground/10">
				<h2 class="mb-2 text-base font-medium">{item.title}</h2>
				<Notice tone="error"><MessageText text={item.chart.message} /></Notice>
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
				emptyText={item.spec.m === 'diskio' && diskIoNotReported(metrics) ? t('chart_disk_io_not_reported') : null}
			/>
		{/if}
	{/each}
</div>
