<script lang="ts">
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SectionNav } from '@more-than-code/product-kit-web/section-nav';
	import RefreshButton from '$lib/components/RefreshButton.svelte';
	import Tabs from '$lib/components/Tabs.svelte';
	import { servicesHealthView } from '$lib/health-checks';
	import { servicesRenameView, type ProjectActionData, type ProjectScope } from '$lib/project-action';
	import { toastHealthSaved, toastImageSaved } from '$lib/success-toast';
	import { actionUrlFrom } from '$lib/url';
	import { accessFailureOf } from '$lib/host-access';
	import CatalogEntryDialog from './CatalogEntryDialog.svelte';
	import CatalogImageDialog from './CatalogImageDialog.svelte';
	import AddHost from '$lib/components/AddHost.svelte';
	import CatalogSection from './CatalogSection.svelte';
	import FirstSteps from '$lib/components/FirstSteps.svelte';
	import { connectedHost, firstSteps, type FirstStepsState } from '$lib/first-steps';
	import { parseCatalogList } from '$lib/shape';
	import HostsSection from './HostsSection.svelte';
	import { browser } from '$app/environment';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { page } from '$app/state';
	import { t } from '$lib/i18n';
	import { projectOrgName } from '$lib/org-name';
	import { roleName } from '$lib/roles';
	import MessageText from '$lib/components/MessageText.svelte';
	import { refusedTabNote } from '$lib/tab-refused';
	import { replaceState } from '$app/navigation';
	import type { Host } from '$lib/api-types';
	import { apiCall } from '$lib/api';
	import { databaseBusy, parseDatabase, parseItems, type Database } from '$lib/database-shape';
	import { readHosts, startHostsRefresh } from '$lib/hosts-refresh';
	import { builtInChanging, webServerRow } from '$lib/built-in';
	import { jobGoing, JOBS_REFRESH_MS, parseJobs, type Job } from '$lib/jobs';
	import { EDGE_PENDING_REFRESH_MS } from '$lib/edge-routes';
	import DatabasesSection from './DatabasesSection.svelte';
	import MembersSection from './MembersSection.svelte';
	import DemoSettings from './DemoSettings.svelte';
	import SettingsSection from './SettingsSection.svelte';
	import UnlockLine from './UnlockLine.svelte';
	import ViewedCatalog from './ViewedCatalog.svelte';
	import ViewedHosts from './ViewedHosts.svelte';

	let { data, form } = $props();

	// The Connect GitHub note arrives once as `?github=` (api-v1 v1.29). Drop it from the address so later
	// actions, which keep the query, do not show it again.
	// On the next task, as DomainAssignmentsDialog does: during hydration the router has not started yet, and
	// replaceState then threw "Cannot read properties of undefined (reading '$set')".
	$effect(() => {
		if (!page.url.searchParams.has('github')) return;
		const url = new URL(page.url);
		url.searchParams.delete('github');
		const timer = setTimeout(() => replaceState(url, page.state));
		return () => clearTimeout(timer);
	});

	const action = $derived((form ?? null) as ProjectActionData | null);
	const scope = $derived<ProjectScope>(action?.scope ?? data.tab ?? 'hosts');
	// A link to an admin-only tab that this role cannot use says so (DD i3pt).
	const refusedNote = $derived(data.project && !action?.scope ? refusedTabNote('project', page.url.searchParams.get('tab'), scope, data.project.name) : null);

	// The Hosts tab re-reads its hosts while open (status, agent version, "Update available"). A read counts only
	// for the load it started from (`base`, kept raw so it stays that array), so a fresh load or navigation always
	// wins; a failed read keeps the list.
	// While First steps shows, it also reads whether an app was deployed, and more often: a person waits for a tick.
	let refreshed = $state.raw<{ base: Host[]; hosts: Host[]; steps: FirstStepsState | null } | null>(null);
	const hosts = $derived(refreshed && refreshed.base === data.hosts ? refreshed.hosts : data.hosts);
	const hostsMessage = $derived(hosts === data.hosts ? data.hostsMessage : null);
	const hostsWhole = $derived(!data.hostsMessage && data.hostsOmitted === 0 && !data.hostsTruncated);
	const steps = $derived(hostsWhole ? (hosts === data.hosts ? (data.steps ?? null) : (refreshed?.steps ?? null)) : null);
	// Add a host opens from First steps, which must not go away under it, whatever a refresh finds.
	let adding = $state(false);
	const stepsShown = $derived(steps != null || adding);
	const stepsHost = $derived(connectedHost(hosts));
	const hostsOpen = $derived(scope === 'hosts' && data.project != null && !data.viewed);
	$effect(() => {
		if (!browser || !hostsOpen || !data.project) return;
		const path = `/v1/projects/${data.project.id}/hosts`;
		const catalog = `/v1/projects/${data.project.id}/catalog`;
		const withSteps = stepsShown;
		return startHostsRefresh({
			doc: document,
			ms: withSteps ? 10_000 : undefined,
			refresh: async () => {
				const base = data.hosts;
				const [next, list] = await Promise.all([readHosts(fetch, path), withSteps ? apiCall(fetch, catalog).then(parseCatalogList) : null]);
				if (base === data.hosts) refreshed = { base, hosts: next, steps: firstSteps(list) };
			}
		});
	});

	// So does Catalog & services, only while a built-in service is on its way up or down on a host.
	const builtInMoving = $derived(scope === 'catalog' && data.project != null && !data.viewed && !data.demo && builtInChanging(webServerRow(hosts).lines));
	$effect(() => {
		if (!browser || !builtInMoving || !data.project) return;
		const path = `/v1/projects/${data.project.id}/hosts`;
		return startHostsRefresh({
			doc: document,
			ms: EDGE_PENDING_REFRESH_MS,
			refresh: async () => {
				const base = data.hosts;
				const next = await readHosts(fetch, path);
				if (base === data.hosts) refreshed = { base, hosts: next, steps: null };
			}
		});
	});

	// And its jobs, only while one runs or waits.
	let jobsRead = $state.raw<{ base: Job[] | null; items: Job[] } | null>(null);
	const jobs = $derived(jobsRead && jobsRead.base === (data.jobs ?? null) ? jobsRead.items : (data.jobs ?? null));
	const jobsGoing = $derived(scope === 'catalog' && data.project != null && (jobs?.some(jobGoing) ?? false));
	$effect(() => {
		if (!browser || !jobsGoing || !data.project) return;
		const path = `/v1/projects/${data.project.id}/jobs`;
		return startHostsRefresh({
			doc: document,
			ms: JOBS_REFRESH_MS,
			refresh: async () => {
				const base = data.jobs ?? null;
				const next = parseJobs(await apiCall(fetch, path));
				if (next && base === (data.jobs ?? null)) jobsRead = { base, items: next };
			}
		});
	});

	// The Databases tab does the same, and more often while a backup runs.
	let databasesRead = $state.raw<{ base: Database[]; items: Database[]; omitted: number } | null>(null);
	const databases = $derived(databasesRead && databasesRead.base === data.databases ? databasesRead.items : (data.databases ?? []));
	const backupGoing = $derived(databases.some(databaseBusy));
	const databasesOpen = $derived(scope === 'databases' && data.project != null);
	$effect(() => {
		if (!browser || !databasesOpen || !data.project) return;
		const path = `/v1/projects/${data.project.id}/databases`;
		return startHostsRefresh({
			doc: document,
			ms: backupGoing ? 10_000 : undefined,
			refresh: async () => {
				const base = data.databases ?? [];
				const next = parseItems(await apiCall(fetch, path), parseDatabase);
				if (next && base === data.databases) databasesRead = { base, ...next };
			}
		});
	});

	const sectionMessage = $derived(action?.scope === scope ? (action.message ?? null) : null);
	const accessFailure = $derived(accessFailureOf(form));
	const rename = $derived(servicesRenameView(action));
	const healthEditor = $derived(servicesHealthView(action));
	const catalogEditor = $derived(action?.scope === 'catalog' ? (action.catalogEditor ?? null) : null);
	const serviceRun = $derived(action?.scope === 'catalog' ? (action.catalogAction ?? null) : null);
	const imageEditor = $derived(action?.scope === 'catalog' ? (action.imageEditor ?? null) : null);
	const imageDeploy = $derived(action?.scope === 'catalog' ? (action.imageDeploy ?? null) : null);
	/** A host left out of the list may open more shared networks (the image form's hint says so). */
	const hostsIncomplete = $derived((data.hostsTruncated ?? false) || data.hostsMessage != null);
	const catalogMessage = $derived.by(() => {
		if (catalogEditor || imageEditor || imageDeploy) return data.catalogMessage ?? null;
		return sectionMessage ?? data.catalogMessage ?? null;
	});

	const allTabs = $derived(
		data.project
			? [
					{ key: 'hosts', label: t('host_list'), href: `/projects/${data.project.id}?tab=hosts` },
					// No hover preload: the load reads container status from the hosts.
					{ key: 'catalog', label: t('catalog_title'), short: t('catalog_tab_short'), href: `/projects/${data.project.id}?tab=catalog`, preload: 'off' as const },
					{ key: 'databases', label: t('db_title'), href: `/projects/${data.project.id}?tab=databases` },
					{ key: 'members', label: t('perm_members'), href: `/projects/${data.project.id}?tab=members` },
					...(data.canAdmin || data.demo
						? [{ key: 'settings', label: t('project_settings'), href: `/projects/${data.project.id}?tab=settings` }]
						: [])
				]
			: []
	);
	/** Someone the project is only open to (api-v1 v1.126) has no Databases and no Settings. */
	const viewing = $derived(data.project?.via === 'visibility');
	const orgName = $derived((data.project && projectOrgName(data.project, page.data.orgs ?? [])) ?? t('common_organization'));
	const tabs = $derived(
		data.demo ? allTabs.filter((tab) => tab.key !== 'databases' && tab.key !== 'members') : viewing ? allTabs.filter((tab) => tab.key !== 'databases') : allTabs
	);
	/** The Settings tab's cards, each only for whom it is drawn in `SettingsSection`. */
	const settingsSections = $derived([
		...(data.canAdmin ? [{ id: 'protection', label: t('prot_title') }, { id: 'log-limit', label: t('loglimit_title') }] : []),
		...(data.canOwner ? [{ id: 'settings-name', label: t('psettings_rename') }, { id: 'settings-delete', label: t('catalog_delete') }] : []),
		...(data.canAdmin
			? [
					{ id: 'env-sets', label: t('env_sets') },
					{ id: 'files', label: t('editor_files') },
					{ id: 'registries', label: t('registry_title') },
					{ id: 'networks', label: t('net_title') }
				]
			: [])
	]);
