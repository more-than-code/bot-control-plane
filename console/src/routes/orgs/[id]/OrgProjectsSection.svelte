<script lang="ts">
	import { ORG_ERROR_ID } from '$lib/org-view';
	import { DataTable, searchRows, type Column } from '@more-than-code/product-kit-web/data-table';
	import { FilterBar } from '@more-than-code/product-kit-web/filter-bar';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import type { Project } from '$lib/api-types';
	import { t } from '$lib/i18n';
	import { roleName } from '$lib/roles';
	import { CELL_LINK } from '$lib/table-cells';
	import { tableUrl } from '$lib/table-url';

	let {
		projects,
		omitted,
		truncated,
		message,
		canAdmin = false
	}: {
		/** The org's projects the caller can reach: every one for an org admin, their own for a member. */
		projects: Project[];
		omitted: number;
		truncated: boolean;
		message: string | null;
		/** Org owner or admin: may create projects here. */
		canAdmin?: boolean;
	} = $props();

	const columns = $derived<Column<Project>[]>([
		{ key: 'name', label: t('common_name'), sortable: true, value: (project) => project.name, class: 'whitespace-normal break-words' },
		{ key: 'slug', label: t('oproj_slug'), sortable: true, value: (project) => project.slug, class: 'whitespace-normal break-words' },
		{ key: 'role', label: t('oproj_your_role'), searchable: false, value: (project) => roleName(project.role) },
		{ key: 'created', label: t('oproj_created'), sortable: true, searchable: false, value: (project) => project.created_at }
	]);
	const table = tableUrl('projects');
	const shown = $derived(searchRows(projects, columns, table.values.q));
</script>

{#if message}
	<div id={ORG_ERROR_ID} tabindex="-1" class="mb-4 max-w-full min-w-0 break-words rounded-md focus-visible:ring-3 focus-visible:ring-ring">
		<Notice tone="error"><MessageText text={message} /></Notice>
	</div>
{/if}
{#if omitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_rows_omitted', { count: omitted })}</p>
{/if}
{#if truncated}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_more_items')}</p>
{/if}
<h2 id="org-projects-heading" class="sr-only">{t('shell_projects')}</h2>
<FilterBar
	bind:query={() => table.values.q, (next) => (table.values.q = next)}
	searchLabel={t('oproj_search')}
	count={shown.length}
	total={projects.length}
	active={table.values.q !== ''}
	onclear={() => table.reset(['q'])}
/>
<DataTable
	rows={shown}
	{columns}
	label={t('shell_projects')}
	emptyFiltered={t('oproj_no_match')}
	total={projects.length}
	rowKey={(project) => project.id}
	pageSize={25}
	resetOn={[table.values.q]}
	bind:sort={() => table.sort, (next) => (table.sort = next)}
	bind:page={() => table.page, (next) => (table.page = next)}
>
	{#snippet empty()}
		{t(message ? 'oproj_none' : canAdmin ? 'oproj_none_create' : 'oproj_none_member')}
	{/snippet}
	{#snippet cell(project, column)}
		{#if column.key === 'name'}
			<a class={CELL_LINK} href="/projects/{project.id}">{project.name}</a>
		{:else if column.key === 'slug'}
			{project.slug}
		{:else if column.key === 'role'}
			{project.via === 'org' ? t('oproj_role_org', { role: roleName(project.role) }) : roleName(project.role)}
		{:else}
			<LocalTime iso={project.created_at} />
		{/if}
	{/snippet}
</DataTable>
