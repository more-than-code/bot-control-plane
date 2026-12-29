<script lang="ts">
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { accountTrail } from '$lib/account-trail';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { openRequestHref, openRequestSubject, openRequestTypeLabel, type OpenRequest } from '$lib/open-requests';
	import { tableUrl } from '$lib/table-url';
	import { CELL_LINK } from '$lib/table-cells';

	let { data } = $props();

	const columns = $derived<Column<OpenRequest>[]>([
		{ key: 'type', label: t('disk_type'), value: (row) => openRequestTypeLabel(row.type) },
		{ key: 'project', label: t('common_project'), value: (row) => row.project_name, class: 'whitespace-normal break-words' },
		{ key: 'subject', label: t('req_subject'), value: openRequestSubject, class: 'whitespace-normal break-all' },
		{ key: 'expires', label: t('invite_expires'), value: (row) => row.expires_at }
	]);
	const table = tableUrl('requests');
</script>

<svelte:head>
	<title>{t('shell_open_requests')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('shell_open_requests')} subtitle={t('req_about')}>
	{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('shell_open_requests') })} />{/snippet}
</PageHeader>
{#if data.message}
	<Notice tone="error"><MessageText text={data.message} /></Notice>
{/if}
{#if data.requests.length === 0 && !data.message}
	<Notice tone="info">{t('req_empty')}</Notice>
{:else if data.requests.length > 0}
	<h2 class="sr-only">{t('shell_open_requests')}</h2>
	<DataTable
		rows={data.requests}
		{columns}
		label={t('shell_open_requests')}
		empty={t('req_none')}
		rowKey={(row) => `${row.type}-${row.handle}`}
		pageSize={25}
		bind:page={() => table.page, (next) => (table.page = next)}
	>
		{#snippet cell(request, column)}
			{#if column.key === 'type'}
				<a class={CELL_LINK} href={openRequestHref(request)}
					>{openRequestTypeLabel(request.type)}<span class="sr-only">{` ${t('req_row', { subject: openRequestSubject(request), project: request.project_name })}`}</span></a
				>
			{:else if column.key === 'project'}
				{request.project_name}
			{:else if column.key === 'subject'}
				<span class="font-mono">{openRequestSubject(request)}</span>
			{:else}
				<LocalTime iso={request.expires_at} />
			{/if}
		{/snippet}
	</DataTable>
{/if}