</script>

<svelte:head>
	<title>{data.project ? data.project.name : t('common_project')} · Deploybot</title>
</svelte:head>

{#if !data.project}
	<PageHeader title={t('common_project')} />
	<Notice tone="error">{#if data.message}<MessageText text={data.message} />{:else}{t('project_unavailable')}{/if}</Notice>
{:else}
	<PageHeader
		title={data.project.name}
		subtitle={viewing ? t('project_subtitle_view', { slug: data.project.slug, org: orgName }) : t(data.project.via === 'org' ? 'project_subtitle_org' : 'project_subtitle', { slug: data.project.slug, role: roleName(data.project.role) })}
	>
		{#snippet help()}
			{#if data.project?.protected}<Badge variant="outline"><ShieldCheck aria-hidden="true" />{t('prot_badge')}</Badge>{/if}
		{/snippet}
		{#snippet actions()}
			<RefreshButton />
			{#if scope === 'hosts' && data.canOrgAdmin && data.project && !adding && (!steps || stepsHost)}<AddHost projects={[data.project]} {hosts} />{/if}
			{#if scope === 'catalog' && data.canOwner}
				<CatalogEntryDialog
					mode="create"
					hosts={data.hosts ?? []}
					saveAction={actionUrlFrom(page.url, 'catalogCreate')}
					parseAction={actionUrlFrom(page.url, 'catalogParse')}
					setsAction={actionUrlFrom(page.url, 'catalogEnvSets')}
					revealed={catalogEditor?.mode === 'create'}
					editor={catalogEditor?.mode === 'create' ? catalogEditor : null}
				/>
				<CatalogImageDialog
					mode="create"
					hosts={data.hosts ?? []}
					{hostsIncomplete}
					projectSlug={data.project.slug}
					saveAction={actionUrlFrom(page.url, 'catalogCreate')}
					setsAction={actionUrlFrom(page.url, 'catalogEnvSets')}
					filesAction={actionUrlFrom(page.url, 'catalogFiles')}
					tagsAction={actionUrlFrom(page.url, 'catalogImageTags')}
					digestAction={actionUrlFrom(page.url, 'catalogImageDigest')}
					revealed={imageEditor?.mode === 'create'}
					editor={imageEditor?.mode === 'create' ? imageEditor : null}
					onSaved={toastImageSaved}
				/>
			{/if}
		{/snippet}
	</PageHeader>
	{#if !viewing}<UnlockLine project={data.project} canLock={data.canAdmin} />{/if}
	<Tabs label={t('project_tabs')} current={scope} items={tabs} />
	{#if viewing}
		<p class="text-muted-foreground my-4 text-sm break-words" data-viewing>{t('view_about', { org: orgName })}</p>
	{:else if refusedNote}
		<div class="mt-4 max-w-full min-w-0 break-words" data-refused-tab><Notice tone="info">{refusedNote}</Notice></div>
	{/if}

	{#if data.viewed && scope === 'hosts'}
		<ViewedHosts list={data.viewed.hosts} />
	{:else if data.viewed && scope === 'catalog'}
		{#key data.project.id}
			<ViewedCatalog projectId={data.project.id} viewed={data.viewed} serviceStates={data.serviceStates ?? null} />
		{/key}
	{:else if scope === 'hosts'}
		<HostsSection
			{hosts}
			omitted={data.hostsOmitted}
			truncated={data.hostsTruncated}
			canAdmin={data.canAdmin}
			canOrgAdmin={data.canOrgAdmin}
			projectId={data.project.id}
			orgId={data.project.org_id}
			message={accessFailure ? null : (sectionMessage ?? hostsMessage)}
			{hostsMessage}
			{accessFailure}
			steps={stepsShown}
		>
			{#if stepsShown}
				<FirstSteps bind:adding project={data.project} host={stepsHost} {hosts} canConnect={data.canOrgAdmin} canDeploy={data.canOwner} hasEntry={steps?.hasEntry ?? true} />
			{/if}
		</HostsSection>
	{:else if scope === 'catalog'}
		<!-- A new project starts with fresh open entries and states. -->
		{#key data.project.id}
		<CatalogSection
			canOwner={data.canOwner}
			canAdmin={data.canAdmin}
			entries={data.catalog ?? []}
			omitted={data.catalogOmitted ?? 0}
			truncated={data.catalogTruncated ?? false}
			message={catalogMessage}
			hosts={data.hosts ?? []}
			builtInHosts={data.demo ? null : hosts}
			{jobs}
			project={data.demo ? null : data.project}
			canOrgAdmin={data.canOrgAdmin}
			members={data.members ?? []}
			editor={catalogEditor?.mode === 'edit' ? catalogEditor : null}
			imageEditor={imageEditor?.mode === 'edit' ? imageEditor : null}
			imageDeploy={imageDeploy}
			onImageSaved={toastImageSaved}
			projectId={data.project.id}
			projectSlug={data.project.slug}
			{hostsIncomplete}
			copies={data.copies ?? {}}
			copiesComplete={data.copiesComplete ?? true}
			copiesOmitted={data.copiesOmitted ?? 0}
			copiesMessage={data.copiesMessage ?? null}
			copiesCapped={data.copiesCapped ?? false}
			statusCapped={data.statusCapped ?? false}
			notRunning={data.notRunning ?? []}
			notRunningKnown={data.notRunningKnown ?? true}
			serviceStates={data.serviceStates ?? null}
			runResult={serviceRun}
			probe={action?.scope === 'catalog' ? (action.probe ?? null) : null}
			probeServiceId={action?.scope === 'catalog' ? (action.probeServiceId ?? null) : null}
			editorProbe={healthEditor.editorProbe}
			renameServiceId={rename.renameServiceId}
			typedName={rename.typedName}
			healthServiceId={healthEditor.serviceId}
			healthField={healthEditor.field}
			healthIndex={healthEditor.index}
			healthMessage={healthEditor.message}
			probeIndex={action?.scope === 'catalog' ? (action.probeIndex ?? null) : null}
			probeMessage={action?.scope === 'catalog' ? (action.probeMessage ?? null) : null}
			onHealthSaved={toastHealthSaved}
		/>
		{/key}
	{:else if scope === 'databases'}
		<DatabasesSection
			{databases}
			omitted={databasesRead?.items === databases ? databasesRead.omitted : (data.databasesOmitted ?? 0)}
			message={data.databasesMessage ?? null}
			failure={action?.scope === 'databases' ? action : null}
			canAdmin={data.canAdmin}
			canOrgAdmin={data.canOrgAdmin}
			hosts={data.hosts ?? []}
			envSets={data.envSets ?? []}
			project={data.project}
		/>
	{:else if scope === 'members'}
		<MembersSection
			project={data.project}
			orgMembers={data.orgMembers}
			orgMembersMessage={data.orgMembersMessage}
			candidates={data.candidates}
			candidatesMessage={data.candidatesMessage}
			hasHost={(data.hosts ?? []).length > 0}
			canOrgAdmin={data.canOrgAdmin}
			members={data.members}
			omitted={data.membersOmitted}
			truncated={data.membersTruncated}
			canAdmin={data.canAdmin}
			canOwner={data.canOwner}
			currentUserId={data.userId ?? null}
			message={sectionMessage ?? data.membersMessage}
			unread={data.membersMessage != null}
			invites={data.invites}
			invitesOmitted={data.invitesOmitted}
			invitesTruncated={data.invitesTruncated}
			invitesMessage={data.invitesMessage}
			inviteUrl={action?.scope === 'members' ? (action.inviteUrl ?? null) : null}
			inviteRole={action?.scope === 'members' ? (action.inviteRole ?? null) : null}
			inviteMessage={action?.scope === 'members' ? (action.inviteMessage ?? null) : null}
		/>
	{:else if scope === 'settings' && data.demo}
		<DemoSettings project={data.project} envSets={data.envSets ?? []} message={data.envSetsMessage ?? null} />
	{:else if scope === 'settings'}
		<SectionNav inTab sections={settingsSections}>
			<SettingsSection
				project={data.project}
				canOwner={data.canOwner}
				canAdmin={data.canAdmin}
				canProtect={data.canProtect}
				userId={data.userId ?? null}
				changers={data.changers ?? null}
				logLimit={data.logLimit ?? null}
				message={sectionMessage}
				settingsField={action?.scope === 'settings' ? (action.settingsField ?? null) : null}
				envSets={data.envSets ?? []}
				envSetsMessage={data.envSetsMessage ?? null}
				files={data.files ?? []}
				filesMessage={data.filesMessage ?? null}
				viewedFile={action?.scope === 'settings' ? (action.viewedFile ?? null) : null}
				settingsName={action?.scope === 'settings' ? (action.settingsName ?? null) : null}
				registries={data.registries ?? []}
				registriesMessage={data.registriesMessage ?? null}
				githubConnect={data.githubConnect ?? false}
				githubNote={action?.scope === 'settings' && action.githubNote ? action.githubNote : (data.githubNote ?? null)}
				githubRefused={data.githubRefused ?? false}
				catalog={data.catalog ?? []}
				catalogKnown={data.catalogMessage == null && !(data.catalogTruncated ?? false) && (data.catalogOmitted ?? 0) === 0}
				hosts={data.hosts ?? []}
				{hostsIncomplete}
			/>
		</SectionNav>
	{/if}
{/if}
