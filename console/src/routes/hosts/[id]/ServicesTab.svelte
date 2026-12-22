<script lang="ts">
	import { DataTable, searchRows } from '@more-than-code/product-kit-web/data-table';
	import { FilterBar } from '@more-than-code/product-kit-web/filter-bar';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Select from '@more-than-code/product-kit-web/select';
	import type { ServiceRuntime } from '$lib/api-types';
	import { portsText } from '$lib/catalog-copies';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import {
		filterHostServices,
		HOST_SERVICE_COLUMNS,
		HOST_SERVICE_FILTERS,
		HOST_SERVICE_SORT,
		hostHealthStatus,
		hostKindText,
		hostProjectText,
		hostServiceFilter,
		hostServiceHref,
		hostServiceName,
		hostServicesSummary,
		hostServiceState,
		type HostServiceRow,
		type HostServicesTab
	} from '$lib/host-services';
	import { localConflictMessage, STILL_RUNNING } from '$lib/image-spec';
	import type { CatalogRunState, ImageDeployState } from '$lib/project-action';
	import { UNKNOWN_RUNTIME } from '$lib/service-actions';
	import { healthSourceLabel } from '$lib/service-view';
	import { CELL_LINK } from '$lib/table-cells';
	import { tableUrl } from '$lib/table-url';
	import { timeZoneSource } from '$lib/time-zone';
	import RuntimeBadge from '../../projects/[id]/RuntimeBadge.svelte';
	import HostServiceActions from './HostServiceActions.svelte';

	/** Every service on the host, of every project the person can see (docs/spec-host-services-tab.md). */
	let {
		services,
		serviceStates = null,
		runResult = null,
		removeResult = null
	}: {
		services: HostServicesTab;
		/** Streamed container states by service id. Rows waiting for one show a spinner. */
		serviceStates?: Promise<Record<string, ServiceRuntime>> | Record<string, ServiceRuntime> | null;
		/** The last start, stop or restart on this page. */
		runResult?: CatalogRunState | null;
		/** The last Remove container on this page. */
		removeResult?: ImageDeployState | null;
	} = $props();

	const REMOVE_NOTICE_ID = 'host-services-remove-notice';
	const zones = timeZoneSource();
	const table = tableUrl('services', { show: '' });
	const filter = $derived(hostServiceFilter(table.values.show));
	const filterLabel = $derived(HOST_SERVICE_FILTERS.find((option) => option.value === filter)?.label);
	const shown = $derived(searchRows(filterHostServices(services.rows, filter), HOST_SERVICE_COLUMNS, table.values.q));

	/**
	 * The last answered states and the load they came from. A reload keeps them until the new read answers, so open
	 * dialogs stay put; a row missing from them while the new read is pending shows a spinner.
	 */
	let states = $state<Record<string, ServiceRuntime> | null>(null);
	let statesFrom = $state.raw<unknown>(undefined);
	const statesPending = $derived(statesFrom !== serviceStates);
	/** One polite line for screen readers when the states have been read. */
	let statesNote = $state('');

	$effect(() => {
		const source = serviceStates;
		let live = true;
		const settle = (value: Record<string, ServiceRuntime>) => {
			if (!live) return;
			states = value;
			statesFrom = source;
			if (Object.keys(value).length > 0) statesNote = 'Service states updated.';
		};
		Promise.resolve(source ?? {}).then(settle, () => settle({}));
		return () => {
			live = false;
		};
	});

	function runtimeOf(row: HostServiceRow): ServiceRuntime | null {
		const known = row.runtime ?? states?.[row.id];
		if (known) return known;
		return statesPending ? null : UNKNOWN_RUNTIME;
	}
</script>

