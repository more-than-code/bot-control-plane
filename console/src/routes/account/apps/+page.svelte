<script lang="ts">
	import Ban from '@lucide/svelte/icons/ban';
	import { page } from '$app/state';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import type { Grant } from '$lib/api-types';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';

	let { data, form } = $props();

	const columns: Column<Grant>[] = [
		{ key: 'app', label: 'App', class: 'whitespace-normal break-words' },
		{ key: 'host', label: 'Redirect host', class: 'whitespace-normal break-all' },
		{ key: 'kind', label: 'Kind' },
		{ key: 'created', label: 'Created' },
		{ key: 'used', label: 'Last used' },
		{ key: 'revoke', label: 'Revoke', srLabel: true }
	];
	const table = tableUrl('apps');
</script>

<svelte:head>
	<title>Connected apps · Deploybot</title>
</svelte:head>

<PageHeader title="Connected apps" />
{#if form?.message || data.message}
	<Notice tone="error">{form?.message ?? data.message}</Notice>
{/if}
{#if data.grants.length === 0 && !data.message}
	<Notice tone="info">No connected apps.</Notice>
{:else if data.grants.length > 0}
	<h2 class="sr-only">Connected apps</h2>
	<DataTable
		rows={data.grants}
		{columns}
		label="Connected apps"
		empty="No connected apps."
		rowKey={(grant) => grant.id}
		pageSize={25}
		bind:page={() => table.page, (next) => (table.page = next)}
	>
		{#snippet cell(grant, column)}
			{#if column.key === 'app'}
				{grant.client_name}
			{:else if column.key === 'host'}
				<span class="font-mono">{grant.redirect_host}</span>
			{:else if column.key === 'kind'}
				{grant.kind}
			{:else if column.key === 'created'}
				<LocalTime iso={grant.created_at} />
			{:else if column.key === 'used'}
				<LocalTime iso={grant.last_used_at} />
			{:else}
				<ConfirmAction
					id="revoke-grant-{grant.id}"
					action={actionUrlFrom(page.url, 'revoke')}
					label="Revoke"
					confirmLabel="Revoke"
					icon={Ban}
					destructive
					message="Revoke {grant.client_name}?"
					hidden={[{ name: 'grant_id', value: grant.id }]}
					rowLabel="Revoke {grant.client_name}"
				/>
			{/if}
		{/snippet}
	</DataTable>
{/if}
