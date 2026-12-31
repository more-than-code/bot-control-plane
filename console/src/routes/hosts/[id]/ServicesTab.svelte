<script lang="ts">
	import { t } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import { DataTable, searchRows } from '@more-than-code/product-kit-web/data-table';
	import { FilterBar } from '@more-than-code/product-kit-web/filter-bar';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { browser } from '$app/environment';
	import { apiCall } from '$lib/api';
	import type { Host, HostEdge, ServiceRuntime } from '$lib/api-types';
	import { BUILT_INS, builtInChanging, builtInColumns, builtInName, builtInRow, builtInStateBadge, hostJobsRows, isBuiltIn, isJobs, webServerLine, type BuiltInJobsRow, type BuiltInRow } from '$lib/built-in';
	import { portsText } from '$lib/catalog-copies';
	import BuiltInActions from '$lib/components/BuiltInActions.svelte';
	import BuiltInBadge from '$lib/components/BuiltInBadge.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { EDGE_PENDING_REFRESH_MS } from '$lib/edge-routes';
	import { parseHostEdge } from '$lib/edge-shape';
	import {
		HOST_SERVICE_SORT,
		hostHealthStatus,
		hostKindText,
		hostProjectText,
		hostServiceColumns,
		hostServiceHref,
		hostServiceName,
		hostServicesSummary,
		hostServiceState,
		type HostServiceRow,
		type HostServicesTab
	} from '$lib/host-services';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { localConflictMessage } from '$lib/image-spec';
	import { jobGoing, jobKindText, JOBS_REFRESH_MS, jobStateBadge, jobTime, jobWhy, mainJob, parseJobs, type Job } from '$lib/jobs';
	import type { CatalogRunState, ImageDeployState } from '$lib/project-action';
	import { UNKNOWN_RUNTIME } from '$lib/service-actions';
	import { parseHost } from '$lib/shape';
	import { healthSourceLabel } from '$lib/service-view';
	import { CELL_LINK } from '$lib/table-cells';
	import { tableUrl } from '$lib/table-url';
	import { timeZoneSource } from '$lib/time-zone';
	import RuntimeBadge from '../../projects/[id]/RuntimeBadge.svelte';
	import HostServiceActions from './HostServiceActions.svelte';

	/**
	 * What was deployed on the host from a catalog, of every project the person can see (docs/spec-host-programs-on-processes.md),
	 * and what Deploybot itself runs there: its web server (docs/spec-builtin-services.md) and its jobs (docs/spec-builtin-jobs.md).
	 */
	let {
		host,
		edge = null,
		canManage = false,
		services,
		serviceStates = null,
		runResult = null,
		removeResult = null
	}: {
		host: Host;
		/** The web server's detail, for owners and admins of the organization. */
		edge?: HostEdge | null;
		/** An owner or admin of the organization: may deploy and stop the web server. */
		canManage?: boolean;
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
	const table = tableUrl('services');
	const columns = $derived(
		builtInColumns(hostServiceColumns(), (key, row) => {
			if (key === 'service') return builtInName(row.builtIn);
			if (key === 'kind') return t('builtin_kind');
			if (key === 'project') return isJobs(row) ? projectName(row.projectId) : null;
			return key === 'ports' ? portsText(BUILT_INS[row.builtIn].ports) : null;
		})
	);

	/** The host as read again while its web server is on its way up or down. The page's next load replaces it. */
	let fresh = $state.raw<{ base: Host; host: Host; edge: HostEdge | null } | null>(null);
	const now = $derived(fresh?.base === host ? fresh : { host, edge });
	const webServer = $derived(webServerLine(now.host, { edge: now.edge, goneAt: services.webServerGoneAt }));

	/** The jobs as read again while one runs or waits. */
	let jobsRead = $state.raw<{ base: Job[]; items: Job[] } | null>(null);
	const jobs = $derived(jobsRead?.base === services.jobs ? jobsRead.items : services.jobs);
	const jobsGoing = $derived(jobs.some(jobGoing));
	const projectName = (id: string) => services.jobProjects[id]?.name || t('hsvc_other_project');

	const builtIns = $derived<BuiltInRow[]>(webServer ? [builtInRow('web-server', [webServer]), ...hostJobsRows(jobs)] : hostJobsRows(jobs));
	const builtInMoving = $derived(webServer != null && builtInChanging([webServer]));
	const rows = $derived<(HostServiceRow | BuiltInRow)[]>([...services.rows, ...builtIns]);
	const shown = $derived(searchRows(rows, columns, table.values.q));
	const summary = $derived.by(() => {
		const text = hostServicesSummary(services.rows);
		const count = (now.host.edge?.enabled ? 1 : 0) + hostJobsRows(jobs).length;
		return count > 0 ? t('builtin_summary', { summary: text, count }) : text;
	});

	$effect(() => {
		if (!browser || !builtInMoving) return;
		const base = host;
		const path = `/v1/hosts/${base.id}`;
		return startHostsRefresh({
			doc: document,
			ms: EDGE_PENDING_REFRESH_MS,
			refresh: async () => {
				const [nextHost, nextEdge] = await Promise.all([apiCall(fetch, path), canManage ? apiCall(fetch, `${path}/edge`) : null]);
				const parsed = parseHost(nextHost);
				if (parsed && base === host) fresh = { base, host: parsed, edge: parseHostEdge(nextEdge) };
			}
		});
	});

	$effect(() => {
		if (!browser || !jobsGoing) return;
		const base = services.jobs;
		const path = `/v1/hosts/${host.id}/jobs`;
		return startHostsRefresh({
			doc: document,
			ms: JOBS_REFRESH_MS,
			refresh: async () => {
				const next = parseJobs(await apiCall(fetch, path));
				if (next && base === services.jobs) jobsRead = { base, items: next };
			}
		});
	});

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
			if (Object.keys(value).length > 0) statesNote = t('catalog_states_updated');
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

<h2 id="services-heading" class="mb-1 text-base font-medium">{t('catalog_services')}</h2>
<p class="sr-only" role="status">{statesNote}</p>
{#if services.message}
	<Notice tone="error"><MessageText text={services.message} /></Notice>
{:else}
	<p class="text-muted-foreground mb-3 text-sm" data-services-summary>{summary}</p>
	{#if services.rows.length === 0 && builtIns.length > 0}
		<p class="text-muted-foreground mb-3 text-sm" data-services-none>{t('hsvc_none')}</p>
	{/if}
	{#each services.notes as note (note.text)}
		<div class="mb-3"><Notice tone="info">{t(note.text, { count: note.count })}</Notice></div>
	{/each}
	{#if removeResult?.message}
		<div id={REMOVE_NOTICE_ID} tabindex="-1" class="focus-visible:ring-ring mb-3 max-w-full min-w-0 break-words focus-visible:ring-3">
			<Notice tone={removeResult.stillRunning || removeResult.conflict ? 'info' : 'error'}>
				{removeResult.name}: {localConflictMessage(removeResult.message, removeResult.conflict ?? null, zones?.current)}
			</Notice>
		</div>
	{/if}
	<FilterBar
		bind:query={() => table.values.q, (next) => (table.values.q = next)}
		searchLabel={t('hsvc_search')}
		count={shown.length}
		total={rows.length}
		active={table.values.q !== ''}
		onclear={() => table.reset(['q'])}
	/>
	<DataTable
		rows={shown}
		{columns}
		label={t('catalog_services')}
		empty={t('hsvc_none')}
		emptyFiltered={t('hsvc_no_match')}
		total={rows.length}
		rowKey={(row) => row.id}
		defaultSort={HOST_SERVICE_SORT}
		pageSize={25}
		resetOn={[table.values.q]}
		bind:sort={() => table.sort, (next) => (table.sort = next)}
		bind:page={() => table.page, (next) => (table.page = next)}
	>
		{#snippet cell(row, column)}
			{#if isBuiltIn(row)}
				{@render builtInCell(row, column.key)}
			{:else if column.key === 'service'}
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

{#snippet builtInCell(row: BuiltInRow, column: string)}
	{#if column === 'service'}
		<span title={t(BUILT_INS[row.builtIn].about)} data-built-in={row.builtIn}>{builtInName(row.builtIn)}</span>
	{:else if column === 'kind'}
		<BuiltInBadge />
	{:else if isJobs(row)}
		{@render jobsCell(row, column)}
	{:else if column === 'state'}
		{@const line = row.lines[0]}
		{@const badge = builtInStateBadge(line.state)}
		<RuntimeBadge status={badge.tone} text={badge.text} detail={line.detail} />
	{:else if column === 'ports'}
		<span class="font-mono text-xs">{portsText(BUILT_INS[row.builtIn].ports)}</span>
	{:else if column === 'actions'}
		{#if canManage}<BuiltInActions line={row.lines[0]} canStop />{/if}
	{:else}
		<span class="text-muted-foreground">—</span>
	{/if}
{/snippet}

{#snippet jobsCell(row: BuiltInJobsRow, column: string)}
	{@const job = mainJob(row.jobs ?? [])}
	{#if column === 'project'}
		{#if services.jobProjects[row.projectId]?.canOpen}
			<a class={CELL_LINK} href="/projects/{row.projectId}?tab=catalog" data-sveltekit-preload-data="off">{projectName(row.projectId)}</a>
		{:else}
			<span class="text-muted-foreground">{projectName(row.projectId)}</span>
		{/if}
	{:else if column === 'state' && job}
		{@const badge = jobStateBadge(job.state)}
		{@const at = jobTime(job)}
		<span class="inline-flex flex-wrap items-center gap-x-2">
			<RuntimeBadge status={badge.tone} text={badge.text} detail={jobWhy(job)} />
			{#if at}<span class="text-muted-foreground text-xs">{jobKindText(job.kind)} · <LocalTime iso={at} /></span>{/if}
		</span>
	{:else if column !== 'actions'}
		<span class="text-muted-foreground">—</span>
	{/if}
{/snippet}

{#snippet stateCell(row: HostServiceRow)}
	{@const state = hostServiceState(row, runtimeOf(row))}
	{#if state.goneSince}
		<span class="text-muted-foreground">{state.text} <LocalTime iso={state.goneSince} /></span>
	{:else}
		<span class="inline-flex flex-wrap items-center gap-x-2">
			<RuntimeBadge status={state.tone} text={state.text} loading={state.loading} detail={state.detail} lastSeen={row.last_seen_at} />
			{#if state.restarts}
				<span class="text-muted-foreground text-xs whitespace-nowrap">{t('copy_restarts', { count: state.restarts })}</span>
			{/if}
		</span>
	{/if}
{/snippet}
