<script lang="ts">
	import { untrack } from 'svelte';
	import { t, textParts } from '$lib/i18n';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { browser } from '$app/environment';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { SectionNav } from '@more-than-code/product-kit-web/section-nav';
	import CheckImages from './CheckImages.svelte';
	import { canRemoveCopy, checkDockerMissing, checkItemConnections, checkItemFacts, checkItemKind, checkItemName, checkItemNotes, goneImages, imageResultLines, type HostCheck, type HostCheckItem, type ImageResult } from '$lib/host-check';
	import { formatDecimalBytes } from '$lib/format';
	import { tableUrl, type TableUrl } from '$lib/table-url';
	import { toastContainerRemoved } from '$lib/success-toast';
	import { actionUrlFrom } from '$lib/url';
	import { randomUuid } from '$lib/uuid';

	/**
	 * What is on the host that no catalog entry made (api-v1 v1.87, docs/spec-host-check.md). The check only reports;
	 * what the person then ticks or removes goes through its own confirmation (v1.89).
	 */
	let {
		online,
		hostName,
		report = null,
		message = null,
		imageResults = null,
		copyRemoved = null,
		cleanupMessage = null
	}: {
		online: boolean;
		hostName: string;
		/** The last check's report, from the form action. */
		report?: HostCheck | null;
		/** Why the last check failed. */
		message?: string | null;
		/** What the last delete did to each image. */
		imageResults?: ImageResult[] | null;
		/** The previous copy that was just removed. */
		copyRemoved?: string | null;
		/** Why the last delete or remove failed. */
		cleanupMessage?: string | null;
	} = $props();

	let checking = $state(false);
	/** The last report stays on the page when a later check fails; its own time says how old it is. */
	// svelte-ignore state_referenced_locally
	let kept = $state.raw(report);
	$effect.pre(() => {
		if (report) kept = report;
	});
	/** Deleted since the check, by image id or container name. A new check forgets them. */
	// svelte-ignore state_referenced_locally
	let gone = $state.raw<{ of: HostCheck | null; names: Set<string> }>({ of: kept, names: new Set() });
	$effect.pre(() => {
		const names = [...goneImages(imageResults ?? []), ...(copyRemoved ? [copyRemoved] : [])];
		const before = untrack(() => gone);
		if (before.of === kept && names.every((name) => before.names.has(name))) return;
		gone = { of: kept, names: new Set([...(before.of === kept ? before.names : []), ...(report ? [] : names)]) };
	});
	const items = $derived(kept?.items.filter((item) => !gone.names.has(item.image?.id ?? item.name)) ?? []);
	type Deleted = { lines: string[]; all: boolean };
	function deleted(results: ImageResult[] | null): Deleted | null {
		return results && kept ? { lines: imageResultLines(results, kept.items), all: results.every(({ result }) => result === 'removed') } : null;
	}
	/** The last delete's result stays while the check runs again for the new totals. */
	// svelte-ignore state_referenced_locally
	let lastDelete = $state.raw(deleted(imageResults));
	$effect.pre(() => {
		if (imageResults) lastDelete = untrack(() => deleted(imageResults));
		else if (cleanupMessage) lastDelete = null;
	});
	let checkForm = $state<HTMLFormElement | null>(null);
	let deleting = $state(false);
	/** One key for each removal, so a repeated click asks the host once. */
	let removeKey = $state('');
	$effect(() => {
		void copyRemoved;
		void cleanupMessage;
		if (browser) removeKey = randomUuid();
	});

	const look = $derived(items.filter((item) => item.worth_a_look));
	const outside = $derived(items.filter((item) => item.section === 'outside_catalog'));
	const programs = $derived(items.filter((item) => item.section === 'programs'));
	const images = $derived(items.filter((item) => item.kind === 'image'));
	const stopped = $derived(items.filter((item) => item.section === 'docker' && item.kind !== 'image'));
	/** The report's lists in their order; Docker's own two stand under its name. */
	const sections = $derived.by(() => {
		if (!kept) return [];
		const answered = !('error' in kept.docker);
		const docker = [
			...(kept.cleanup.listed || answered ? [{ id: 'check-images-heading', label: t('hcheck_images_heading') }] : []),
			...(answered ? [{ id: 'check-stopped-heading', label: t('hcheck_stopped_heading') }] : [])
		];
		return [
			{
				items: [
					{ id: 'check-look-heading', label: t('hcheck_look') },
					{ id: 'check-outside-heading', label: t('hcheck_outside') },
					{ id: 'check-programs-heading', label: t('hcheck_programs') },
					...(docker.length === 0 ? [{ id: 'check-docker-heading', label: t('hcheck_docker') }] : [])
				]
			},
			...(docker.length > 0 ? [{ heading: t('hcheck_docker'), items: docker }] : [])
		];
	});
	const columns = $derived<Column<HostCheckItem>[]>([
		{ key: 'name', label: t('hcheck_name'), class: 'sm:w-1/3' },
		{ key: 'known', label: t('hcheck_known'), class: 'sm:w-1/3' },
		{ key: 'note', label: t('hcheck_note') }
	]);
	const withRemove = $derived<Column<HostCheckItem>[]>([...columns, { key: 'actions', label: t('common_actions'), srLabel: true }]);
	/** What the image list leaves out, and why nothing in it can be ticked. */
	const imageNote = $derived.by(() => {
		if (!kept) return '';
		const { state, listed, more } = kept.cleanup;
		if (state === 'agent_too_old') return `${t('hcheck_docker_top')} ${t('hcheck_del_old')}`;
		if (!listed) return t('hcheck_images_failed');
		return [more ? t('hcheck_images_more') : '', state === 'off' ? t('hcheck_del_off') : ''].filter(Boolean).join(' ');
	});
	const tables = {
		look: tableUrl('check-look'),
		outside: tableUrl('check-outside'),
		programs: tableUrl('check-programs'),
		stopped: tableUrl('check-stopped')
	};
