<script lang="ts">
	import { ORG_ERROR_ID } from '$lib/org-view';
	import { DataTable, searchRows, type Column } from '@more-than-code/product-kit-web/data-table';
	import { FilterBar } from '@more-than-code/product-kit-web/filter-bar';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import type { Project } from '$lib/api-types';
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

	const columns: Column<Project>[] = [
		{ key: 'name', label: 'Name', sortable: true, value: (project) => project.name, class: 'whitespace-normal break-words' },
		{ key: 'slug', label: 'Slug', sortable: true, value: (project) => project.slug, class: 'whitespace-normal break-words' },
		{ key: 'role', label: 'Your role', searchable: false, value: (project) => project.role },
		{ key: 'created', label: 'Created', sortable: true, searchable: false, value: (project) => project.created_at }
	];
	const table = tableUrl('projects');
	const shown = $derived(searchRows(projects, columns, table.values.q));
</script>

{#if message}
	<div id={ORG_ERROR_ID} tabindex="-1" class="mb-4 max-w-full min-w-0 break-words rounded-md focus-visible:ring-3 focus-visible:ring-ring">
		<Notice tone="error">{message}</Notice>
	</div>
{/if}
{#if omitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{omitted} more {omitted === 1 ? 'row' : 'rows'} left out.</p>
{/if}
{#if truncated}
	<p class="text-muted-foreground mb-2 text-sm">More items not shown</p>
{/if}
<h2 id="org-projects-heading" class="sr-only">Projects</h2>
<FilterBar
	bind:query={() => table.values.q, (next) => (table.values.q = next)}
	searchLabel="Search name or slug"
	count={shown.length}
	total={projects.length}
	active={table.values.q !== ''}
	onclear={() => table.reset(['q'])}
/>
<DataTable
	rows={shown}
	{columns}
	label="Projects"
	emptyFiltered="No projects match this search."
	total={projects.length}
	rowKey={(project) => project.id}
	pageSize={25}
	resetOn={[table.values.q]}
	bind:sort={() => table.sort, (next) => (table.sort = next)}
	bind:page={() => table.page, (next) => (table.page = next)}
>
	{#snippet empty()}
		No projects yet.{#if !message}
			{' '}{canAdmin ? 'Create one with New project.' : 'You see the projects you belong to.'}
		{/if}
	{/snippet}
	{#snippet cell(project, column)}
		{#if column.key === 'name'}
			<a class={CELL_LINK} href="/projects/{project.id}">{project.name}</a>
		{:else if column.key === 'slug'}
			{project.slug}
		{:else if column.key === 'role'}
			{project.role}{project.via === 'org' ? ' (org)' : ''}
		{:else}
			<LocalTime iso={project.created_at} />
		{/if}
	{/snippet}
</DataTable>
