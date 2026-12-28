<script lang="ts">
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { t } from '$lib/i18n';
	import type { ListLoad } from '$lib/request-api';
	import { tableUrl } from '$lib/table-url';
	import type { ViewedHost } from '$lib/viewed-project';
	import { DataTable } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';

	/** The hosts of a project that is only open to one's organization: names and states, no links (a host page is not theirs). */
	let { list }: { list: ListLoad<ViewedHost> } = $props();

	const table = tableUrl('hosts');
	const columns = $derived([
		{ key: 'name', label: t('common_name') },
		{ key: 'status', label: t('common_status') }
	]);
</script>

{#if list.message}
	<Notice tone="error"><MessageText text={list.message} /></Notice>
{:else}
	{#if list.omitted > 0}<p class="text-muted-foreground mb-2 text-sm">{t('common_rows_omitted', { count: list.omitted })}</p>{/if}
	{#if list.truncated}<p class="text-muted-foreground mb-2 text-sm">{t('common_more_items')}</p>{/if}
	<DataTable
		rows={list.items}
		{columns}
		label={t('host_list')}
		empty={t('phost_none')}
		rowKey={(host) => host.id}
		pageSize={25}
		bind:page={() => table.page, (next) => (table.page = next)}
	>
		{#snippet cell(host, column)}
			{#if column.key === 'name'}{host.name}{:else}<StatusBadge status={host.status} />{/if}
		{/snippet}
	</DataTable>
{/if}
