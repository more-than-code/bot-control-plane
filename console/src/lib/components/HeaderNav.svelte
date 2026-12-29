<script lang="ts">
	import { page } from '$app/state';
	import Check from '@lucide/svelte/icons/check';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import Plus from '@lucide/svelte/icons/plus';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import NewOrganization from '$lib/components/NewOrganization.svelte';
	import NewProject from '$lib/components/NewProject.svelte';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as DropdownMenu from '@more-than-code/product-kit-web/dropdown-menu';
	import { headerNav, mobileOrgItems, orgTriggerName, projectTriggerName, type NavOrg, type NavProject } from '$lib/header-nav';
	import { t } from '$lib/i18n';
	import { BottomSheet as PhoneSheet } from '@more-than-code/product-kit-web/bottom-sheet';
	import { phone, SHEET_HEADING, SHEET_RULE, SHEET_ROW } from '@more-than-code/product-kit-web';
	import { cn } from '$lib/utils';

	/**
	 * The header's `Org ▾ / Project ▾` (spec-header-org-project-bell §3.1). Below `sm` only the Project ▾ part
	 * shows, and it opens the "Switch project" bottom sheet (spec-console-phone §3.1): the org's projects first,
	 * then the organizations.
	 */
	let {
		orgs,
		projects,
		pageOrgId = null
	}: {
		orgs: NavOrg[];
		projects: NavProject[];
		/** The org a page names when its path does not (the host page). */
		pageOrgId?: string | null;
	} = $props();

	const nav = $derived(headerNav({ path: page.url.pathname, orgs, projects, pageOrgId }));
	const orgLabel = $derived(nav.allOrgs ? t('shell_all_orgs') : (nav.org?.name ?? null));

	const ORG_ID = 'header-org';
	const PROJECT_ID = 'header-project';
	const PROJECT_MOBILE_ID = 'header-project-mobile';
	let newProjectRequest = $state(0);
	let newProjectFrom = $state(PROJECT_ID);

	function newProject(from: string) {
		newProjectFrom = from;
		newProjectRequest += 1;
	}

	let newOrgRequest = $state(0);
	let newOrgFrom = $state(ORG_ID);

	function newOrg(from: string) {
		newOrgFrom = from;
		newOrgRequest += 1;
	}

	// 44 px touch targets below sm (like RowMenu), the normal size from sm.
	const trigger = cn(buttonVariants({ variant: 'ghost', size: 'sm' }), 'max-w-48 min-w-0 shrink font-normal max-sm:h-11');
	// Below sm the project trigger takes the room the logo mark, bell and avatar leave, and its name truncates.
	const mobileTrigger = cn(trigger, 'max-w-none sm:hidden');

	let sheetOpen = $state(false);
	/** New project and New organization open their dialog once the sheet has closed, so focus lands in the dialog. */
	let afterClose: (() => void) | null = null;

	function fromSheet(run: () => void) {
		afterClose = run;
		sheetOpen = false;
	}

	function sheetClosed() {
		const run = afterClose;
		afterClose = null;
		run?.();
	}

	// The sheet belongs to the phone layout: a window widened past sm while it is open closes it.
	$effect(() => {
		if (!phone.current) sheetOpen = false;
	});
	const menu = 'w-auto min-w-56 max-w-[calc(100vw-2rem)]';
</script>

