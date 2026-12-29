<script lang="ts">
	import Ban from '@lucide/svelte/icons/ban';
	import { page } from '$app/state';
	import { accountTrail } from '$lib/account-trail';
	import AgentConnect from '$lib/components/AgentConnect.svelte';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { t } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import type { Grant } from '$lib/api-types';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';

	let { data, form } = $props();

	const columns = $derived<Column<Grant>[]>([
		{ key: 'app', label: t('app_app'), class: 'whitespace-normal break-words' },
		{ key: 'host', label: t('app_redirect_host'), class: 'whitespace-normal break-all' },
		{ key: 'kind', label: t('value_kind') },
		{ key: 'created', label: t('oproj_created') },
		{ key: 'used', label: t('app_last_used') },
		{ key: 'revoke', label: t('invite_revoke'), srLabel: true }
	]);
	const table = tableUrl('apps');
</script>

<svelte:head>
	<title>{t('shell_connected_apps')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('shell_connected_apps')}>
	{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('shell_connected_apps') })} />{/snippet}
</PageHeader>
{#if data.mcpUrl}
	<AgentConnect class="mb-4" title={t('agent_title')} url={data.mcpUrl} />
{/if}
{#if form?.message || data.message}
	<Notice tone="error"><MessageText text={form?.message ?? data.message ?? ''} /></Notice>
{/if}
{#if data.grants.length === 0 && !data.message}
	<Notice tone="info">{t('app_none')}</Notice>
{:else if data.grants.length > 0}
	<h2 class="sr-only">{t('shell_connected_apps')}</h2>
	<DataTable
		rows={data.grants}
		{columns}
		label={t('shell_connected_apps')}
		empty={t('app_none')}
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
				{t(grant.kind === 'device' ? 'app_kind_device' : 'app_kind_oauth')}
			{:else if column.key === 'created'}
				<LocalTime iso={grant.created_at} />
			{:else if column.key === 'used'}
				<LocalTime iso={grant.last_used_at} />
			{:else}
				<ConfirmAction
					id="revoke-grant-{grant.id}"
					action={actionUrlFrom(page.url, 'revoke')}
					label={t('invite_revoke')}
					confirmLabel={t('invite_revoke')}
					icon={Ban}
					destructive
					message={t('app_revoke_confirm', { name: grant.client_name })}
					hidden={[{ name: 'grant_id', value: grant.id }]}
					rowLabel={t('app_revoke_row', { name: grant.client_name })}
				/>
			{/if}
		{/snippet}
	</DataTable>
{/if}
