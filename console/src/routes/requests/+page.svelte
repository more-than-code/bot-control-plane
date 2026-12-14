<script lang="ts">
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { OPEN_REQUEST_TEXT, openRequestHref, openRequestTypeLabel, type OpenRequest } from '$lib/open-requests';
	import { tableUrl } from '$lib/table-url';
	import { CELL_LINK } from '$lib/table-cells';

	let { data } = $props();

	const columns: Column<OpenRequest>[] = [
		{ key: 'type', label: 'Type', value: (row) => openRequestTypeLabel(row.type) },
		{ key: 'project', label: 'Project', value: (row) => row.project_name, class: 'whitespace-normal break-words' },
		{ key: 'subject', label: 'Subject', value: (row) => row.subject, class: 'whitespace-normal break-all' },
		{ key: 'expires', label: 'Expires', value: (row) => row.expires_at }
	];
	const table = tableUrl('requests');
</script>

<svelte:head>
	<title>Open requests · Deploybot</title>
</svelte:head>

<PageHeader title="Open requests" subtitle="Values, files, GitHub connections and project setups an AI agent asked you for. Each link works for 15 minutes; a setup link for 24 hours." />
{#if data.message}
	<Notice tone="error">{data.message}</Notice>
{/if}
{#if data.requests.length === 0 && !data.message}
	<Notice tone="info">{OPEN_REQUEST_TEXT.empty}</Notice>
{:else if data.requests.length > 0}
	<h2 class="sr-only">Open requests</h2>
	<DataTable
		rows={data.requests}
		{columns}
		label="Open requests"
		empty="No open requests."
		rowKey={(row) => `${row.type}-${row.handle}`}
		pageSize={25}
		bind:page={() => table.page, (next) => (table.page = next)}
	>
		{#snippet cell(request, column)}
			{#if column.key === 'type'}
				<a class={CELL_LINK} href={openRequestHref(request)}
					>{openRequestTypeLabel(request.type)}<span class="sr-only">{` ${request.subject} in ${request.project_name}`}</span></a
				>
			{:else if column.key === 'project'}
				{request.project_name}
			{:else if column.key === 'subject'}
				<span class="font-mono">{request.subject}</span>
			{:else}
				<LocalTime iso={request.expires_at} />
			{/if}
		{/snippet}
	</DataTable>
{/if}