{#snippet slash(extra: string)}
	<span aria-hidden="true" class={cn('text-muted-foreground shrink-0', extra)}>/</span>
{/snippet}

{#snippet orgItems(from: string)}
	<DropdownMenu.Item>
		{#snippet child({ props })}
			<a href="/projects" aria-current={nav.allOrgs ? 'page' : undefined} {...props}>
				<Check aria-hidden="true" class={cn('size-4', nav.allOrgs ? '' : 'invisible')} />
				{t('shell_all_orgs')}
				{#if nav.allOrgs}<span class="sr-only"> {t('shell_current')}</span>{/if}
			</a>
		{/snippet}
	</DropdownMenu.Item>
	{#each nav.orgs as org (org.id)}
		<DropdownMenu.Item>
			{#snippet child({ props })}
				<a href={org.href} aria-current={org.current ? 'page' : undefined} {...props}>
					<Check aria-hidden="true" class={cn('size-4', org.current ? '' : 'invisible')} />
					<span class="min-w-0 truncate">{org.name}</span>
					{@render you(org)}
					{#if org.current}<span class="sr-only"> {t('shell_current')}</span>{/if}
				</a>
			{/snippet}
		</DropdownMenu.Item>
	{/each}
	<!-- spec-new-org: any signed-in user; offered wherever these org items render (and always on /projects). -->
	<DropdownMenu.Item onSelect={() => newOrg(from)}><Plus class="size-4" />{t('shell_new_org')}</DropdownMenu.Item>
	{#if nav.orgPage}
		<DropdownMenu.Separator />
		<DropdownMenu.Item>
			{#snippet child({ props })}
				<a href={nav.orgPage?.href} {...props}>{nav.orgPage?.label}</a>
			{/snippet}
		</DropdownMenu.Item>
	{/if}
{/snippet}

<!-- The person's own account: its name can look like an organization's. -->
{#snippet you(item: { you?: boolean })}
	{#if item.you}<Badge variant="outline" class="shrink-0">{t('shell_you')}</Badge>{/if}
{/snippet}

<!-- The mark of a protected project (api-v1 v1.103). -->
{#snippet lock(item: { protected?: boolean })}
	{#if item.protected}<ShieldCheck aria-hidden="true" class="text-muted-foreground size-4 shrink-0" /><span class="sr-only"> {t('prot_badge')}</span>{/if}
{/snippet}

<!-- Whose project it is, where the menu holds several organizations' projects. -->
{#snippet owner(item: { orgName?: string | null })}
	{#if item.orgName}<span class="text-muted-foreground ml-auto max-w-40 shrink-0 truncate pl-4 text-xs">{item.orgName}</span>{/if}
{/snippet}

{#snippet projectItems(from: string)}
	{#each nav.projects as project (project.id)}
		<DropdownMenu.Item>
			{#snippet child({ props })}
				<a href={project.href} aria-current={project.current ? 'page' : undefined} {...props}>
					<Check aria-hidden="true" class={cn('size-4', project.current ? '' : 'invisible')} />
					<span class="min-w-0 truncate">{project.name}</span>
					{@render lock(project)}
					{@render owner(project)}
					{#if project.current}<span class="sr-only"> {t('shell_current')}</span>{/if}
				</a>
			{/snippet}
		</DropdownMenu.Item>
	{:else}
		<DropdownMenu.Label>{t('shell_no_projects')}</DropdownMenu.Label>
	{/each}
	{#if nav.createOrgs.length > 0}
		<DropdownMenu.Separator />
		<DropdownMenu.Item onSelect={() => newProject(from)}><Plus class="size-4" />{t('shell_new_project')}</DropdownMenu.Item>
	{/if}
{/snippet}

<!-- One row of the phone sheet: a project or an organization, with a check on the current one. -->
{#snippet place(item: { name: string; href: string; current: boolean; you?: boolean; protected?: boolean; orgName?: string | null })}
	<a href={item.href} aria-current={item.current ? 'page' : undefined} class={SHEET_ROW} onclick={() => (sheetOpen = false)}>
		<Check aria-hidden="true" class={cn('size-5 shrink-0', item.current ? 'text-primary' : 'invisible')} />
		<span class={cn('min-w-0 break-words', item.current && 'font-medium')}>{item.name}</span>
		{@render you(item)}
		{@render lock(item)}
		{@render owner(item)}
		{#if item.current}<span class="sr-only"> {t('shell_current')}</span>{/if}
	</a>
{/snippet}

<nav class="flex min-w-0 items-center gap-1" aria-label={t('shell_nav')}>
	{#if orgLabel}
		{@render slash('hidden sm:inline')}
		{#if nav.allOrgs || nav.org?.menu}
			<DropdownMenu.Root>
				<DropdownMenu.Trigger id={ORG_ID} class={cn(trigger, 'hidden sm:inline-flex')} aria-label={orgTriggerName(orgLabel)}>
					<span class={cn('min-w-0 truncate', nav.allOrgs && 'text-muted-foreground')}>{orgLabel}</span>
					<ChevronDown class="size-4" />
				</DropdownMenu.Trigger>
				<DropdownMenu.Content align="start" class={menu}>
					{@render orgItems(ORG_ID)}
				</DropdownMenu.Content>
			</DropdownMenu.Root>
		{:else}
			<!-- A project-only member: the org's name, with no menu and no link (they cannot open the org page). -->
			<span data-org-text class="hidden max-w-48 min-w-0 truncate px-2 text-sm sm:inline">
				<span class="sr-only">{t('shell_org_prefix')}</span>
				{orgLabel}
			</span>
		{/if}
	{/if}
	{@render slash('hidden sm:inline')}
	<!-- The project switcher renders twice: this dropdown (sm and up) and the phone sheet below, which adds the
	     organizations. Only one trigger is visible at a time, so New project returns focus to the trigger it came
	     from (fallbackFocusId); after a resize across sm that trigger is hidden and focus falls back to the page. -->
	<DropdownMenu.Root>
		<DropdownMenu.Trigger id={PROJECT_ID} class={cn(trigger, 'hidden sm:inline-flex')} aria-label={projectTriggerName(nav.projectLabel)}>
			<span class={cn('min-w-0 truncate', nav.projectId ? '' : 'text-muted-foreground')}>{nav.projectLabel}</span>
			<ChevronDown class="size-4" />
		</DropdownMenu.Trigger>
		<DropdownMenu.Content align="start" class={menu}>
			{@render projectItems(PROJECT_ID)}
		</DropdownMenu.Content>
	</DropdownMenu.Root>
	<PhoneSheet
		bind:open={sheetOpen}
		title={t('shell_switch_project')}
		triggerId={PROJECT_MOBILE_ID}
		triggerClass={mobileTrigger}
		triggerLabel={projectTriggerName(nav.projectLabel)}
		onCloseComplete={sheetClosed}
	>
		{#snippet trigger()}
			<span class={cn('min-w-0 truncate', nav.projectId ? '' : 'text-muted-foreground')}>{nav.projectLabel}</span>
			<ChevronDown class="size-4" />
		{/snippet}
		<div role="group" aria-labelledby="switch-projects" data-sheet-group="projects" class="flex flex-col">
			<p id="switch-projects" class={SHEET_HEADING}>{nav.org ? t('shell_projects_in', { org: nav.org.name }) : t('shell_projects')}</p>
			{#each nav.projects as project (project.id)}
				{@render place(project)}
			{:else}
				<p class="text-muted-foreground px-3 py-2">{t('shell_no_projects')}</p>
			{/each}
			{#if nav.createOrgs.length > 0}
				<button type="button" class={SHEET_ROW} onclick={() => fromSheet(() => newProject(PROJECT_MOBILE_ID))}>
					<Plus class="size-5 shrink-0" />{t('shell_new_project')}
				</button>
			{/if}
			<a href="/projects" class={SHEET_ROW} onclick={() => (sheetOpen = false)}><span class="size-5 shrink-0"></span>{t('shell_all_projects')}</a>
		</div>
		{#if mobileOrgItems(nav)}
			<div class={SHEET_RULE}></div>
			<div role="group" aria-labelledby="switch-orgs" data-sheet-group="orgs" class="flex flex-col">
				<p id="switch-orgs" class={SHEET_HEADING}>{t('shell_organizations')}</p>
				{#each nav.orgs as org (org.id)}
					{@render place(org)}
				{/each}
				<!-- spec-new-org: offered wherever the org items render. -->
				<button type="button" class={SHEET_ROW} onclick={() => fromSheet(() => newOrg(PROJECT_MOBILE_ID))}>
					<Plus class="size-5 shrink-0" />{t('shell_new_org')}
				</button>
				{#if nav.orgPage}
					<a href={nav.orgPage.href} class={SHEET_ROW} onclick={() => (sheetOpen = false)}
						><span class="size-5 shrink-0"></span>{nav.orgPage.label}</a
					>
				{/if}
			</div>
		{/if}
	</PhoneSheet>
</nav>
{#if nav.createOrgs.length > 0}
	<!-- Keyed on the orgs: the dialog's org is read once when it mounts. -->
	{#key nav.createOrgs.map((org) => org.id).join()}
		<NewProject
			action="/projects?/create"
			failed={false}
			orgs={nav.createOrgs}
			showTrigger={false}
			openRequest={newProjectRequest}
			fallbackFocusId={newProjectFrom}
			ownResult
		/>
	{/key}
{/if}
<!-- spec-new-org: posts to /projects like New project; a success lands on the new org's Projects tab. -->
<NewOrganization action="/projects?/createOrg" showTrigger={false} openRequest={newOrgRequest} fallbackFocusId={newOrgFrom} ownResult />