<h2 id="services-heading" class="mb-1 text-base font-medium">Services</h2>
<p class="sr-only" role="status">{statesNote}</p>
{#if services.message}
	<Notice tone="error">{services.message}</Notice>
{:else}
	<p class="text-muted-foreground mb-3 text-sm" data-services-summary>{hostServicesSummary(services.rows)}</p>
	{#each services.notes as note (note)}
		<div class="mb-3"><Notice tone="info">{note}</Notice></div>
	{/each}
	{#if removeResult?.message}
		<div id={REMOVE_NOTICE_ID} tabindex="-1" class="focus-visible:ring-ring mb-3 max-w-full min-w-0 break-words focus-visible:ring-3">
			<Notice tone={removeResult.message === STILL_RUNNING || removeResult.conflict ? 'info' : 'error'}>
				{removeResult.name}: {localConflictMessage(removeResult.message, removeResult.conflict ?? null, zones?.current)}
			</Notice>
		</div>
	{/if}
	<FilterBar
		bind:query={() => table.values.q, (next) => (table.values.q = next)}
		searchLabel="Search service, project, kind or port"
		count={shown.length}
		total={services.rows.length}
		changed={table.changed(['show'])}
		active={table.changed(['q', 'show']) > 0}
		onclear={() => table.reset(['q', 'show'])}
	>
		{#snippet fields()}
			<div class="grid min-w-0 gap-1.5 sm:w-56">
				<Label for="services-show">Show</Label>
				<Select.Root type="single" value={filter} onValueChange={(value) => (table.values.show = value === 'all' ? '' : value)}>
					<Select.Trigger id="services-show" class="w-full min-w-0">
						<Select.Value class="min-w-0 truncate" placeholder="All">{filterLabel}</Select.Value>
					</Select.Trigger>
					<Select.Content>
						{#each HOST_SERVICE_FILTERS as option (option.value)}
							<Select.Item value={option.value}>{option.label}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</div>
		{/snippet}
	</FilterBar>
	<DataTable
		rows={shown}
		columns={HOST_SERVICE_COLUMNS}
		label="Services"
		empty="No services seen on this host yet."
		emptyFiltered="No services match this search or filter."
		total={services.rows.length}
		rowKey={(row) => row.id}
		defaultSort={HOST_SERVICE_SORT}
		pageSize={25}
		resetOn={[table.values.q, table.values.show]}
		bind:sort={() => table.sort, (next) => (table.sort = next)}
		bind:page={() => table.page, (next) => (table.page = next)}
	>
		{#snippet cell(row, column)}
			{#if column.key === 'service'}
				{@const href = hostServiceHref(row)}
				{#if href}
					<!-- No hover preload: the Catalog & services load reads container status from the hosts. -->
					<a class={CELL_LINK} {href} data-sveltekit-preload-data="off">{hostServiceName(row)}</a>
				{:else}
					{hostServiceName(row)}
				{/if}
			{:else if column.key === 'project'}
				{#if row.project}
					<a class={CELL_LINK} href="/projects/{row.project.id}">{hostProjectText(row)}</a>
				{:else}
					<span class="text-muted-foreground">{hostProjectText(row)}</span>
				{/if}
			{:else if column.key === 'kind'}
				{hostKindText(row)}
			{:else if column.key === 'state'}
				{@render stateCell(row)}
			{:else if column.key === 'health'}
				{@const health = hostHealthStatus(row)}
				{#if health}
					<RuntimeBadge status={health} detail="" hint={healthSourceLabel(row)} />
				{:else}
					<span class="text-muted-foreground">—</span>
				{/if}
			{:else if column.key === 'ports'}
				<span class="font-mono text-xs">{portsText(row.ports) || '—'}</span>
			{:else}
				<HostServiceActions row={row} runtime={runtimeOf(row)} {runResult} removeResultId={removeResult?.resultId ?? null} failureFocusId={REMOVE_NOTICE_ID} />
			{/if}
		{/snippet}
	</DataTable>
{/if}

{#snippet stateCell(row: HostServiceRow)}
	{@const state = hostServiceState(row, runtimeOf(row))}
	{#if state.goneSince}
		<span class="text-muted-foreground">{state.text} <LocalTime iso={state.goneSince} /></span>
	{:else}
		<span class="inline-flex flex-wrap items-center gap-x-2">
			<RuntimeBadge status={state.tone} text={state.text} loading={state.loading} detail={state.detail} lastSeen={row.last_seen_at} />
			{#if state.restarts}
				<span class="text-muted-foreground text-xs whitespace-nowrap">{state.restarts} {state.restarts === 1 ? 'restart' : 'restarts'}</span>
			{/if}
		</span>
	{/if}
{/snippet}
