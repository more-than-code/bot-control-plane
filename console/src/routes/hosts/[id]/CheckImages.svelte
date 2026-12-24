<script lang="ts">
	import type { Snippet } from 'svelte';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { page } from '$app/state';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { formatDecimalBytes } from '$lib/format';
	import { IMAGE_CLEANUP_MAX, imageChoice, type HostCheckItem } from '$lib/host-check';
	import { t } from '$lib/i18n';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';

	/** The images no container uses, with tick boxes and Delete where the host's root allows it (api-v1 v1.89). */
	let {
		rows,
		columns,
		cell,
		empty,
		hostName,
		online,
		canDelete,
		failureFocusId,
		onSubmitting,
		onDeleted
	}: {
		rows: HostCheckItem[];
		columns: Column<HostCheckItem>[];
		cell: Snippet<[HostCheckItem, Column<HostCheckItem>]>;
		empty: string;
		hostName: string;
		online: boolean;
		canDelete: boolean;
		/** The tab's notice for a failed delete. */
		failureFocusId: string;
		onSubmitting: (active: boolean) => void;
		/** The host answered: the tab checks it again for the new totals. */
		onDeleted: () => void;
	} = $props();

	const table = tableUrl('check-images');
	let ticked = $state(new Set<string>());
	/** A tick on an image that has left the list no longer counts. */
	const chosen = $derived(rows.filter((row) => row.image && ticked.has(row.image.id)));
	const choice = $derived(imageChoice(chosen));
	const over = $derived(chosen.length > IMAGE_CLEANUP_MAX);
	let deleting = $state(false);
	let openRequest = $state(0);
</script>

{#snippet names(items: HostCheckItem[])}
	<ul class="grid gap-1 text-sm">
		{#each items as item (item.key)}
			<li class="flex justify-between gap-3">
				<span class="min-w-0 [overflow-wrap:anywhere]">{item.image?.refs.join(', ') || item.name}</span>
				<span class="text-muted-foreground shrink-0">{item.size == null ? t('hcheck_size_unknown') : formatDecimalBytes(item.size)}</span>
			</li>
		{/each}
	</ul>
{/snippet}

{#if canDelete && rows.length > 0}
	<div class="mb-2 flex flex-wrap items-center gap-3">
		<Button
			id="check-delete-images"
			variant="destructive"
			class="max-sm:min-h-11 max-sm:w-full"
			disabled={!online || deleting || chosen.length === 0 || over}
			aria-haspopup="dialog"
			onclick={() => (openRequest += 1)}
		>
			<Trash2 class="size-4" />
			{#if deleting}{t('hcheck_deleting')}{:else if chosen.length > 0}{t('hcheck_del_button', { count: chosen.length, size: choice.size })}{:else}{t('hcheck_del_button_none')}{/if}
		</Button>
		{#if over}<p class="text-sm" role="status">{t('hcheck_del_limit', { max: IMAGE_CLEANUP_MAX })}</p>{/if}
	</div>
	<ConfirmAction
		id="check-delete-images-form"
		action={actionUrlFrom(page.url, 'cleanImages')}
		label={t('hcheck_del_button_none')}
		confirmLabel={t('hcheck_del_title', { count: chosen.length })}
		message={t('hcheck_del_message', { host: hostName, size: choice.size })}
		icon={Trash2}
		destructive
		hidden={[{ name: 'ids', value: chosen.map((row) => row.image?.id).join(' ') }]}
		showTrigger={false}
		{openRequest}
		fallbackFocusId="check-delete-images"
		closeOnFailure
		{failureFocusId}
		pendingLabel={t('hcheck_deleting')}
		onSubmitting={(active) => {
			deleting = active;
			onSubmitting(active);
		}}
		onSuccess={() => {
			ticked = new Set();
			onDeleted();
		}}
	>
		{#snippet details()}
			{#if choice.doubtful.length > 0}
				<div class="grid gap-2" data-check-final>
					<p class="text-sm font-medium">{t('hcheck_del_final')}</p>
					{@render names(choice.doubtful)}
				</div>
			{/if}
			{#if choice.pulled.length > 0}
				<div class="grid gap-2">
					<p class="text-sm font-medium">{t('hcheck_del_pulled')}</p>
					{@render names(choice.pulled)}
				</div>
			{/if}
		{/snippet}
	</ConfirmAction>
{/if}
<DataTable
	{rows}
	{columns}
	{cell}
	{empty}
	label={t('hcheck_images_heading')}
	rowKey={(row) => row.image?.id ?? row.key}
	rowLabel={(row) => row.name}
	pageSize={25}
	selectable={canDelete}
	bind:selected={ticked}
	bind:page={() => table.page, (next) => (table.page = next)}
/>
