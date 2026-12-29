<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { orgInWords, orgName } from '$lib/org-name';
	import { projectRoleText } from '$lib/roles';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import type { Project } from '$lib/api-types';
	import { tableUrl } from '$lib/table-url';
	import { CELL_LINK } from '$lib/table-cells';
	import { actionUrlFrom } from '$lib/url';
	import { newOrgLink, withoutNewOrgLink } from '$lib/org-handle';
	import NewOrganization from '$lib/components/NewOrganization.svelte';
	import NewProject from '$lib/components/NewProject.svelte';
	import Welcome from './Welcome.svelte';

	let { data, form } = $props();

	// A link can open New organization filled in (docs/spec-mcp-create-org-project.md). It is read once, then leaves the URL.
	const orgDraft = untrack(() => newOrgLink(page.url.searchParams));
	onMount(() => {
		if (!orgDraft) return;
		// A macrotask, so the router has started when this runs during hydration.
		const timer = setTimeout(() => replaceState(withoutNewOrgLink(new URL(location.href)), page.state));
		return () => clearTimeout(timer);
	});

	/** Long names wrap, as before. */
	const WRAP = 'whitespace-normal break-words';
	const columns = $derived<Column<Project>[]>([
		{ key: 'name', label: t('common_name'), class: WRAP },
		{ key: 'slug', label: t('oproj_slug'), class: WRAP },
		{ key: 'org', label: t('common_organization'), class: WRAP },
		{ key: 'role', label: t('member_role') },
		{ key: 'created', label: t('oproj_created') }
	]);
	const table = tableUrl('projects');
	// Only a list that was read whole and is empty: someone with projects never sees the welcome page.
	const welcome = $derived(data.projects.length === 0 && !data.message && data.omitted === 0 && !data.truncated);
</script>

<svelte:head>
	<title>{t('shell_projects')} · Deploybot</title>
</svelte:head>

{#snippet start()}
	{#if data.askOrgAdmin}
		<p class="text-muted-foreground text-sm">{t('projects_ask_admin')}</p>
	{:else}
		<NewProject action={actionUrlFrom(page.url, 'create')} failed={Boolean(form?.message)} message={form?.message ?? null} orgs={data.projectOrgs.map((org) => ({ id: org.id, name: orgInWords(org) }))} />
	{/if}
{/snippet}

{#if welcome}
	<Welcome mcpUrl={data.mcpUrl ?? null} emails={data.problemEmails?.available === true} {start} />
	<!-- The header's menu offers New organization; this one is for the link that opens it filled in. -->
	<NewOrganization action={actionUrlFrom(page.url, 'createOrg')} ownResult showTrigger={false} draft={orgDraft} />
{:else}
	<PageHeader title={t('shell_projects')} headingId="projects-heading">
		{#snippet actions()}
			{@render start()}
			<!-- spec-new-org: any signed-in user. ownResult keeps its failures out of the page form New project reads. -->
			<NewOrganization action={actionUrlFrom(page.url, 'createOrg')} ownResult draft={orgDraft} />
		{/snippet}
	</PageHeader>
	{#if data.message}
		<Notice tone="error"><MessageText text={data.message} /></Notice>
	{/if}

	{#if data.omitted > 0}
		<p class="text-muted-foreground mb-2 text-sm">{t('common_rows_omitted', { count: data.omitted })}</p>
	{/if}
	{#if data.truncated}
		<p class="text-muted-foreground mb-2 text-sm">{t('common_more_items')}</p>
	{/if}
	<DataTable
		rows={data.projects}
		{columns}
		label={t('shell_projects')}
		empty={t('oproj_none')}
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
				{@const org = data.orgs.find((item) => item.id === project.org_id)}
				{#if org}
					<a class={CELL_LINK} href="/orgs/{org.id}">{orgName(org)}</a>
				{:else}
					{project.org_name || t('common_na')}
				{/if}
			{:else if column.key === 'role'}
				{projectRoleText(project)}
			{:else}
				<LocalTime iso={project.created_at} />
			{/if}
		{/snippet}
	</DataTable>
{/if}