</script>

{#snippet checkCell(row: HostCheckItem, column: Column<HostCheckItem>)}
	{#if column.key === 'name'}
		<span class="block min-w-0 font-medium [overflow-wrap:anywhere] whitespace-normal">{checkItemName(row)}</span>
		<span class="text-muted-foreground block text-xs font-normal [overflow-wrap:anywhere] whitespace-normal">{checkItemKind(row)}</span>
	{:else if column.key === 'known'}
		<span class="text-muted-foreground block whitespace-normal">{kept ? checkItemFacts(row, kept.at) : ''}</span>
		<span class="text-muted-foreground block whitespace-normal empty:hidden">{kept ? checkItemConnections(row, kept.at) : ''}</span>
	{:else}
		{#each checkItemNotes(row) as note (note.text)}
			<span class="block whitespace-normal">{#if note.label}<Badge variant="secondary" tone={note.look ? 'warning' : 'neutral'}>{note.label}</Badge>{' '}{/if}<span class="text-sm">{note.text}</span></span>
		{:else}
			{#if row.kind === 'image'}<span class="block whitespace-normal">{t(row.image && !row.image.pullable ? 'hcheck_no_registry' : 'hcheck_no_container')}</span>{:else}<span class="text-muted-foreground">—</span>{/if}
		{/each}
	{/if}
{/snippet}

{#snippet list(rows: HostCheckItem[], label: string, empty: string, table: TableUrl<Record<never, string>>)}
	{@const removable = rows.some((row) => canRemoveCopy(row, items))}
	<DataTable {rows} columns={removable ? withRemove : columns} {label} {empty} rowKey={(row) => row.key} pageSize={25} bind:page={() => table.page, (next) => (table.page = next)}>
		{#snippet cell(row, column)}
			{#if column.key !== 'actions'}
				{@render checkCell(row, column)}
			{:else if canRemoveCopy(row, items)}
				<ConfirmAction
					id="remove-copy-{table === tables.look ? 'look' : 'outside'}-{row.key}"
					action={actionUrlFrom(page.url, 'removeCopy')}
					label={t('hsvc_remove')}
					rowLabel={t('hsvc_remove_name', { name: row.name })}
					confirmLabel={t('hsvc_remove_name', { name: row.name })}
					message={t('hcheck_remove_copy', { host: hostName, entry: row.entry ?? '' })}
					icon={Trash2}
					destructive
					disabled={!online}
					hidden={[
						{ name: 'project_id', value: row.project ?? '' },
						{ name: 'entry', value: row.entry ?? '' },
						{ name: 'container', value: row.name },
						{ name: 'idempotency_key', value: removeKey }
					]}
					closeOnFailure
					failureFocusId="check-cleanup-message"
					pendingLabel={t('hsvc_removing')}
					onSuccess={() => toastContainerRemoved(row.name, hostName)}
				/>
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
		bind:this={checkForm}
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
<p class="text-muted-foreground mb-3 text-sm empty:hidden" role="status">{#if checking}{t('hcheck_wait')}{:else if kept}{#each textParts('hcheck_checked', { counts: t('hcheck_counts', { found: items.length, look: look.length }) }) as part, index (index)}{#if part.name}<LocalTime iso={kept.at} />{:else}{part.text}{/if}{/each}{/if}</p>
{#if message && !checking}
	<div class="mb-3"><Notice tone="error"><MessageText text={message} /></Notice></div>
{/if}
<div id="check-cleanup-message" tabindex="-1" class="mb-3 empty:hidden">{#if cleanupMessage && !deleting}<Notice tone="error"><MessageText text={cleanupMessage} /></Notice>{/if}</div>
{#if kept}
	{#if lastDelete && !deleting}
		<div class="mb-3">
			<Notice tone={lastDelete.all ? 'success' : 'info'}>
				{#each lastDelete.lines as line, index (index)}<span class="block [overflow-wrap:anywhere]">{line}</span>{/each}
			</Notice>
		</div>
	{/if}
	<Notice tone="info">{t('hcheck_not_scan')}</Notice>

	<div class="mt-6">
		<SectionNav inTab {sections} class="[&>:first-child]:mt-0">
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
			{/if}
			{#if kept.cleanup.listed || !('error' in kept.docker)}
				<h4 id="check-images-heading" class="mt-4 mb-2 text-sm font-medium">{t('hcheck_images_heading')}</h4>
				{#if imageNote}<p class="text-muted-foreground mb-2 text-sm">{imageNote}</p>{/if}
				<CheckImages
					rows={images}
					{columns}
					cell={checkCell}
					empty={t(kept.cleanup.listed ? 'hcheck_images_none' : 'hcheck_docker_none')}
					{hostName}
					{online}
					canDelete={kept.cleanup.state === 'on' && kept.cleanup.listed}
					failureFocusId="check-cleanup-message"
					onSubmitting={(active) => (deleting = active)}
					onDeleted={() => checkForm?.requestSubmit()}
				/>
			{/if}
			{#if !('error' in kept.docker)}
				<h4 id="check-stopped-heading" class="mt-4 mb-2 text-sm font-medium">{t('hcheck_stopped_heading')}</h4>
				{#if stopped.length > 0}<p class="text-muted-foreground mb-2 text-sm">{t('hcheck_stopped_top')}</p>{/if}
				{@render list(stopped, t('hcheck_stopped_heading'), t('hcheck_docker_none'), tables.stopped)}
			{/if}
		</SectionNav>
	</div>
{/if}
