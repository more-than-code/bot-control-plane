<script lang="ts">
	import { t, textParts } from '$lib/i18n';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { checkDockerMissing, checkItemConnections, checkItemFacts, checkItemKind, checkItemName, checkItemNotes, type HostCheck, type HostCheckItem } from '$lib/host-check';
	import { formatDecimalBytes } from '$lib/format';
	import { tableUrl, type TableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';

	/** What is on the host that no catalog entry made (api-v1 v1.87, docs/spec-host-check.md). It only reports. */
	let {
		online,
		report = null,
		message = null
	}: {
		online: boolean;
		/** The last check's report, from the form action. */
		report?: HostCheck | null;
		/** Why the last check failed. */
		message?: string | null;
	} = $props();

	let checking = $state(false);
	/** The last report stays on the page when a later check fails; its own time says how old it is. */
	// svelte-ignore state_referenced_locally
	let kept = $state.raw(report);
	$effect.pre(() => {
		if (report) kept = report;
	});

	const look = $derived(kept?.items.filter((item) => item.worth_a_look) ?? []);
	const outside = $derived(kept?.items.filter((item) => item.section === 'outside_catalog') ?? []);
	const programs = $derived(kept?.items.filter((item) => item.section === 'programs') ?? []);
	const docker = $derived(kept?.items.filter((item) => item.section === 'docker') ?? []);
	const columns = $derived<Column<HostCheckItem>[]>([
		{ key: 'name', label: t('hcheck_name'), class: 'sm:w-1/3' },
		{ key: 'known', label: t('hcheck_known'), class: 'sm:w-1/3' },
		{ key: 'note', label: t('hcheck_note') }
	]);
	const tables = {
		look: tableUrl('check-look'),
		outside: tableUrl('check-outside'),
		programs: tableUrl('check-programs'),
		docker: tableUrl('check-docker')
	};
</script>

{#snippet list(rows: HostCheckItem[], label: string, empty: string, table: TableUrl<Record<never, string>>)}
	<DataTable {rows} {columns} {label} {empty} rowKey={(row) => row.key} pageSize={25} bind:page={() => table.page, (next) => (table.page = next)}>
		{#snippet cell(row, column)}
			{#if column.key === 'name'}
				<span class="block min-w-0 font-medium [overflow-wrap:anywhere] whitespace-normal">{checkItemName(row)}</span>
				<span class="text-muted-foreground block text-xs font-normal whitespace-normal">{checkItemKind(row)}</span>
			{:else if column.key === 'known'}
				<span class="text-muted-foreground block whitespace-normal">{kept ? checkItemFacts(row, kept.at) : ''}</span>
				<span class="text-muted-foreground block whitespace-normal empty:hidden">{kept ? checkItemConnections(row, kept.at) : ''}</span>
			{:else}
				{@const notes = checkItemNotes(row)}
				{#each notes as note (note.label)}
					<span class="block whitespace-normal"><Badge variant="secondary" tone={note.look ? 'warning' : 'neutral'}>{note.label}</Badge> <span class="text-sm">{note.text}</span></span>
				{:else}
					{#if row.kind === 'image'}{t('hcheck_no_container')}{:else}<span class="text-muted-foreground">—</span>{/if}
				{/each}
			{/if}
		{/snippet}
	</DataTable>
{/snippet}

{#snippet heading(id: string, text: string, count: number | null)}
	<h3 {id} class="mt-6 mb-2 text-base font-medium">{text}{#if count != null}<span class="text-muted-foreground text-sm font-normal">{' · '}{count}</span>{/if}</h3>
{/snippet}

<h2 class="sr-only">{t('hcheck_tab')}</h2>
<div class="mb-3 grid gap-3 sm:flex sm:items-start sm:justify-between">
	<p class="text-muted-foreground max-w-prose text-sm">{t('hcheck_about')}</p>
	<form
		method="POST"
		action={actionUrlFrom(page.url, 'check')}
		class="shrink-0"
		use:enhance={() => {
			checking = true;
			return async ({ update }) => {
				await update();
				checking = false;
			};
		}}
	>
		<Button type="submit" class="max-sm:min-h-11 max-sm:w-full" disabled={!online || checking} aria-describedby={online ? undefined : 'check-offline'}>{checking ? t('hcheck_running') : t('hcheck_run')}</Button>
	</form>
</div>
{#if !online}
	<p id="check-offline" class="mb-3 text-sm" data-check-offline>{t('hcheck_offline')}</p>
{/if}
<p class="text-muted-foreground mb-3 text-sm empty:hidden" role="status">{#if checking}{t('hcheck_wait')}{:else if kept}{#each textParts('hcheck_checked', { counts: t('hcheck_counts', { found: kept.items.length, look: look.length }) }) as part, index (index)}{#if part.name}<LocalTime iso={kept.at} />{:else}{part.text}{/if}{/each}{/if}</p>
{#if message && !checking}
	<div class="mb-3"><Notice tone="error"><MessageText text={message} /></Notice></div>
{/if}
{#if kept}
	<Notice tone="info">{t('hcheck_not_scan')}</Notice>

	{@render heading('check-look-heading', t('hcheck_look'), look.length)}
	{@render list(look, t('hcheck_look'), t('hcheck_look_none'), tables.look)}

	{@render heading('check-outside-heading', t('hcheck_outside'), outside.length)}
	{@render list(outside, t('hcheck_outside'), t('hcheck_outside_none'), tables.outside)}

	{@render heading('check-programs-heading', t('hcheck_programs'), programs.length)}
	{@render list(programs, t('hcheck_programs'), t('hcheck_programs_none'), tables.programs)}

	{@render heading('check-docker-heading', t('hcheck_docker'), null)}
	{#if 'error' in kept.docker}
		<Notice tone="info">{checkDockerMissing(kept.docker.error)}</Notice>
	{:else}
		<p class="text-muted-foreground mb-2 text-sm">
			{t('hcheck_images', { count: kept.docker.images_unused, size: formatDecimalBytes(kept.docker.reclaimable) })} · {t('hcheck_stopped', { count: kept.docker.containers_stopped })}
		</p>
		{#if docker.length > 0}<p class="text-muted-foreground mb-2 text-sm">{t('hcheck_docker_top')}</p>{/if}
		{@render list(docker, t('hcheck_docker'), t('hcheck_docker_none'), tables.docker)}
	{/if}
{/if}
