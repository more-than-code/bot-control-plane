<script lang="ts">
	import { t, textParts } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import CommandText from '$lib/components/CommandText.svelte';
	import { DataTable, searchRows } from '@more-than-code/product-kit-web/data-table';
	import { FilterBar } from '@more-than-code/product-kit-web/filter-bar';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import type { ProcessSample } from '$lib/api-types';
	import { formatBytes, formatPercent } from '$lib/format';
	import { hasProcessSample, processColumns, processServiceText, type ProcessSort, type ServiceLink, type UnnamedPort } from '$lib/host-view';
	import { processPorts, unnamedPortsText } from '$lib/process-ports';
	import { tableUrl } from '$lib/table-url';
	import { CELL_LINK } from '$lib/table-cells';

	let {
		sort,
		processes,
		message,
		serviceLinks,
		unnamedPorts = []
	}: {
		sort: ProcessSort;
		processes: ProcessSample | null;
		message: string | null;
		serviceLinks: Record<string, ServiceLink>;
		/** Ports in use by a program the agent cannot name: they have no process row to sit on. */
		unnamedPorts?: UnnamedPort[];
	} = $props();

	const sample = $derived(hasProcessSample(processes) ? processes : null);
	const table = tableUrl('processes');
	const all = $derived(sample?.items ?? []);
	const ports = $derived(processPorts(all, serviceLinks));
	const columns = $derived(processColumns(serviceLinks, ports));
	const shown = $derived(searchRows(all, columns, table.values.q));

	function count(value: number | null): string {
		if (value == null || !Number.isFinite(value)) return t('common_na');
		return String(value);
	}
</script>

{#snippet serviceCell(row: ProcessSample['items'][number])}
	{@const text = processServiceText(row, serviceLinks)}
	{@const href = row.service_id ? (serviceLinks[row.service_id]?.href ?? null) : null}
	{#if href}
		<!-- No hover preload: the Catalog & services load reads container status from the hosts. -->
		<a class={CELL_LINK} href={href} data-sveltekit-preload-data="off">{text}</a>
	{:else}
		{text}
	{/if}
{/snippet}

<h2 id="processes-heading" class="mb-1 text-base font-medium">{t('hpage_processes')}</h2>
<p class="text-muted-foreground mb-3 text-sm">{t('proc_about')}</p>
{#if message}
	<Notice tone="error"><MessageText text={message} /></Notice>
{:else if !sample}
	<p class="text-muted-foreground text-sm">{t('proc_no_sample')}</p>
{:else}
	<p class="text-muted-foreground mb-2 text-sm">{#each textParts('hpage_sampled') as part, index (index)}{#if part.name}<LocalTime iso={sample.sampled_at} />{:else}{part.text}{/if}{/each}</p>
	{#if sample.skipped > 0}
		<p class="text-muted-foreground mb-2 text-sm">{t('proc_skipped', { rows: String(sample.skipped) })}</p>
	{/if}
	{#if sample.items.length > 0}
		<FilterBar
			bind:query={() => table.values.q, (next) => (table.values.q = next)}
			searchLabel={t('proc_search')}
			count={shown.length}
			total={all.length}
			active={table.values.q !== ''}
			onclear={() => table.reset(['q'])}
		/>
		<DataTable
			rows={shown}
			{columns}
			label={t('hpage_processes')}
			empty={t('proc_no_matching')}
			emptyFiltered={t('proc_no_match')}
			total={all.length}
			rowKey={(row) => `${row.pid}-${row.started_at ?? ''}`}
			defaultSort={{ key: sort, dir: 'desc' }}
			pageSize={25}
			resetOn={[table.values.q]}
			bind:sort={() => table.sort, (next) => (table.sort = next)}
			bind:page={() => table.page, (next) => (table.page = next)}
		>
			{#snippet cell(row, column)}
				{#if column.key === 'pid'}
					<span class="font-mono">{row.pid}</span>
				{:else if column.key === 'process'}
					{row.process_name || t('common_na')}
				{:else if column.key === 'service'}
					{@render serviceCell(row)}
				{:else if column.key === 'ports'}
					<span class="font-mono text-xs">{ports.get(row.pid) ?? ''}</span>
				{:else if column.key === 'user'}
					{row.user || t('common_na')}
				{:else if column.key === 'command'}
					<span class="block sm:max-w-64"><CommandText value={row.cmdline || t('common_na')} /></span>
				{:else if column.key === 'cpu'}
					<span class="font-mono">{formatPercent(row.cpu_usage)}</span>
				{:else if column.key === 'rss'}
					<span class="font-mono">{formatBytes(row.memory_rss)}</span>
				{:else if column.key === 'memory'}
					<span class="font-mono">{formatPercent(row.memory_usage)}</span>
				{:else if column.key === 'threads'}
					<span class="font-mono">{count(row.num_threads)}</span>
				{:else}
					<LocalTime iso={row.started_at} />
				{/if}
			{/snippet}
		</DataTable>
	{/if}
{/if}
{#if unnamedPorts.length > 0}
	<p class="text-muted-foreground mt-3 text-sm break-words" data-unnamed-ports>{t('proc_unnamed_ports', { ports: unnamedPortsText(unnamedPorts) })}</p>
{/if}
