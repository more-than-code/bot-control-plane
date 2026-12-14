<script lang="ts">
	import { page } from '$app/state';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import type { Project } from '$lib/api-types';
	import { tableUrl } from '$lib/table-url';
	import { CELL_LINK } from '$lib/table-cells';
	import { actionUrlFrom } from '$lib/url';
	import NewOrganization from '$lib/components/NewOrganization.svelte';
	import NewProject from '$lib/components/NewProject.svelte';

	let { data, form } = $props();

	/** Long names wrap, as before. */
	const WRAP = 'whitespace-normal break-words';
	const columns: Column<Project>[] = [
		{ key: 'name', label: 'Name', class: WRAP },
		{ key: 'slug', label: 'Slug', class: WRAP },
		{ key: 'org', label: 'Organization', class: WRAP },
		{ key: 'role', label: 'Role' },
		{ key: 'created', label: 'Created' }
	];
	const table = tableUrl('projects');
</script>

<svelte:head>
	<title>Projects · Deploybot</title>
</svelte:head>

<PageHeader title="Projects" headingId="projects-heading">
	{#snippet actions()}
		{#if data.askOrgAdmin}
			<p class="text-muted-foreground text-sm">Ask an org admin to create a project.</p>
		{:else}
			<NewProject action={actionUrlFrom(page.url, 'create')} failed={Boolean(form?.message)} message={form?.message ?? null} orgs={data.orgs} />
		{/if}
		<!-- spec-new-org: any signed-in user. ownResult keeps its failures out of the page form New project reads. -->
		<NewOrganization action={actionUrlFrom(page.url, 'createOrg')} ownResult />
	{/snippet}
</PageHeader>
{#if data.message}
	<Notice tone="error">{data.message}</Notice>
{/if}


{#if data.omitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{data.omitted} more {data.omitted === 1 ? 'row' : 'rows'} left out.</p>
{/if}
{#if data.truncated}
	<p class="text-muted-foreground mb-2 text-sm">More items not shown</p>
{/if}
<DataTable
	rows={data.projects}
	{columns}
	label="Projects"
	empty="No projects yet."
	rowKey={(project) => project.id}
	pageSize={25}
	bind:page={() => table.page, (next) => (table.page = next)}
>
	{#snippet cell(project, column)}
		{#if column.key === 'name'}
			<a class={CELL_LINK} href="/projects/{project.id}">{project.name}</a>
		{:else if column.key === 'slug'}
			{project.slug}
		{:else if column.key === 'org'}
			{#if project.org_id && data.orgNames[project.org_id]}
				<a class={CELL_LINK} href="/orgs/{project.org_id}">{data.orgNames[project.org_id]}</a>
			{:else}
				n/a
			{/if}
		{:else if column.key === 'role'}
			{project.role}{project.via === 'org' ? ' (org)' : ''}
		{:else}
			<LocalTime iso={project.created_at} />
		{/if}
	{/snippet}
</DataTable>
