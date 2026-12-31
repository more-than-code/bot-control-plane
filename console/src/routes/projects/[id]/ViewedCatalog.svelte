<script lang="ts">
	import { page } from '$app/state';
	import type { ServiceRuntime } from '$lib/api-types';
	import { copyState, copyStateText, STATUS_READ_LIMIT, type CopyState } from '$lib/catalog-copies';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { routeUrl } from '$lib/edge-routes';
	import { t } from '$lib/i18n';
	import type { ListLoad } from '$lib/request-api';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import type { ViewedCopy, ViewedEntry, ViewedHost, ViewedRoute } from '$lib/viewed-project';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import LogsDrawer from '$lib/components/LogsDrawer.svelte';
	import RuntimeBadge from './RuntimeBadge.svelte';
	import ViewedHistory from './ViewedHistory.svelte';

	/**
	 * The apps of a project that is only open to one's organization (docs/spec-personal-spaces.md, "Console"): what runs
	 * where, its address and its history, and the logs where the app's permissions give them to viewers. Nothing changes.
	 */
	let {
		projectId,
		viewed,
		serviceStates = null
	}: {
		projectId: string;
		viewed: {
			hosts: ListLoad<ViewedHost>;
			entries: ListLoad<ViewedEntry>;
			routes: ListLoad<ViewedRoute>;
			copies: Record<string, ViewedCopy[]>;
			copiesMessage: string | null;
			copiesOmitted: number;
			copiesCapped: boolean;
			statusCapped: boolean;
		};
		/** Container states by service id, streamed after the page. Never rejects. */
		serviceStates?: Promise<Record<string, ServiceRuntime>> | null;
	} = $props();

	let states = $state.raw<Record<string, ServiceRuntime> | null>(null);
	$effect(() => {
		let live = true;
		states = null;
		void Promise.resolve(serviceStates ?? {}).then((read) => {
			if (live) states = read;
		});
		return () => (live = false);
	});

	const TONES: Record<CopyState, string> = { running: 'up', unhealthy: 'down', stopped: 'stopped', noStatus: 'unknown', loading: 'unknown' };
	const stateOf = (copy: ViewedCopy) => copyState(copy, copy.runtime ?? (states ? states[copy.id] : null));
	const copiesOf = (entry: ViewedEntry) => (Object.hasOwn(viewed.copies, entry.name) ? viewed.copies[entry.name] : []);
	const routesOf = (entry: ViewedEntry) => viewed.routes.items.filter((route) => route.entry === entry.name);

	const table = tableUrl('apps');
	const columns = $derived<Column<ViewedEntry>[]>([
		{ key: 'name', label: t('catalog_name_column'), class: 'whitespace-normal' },
		{ key: 'copies', label: t('view_runs_on'), class: 'whitespace-normal' },
		...(viewed.routes.items.length > 0 ? [{ key: 'routes', label: t('route_title'), class: 'whitespace-normal' }] : []),
		{ key: 'deployed', label: t('catalog_last_deployed') },
		{ key: 'history', label: t('deploy_history'), srLabel: true }
	]);
</script>

{#each [viewed.copiesCapped ? null : viewed.copiesMessage, viewed.routes.message] as message, index (index)}
	{#if message && !viewed.entries.message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
{/each}
{#if viewed.copiesCapped}<Notice tone="info">{t('catalog_copies_capped')}</Notice>{/if}
{#if viewed.statusCapped}<Notice tone="info">{t('catalog_states_capped', { count: STATUS_READ_LIMIT })}</Notice>{/if}
{#if viewed.entries.message}
	<Notice tone="error"><MessageText text={viewed.entries.message} /></Notice>
{:else}
	{#if viewed.entries.omitted > 0}<p class="text-muted-foreground mb-2 text-sm">{t('common_rows_omitted', { count: viewed.entries.omitted })}</p>{/if}
	{#if viewed.entries.truncated || viewed.routes.truncated}<p class="text-muted-foreground mb-2 text-sm">{t('common_more_items')}</p>{/if}
	{#if viewed.copiesOmitted > 0}<p class="text-muted-foreground mb-2 text-sm">{t('catalog_copies_omitted', { count: viewed.copiesOmitted })}</p>{/if}
	<DataTable
		rows={viewed.entries.items}
		{columns}
		label={t('catalog_title')}
		empty={t('view_none')}
		rowKey={(entry) => entry.id}
		pageSize={25}
		bind:page={() => table.page, (next) => (table.page = next)}
	>
		{#snippet cell(entry, column)}
			{#if column.key === 'name'}
				<div class="font-medium break-all">{entry.name}</div>
				{#if entry.image}<div class="text-muted-foreground font-mono text-xs break-all">{entry.image}</div>{/if}
			{:else if column.key === 'copies'}
				{@const copies = copiesOf(entry)}
				{#if copies.length === 0}
					<span class="text-muted-foreground">{viewed.copiesMessage ? t('common_na') : t('copy_not_deployed')}</span>
				{:else}
					<ul class="grid gap-1">
						{#each copies as copy (copy.id)}
							{@const state = stateOf(copy)}
							<li class="flex min-w-0 flex-wrap items-center gap-x-2" data-viewed-copy={copy.id}>
								<span class="break-all">{copy.host_name}</span>
								<RuntimeBadge status={TONES[state]} text={state === 'loading' ? null : copyStateText(state)} loading={state === 'loading'} detail="" />
								{#if entry.logs && copy.host_id}
									<LogsDrawer
										entryName={entry.name}
										entryKind={entry.kind}
										hostId={copy.host_id}
										hostName={copy.host_name}
										action={actionUrlFrom(page.url, 'catalogLogs')}
									/>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			{:else if column.key === 'routes'}
				<ul class="grid gap-1">
					{#each routesOf(entry) as route (routeUrl(route))}
						<li class="font-mono text-xs break-all">{routeUrl(route)}</li>
					{:else}
						<li class="text-muted-foreground">{t('common_na')}</li>
					{/each}
				</ul>
			{:else if column.key === 'deployed'}
				{#if entry.last_deployed_at}<LocalTime iso={entry.last_deployed_at} />{:else}{t('catalog_never')}{/if}
			{:else if entry.kind === 'image'}
				<ViewedHistory {projectId} name={entry.name} hosts={viewed.hosts.items} />
			{/if}
		{/snippet}
	</DataTable>
{/if}
