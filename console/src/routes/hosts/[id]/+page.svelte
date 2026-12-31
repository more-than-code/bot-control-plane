<script lang="ts">
	import { browser } from '$app/environment';
	import { goto, invalidate } from '$app/navigation';
	import { t, textParts } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { SectionNav } from '@more-than-code/product-kit-web/section-nav';
	import RefreshButton from '$lib/components/RefreshButton.svelte';
	import Tabs from '$lib/components/Tabs.svelte';
	import { METRIC_REFRESH_MS, pendingCharts } from '$lib/host-view';
	import { pendingNavigation } from '$lib/pending-navigation.svelte';
	import HostAccessEditor from '$lib/components/HostAccessEditor.svelte';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import { buttonVariants } from '@more-than-code/product-kit-web/button';
	import { page } from '$app/state';
	import { actionUrlFrom } from '$lib/url';
	import { accessFailureOf } from '$lib/host-access';
	import { refusedTabNote } from '$lib/tab-refused';
	import HostAlertsSection from './HostAlertsSection.svelte';
	import HostEdgeSection from './HostEdgeSection.svelte';
	import CheckTab from './CheckTab.svelte';
	import ConfigFilesTab from './ConfigFilesTab.svelte';
	import PolicyTab from './PolicyTab.svelte';
	import OverviewTab from './OverviewTab.svelte';
	import ProcessesTab from './ProcessesTab.svelte';
	import SshAccessTab from './SshAccessTab.svelte';
	import SshOpenNotice from './SshOpenNotice.svelte';
	import ServicesTab from './ServicesTab.svelte';

	let { data, form } = $props();
	const pending = pendingNavigation();

	// The header's switch names the organization. Only its owners and admins have the Hosts tab; anyone else came from a project.
	// The demo's visitor has one project and no list of them.
	const demoProject = $derived(page.data.demo ? page.data.projects?.[0] : null);
	const crumbs = $derived([
		demoProject
			? { label: demoProject.name, href: `/projects/${demoProject.id}?tab=hosts` }
			: data.org && data.canManageAccess
			? { label: t('host_list'), href: `/orgs/${data.org.id}?tab=hosts` }
			: { label: t('shell_projects'), href: data.org ? `/orgs/${data.org.id}` : '/projects' },
		{ label: data.host ? data.host.name : t('catalog_host') }
	]);
	const accessFailure = $derived(accessFailureOf(form));

	const otherTabs = $derived([
		{ key: 'processes', label: t('hpage_processes'), href: `?tab=processes&sort=${data.processSort}` },
		...(data.canSeeServices ? [{ key: 'services', label: t('catalog_services'), href: '?tab=services' }] : []),
		...(data.canManageAccess ? [{ key: 'check', label: t('hcheck_tab'), href: '?tab=check' }] : []),
		{ key: 'files', label: t('hpage_files'), href: '?tab=files' },
		...(data.canManageAccess ? [{ key: 'policy', label: t('hpage_policy'), href: '?tab=policy' }, { key: 'ssh', label: t('ssh_tab'), href: '?tab=ssh' }] : [])
	]);
	const tabs = $derived([
		{ key: 'overview', label: t('hpage_overview'), href: `?tab=overview&range=${data.range}` },
		...(page.data.demo ? [] : otherTabs)
	]);
	const refusedNote = $derived(data.host && !page.data.demo ? refusedTabNote('host', page.url.searchParams.get('tab'), data.tab, data.host.name) : null);
	/** The sections of the two long tabs, each only while its part is drawn below. */
	const overviewSections = $derived([
		{ id: 'specs', label: t('hspec_title') },
		...(form?.snapshot ? [{ id: 'snapshot', label: t('hpage_snapshot') }] : []),
		...(page.data.demo ? [] : [{ id: 'disk-usage', label: t('disk_title') }]),
		{ id: 'charts', label: t('hpage_charts') },
		...(data.alerts || data.alertsMessage ? [{ id: 'alerts', label: t('alert_title') }] : [])
	]);
	const policySections = $derived([
		...(data.policy ? [{ id: 'policy', label: t('hpage_host_policy') }] : []),
		...(data.canManageAccess ? [{ id: 'edge', label: t('edge_title') }, { id: 'access', label: t('phost_access') }] : [])
	]);
	const policyMessage = $derived(typeof form?.policyMessage === 'string' ? form.policyMessage : null);

	// Edge and Access moved to the Policy tab (DD 7am4): an older link to `/hosts/<id>#access` or `#edge` opens it there.
	$effect(() => {
		if (!browser || !data.canManageAccess || page.url.searchParams.has('tab')) return;
		if (page.url.hash === '#access' || page.url.hash === '#edge') void goto(`?tab=policy${page.url.hash}`, { replaceState: true });
	});

	$effect(() => {
		if (!browser || data.tab !== 'overview' || !data.host) return;
		let timer: ReturnType<typeof setInterval> | undefined;
		const stop = () => {
			if (timer) clearInterval(timer);
			timer = undefined;
		};
		const start = () => {
			stop();
			timer = setInterval(() => {
				// A re-read would drop the tap that is still loading; it brings fresh charts itself.
				if (!pending.to) void invalidate('host:metrics');
			}, METRIC_REFRESH_MS);
		};
		const onVisibility = () => {
			if (document.visibilityState === 'hidden') stop();
			else start();
		};
		if (document.visibilityState !== 'hidden') start();
		document.addEventListener('visibilitychange', onVisibility);
		return () => {
			stop();
			document.removeEventListener('visibilitychange', onVisibility);
		};
	});
</script>

<svelte:head>
	<title>{data.host ? data.host.name : t('catalog_host')} · Deploybot</title>
</svelte:head>

<PageHeader title={data.host ? data.host.name : t('catalog_host')}>
	{#snippet before()}<Breadcrumbs items={crumbs} />{/snippet}
	{#snippet actions()}
		{#if data.host}
			<RefreshButton />
		{/if}
		{#if data.host && data.canManageAccess}
			<a class={buttonVariants({ variant: 'outline' })} href={data.tab === 'policy' ? '#access' : '?tab=policy#access'}><ShieldCheck class="size-4" />{t('hpage_manage_access')}</a>
		{/if}
	{/snippet}
</PageHeader>
{#if !data.host}
	<Notice tone="error">{#if data.message}<MessageText text={data.message} />{:else}{t('hpage_unavailable')}{/if}</Notice>
{:else}
	{#if data.message || (form?.message && !accessFailure)}
		<Notice tone="error"><MessageText text={(accessFailure ? null : form?.message) ?? data.message ?? ''} /></Notice>
	{/if}
	{#if data.host.archived_at}
		<p class="text-muted-foreground mb-4 text-sm">{#each textParts('hpage_removed') as part, index (index)}{#if part.name}<LocalTime iso={data.host.archived_at} />{:else}{part.text}{/if}{/each}</p>
	{/if}
	{#if data.ssh}<SshOpenNotice ssh={data.ssh} hostName={data.host.name} />{/if}
	<Tabs label={t('hpage_tabs')} current={data.tab} items={tabs} />
	{#if refusedNote}
		<div class="my-4 max-w-full min-w-0 break-words" data-refused-tab><Notice tone="info">{refusedNote}</Notice></div>
	{/if}

	{#if data.tab === 'overview'}
		<SectionNav inTab sections={overviewSections}>
			<OverviewTab
				host={data.host}
				range={data.range}
				metrics={data.metrics}
				loading={pendingCharts(page.url, pending.to)}
				snapshot={form?.snapshot ?? null}
				canUpgrade={data.org?.role === 'owner' || data.org?.role === 'admin'}
				upgrades={data.upgrades ?? []}
				upgradesMessage={data.upgradesMessage ?? null}
				disks={data.disks ?? []}
				diskPath={data.diskPath ?? '/'}
				dockerUsage={form?.dockerUsage ?? null}
				dockerUsageMessage={typeof form?.dockerUsageMessage === 'string' ? form.dockerUsageMessage : null}
			/>
			{#if data.alerts || data.alertsMessage}
				<HostAlertsSection
					settings={data.alerts ?? null}
					canEdit={data.canEditAlerts ?? false}
					loadMessage={data.alertsMessage ?? null}
					actionMessage={typeof form?.alertsMessage === 'string' ? form.alertsMessage : null}
					actionField={typeof form?.alertsField === 'string' ? form.alertsField : null}
				/>
			{/if}
		</SectionNav>
	{:else if data.tab === 'services'}
		{#if data.services}
			<ServicesTab
				host={data.host}
				edge={data.edge ?? null}
				canManage={data.canManageAccess ?? false}
				services={data.services}
				serviceStates={data.serviceStates}
				runResult={form?.scope === 'catalog' ? (form.catalogAction ?? null) : null}
				removeResult={form?.scope === 'catalog' ? (form.imageDeploy ?? null) : null}
			/>
		{/if}
	{:else if data.tab === 'check'}
		{#key data.host.id}
			<CheckTab
				online={data.host.status === 'online'}
				hostName={data.host.name}
				report={form?.hostCheck ?? null}
				message={typeof form?.hostCheckMessage === 'string' ? form.hostCheckMessage : null}
				imageResults={form?.imageResults ?? null}
				copyRemoved={typeof form?.copyRemoved === 'string' ? form.copyRemoved : null}
				cleanupMessage={typeof form?.hostCleanupMessage === 'string' ? form.hostCleanupMessage : null}
			/>
		{/key}
	{:else if data.tab === 'ssh'}
		<SshAccessTab ssh={data.ssh ?? null} message={data.sshMessage ?? null} hostId={data.host.id} hostName={data.host.name} />
	{:else if data.tab === 'files'}
		{#if data.files}
			<ConfigFilesTab hostId={data.host.id} files={data.files} {form} />
		{/if}
	{:else if data.tab === 'policy'}
		<SectionNav inTab sections={policySections}>
			{#if data.policy}
				<PolicyTab hostName={data.host.name} tab={data.policy} online={data.host.status === 'online'} formMessage={policyMessage} formApply={form?.policyApply ?? null} />
			{/if}
			{#if data.canManageAccess}
				<HostEdgeSection
					hostId={data.host.id}
					hostName={data.host.name}
					edge={data.edge ?? null}
					loadMessage={data.edgeMessage ?? null}
					actionMessage={typeof form?.edgeMessage === 'string' ? form.edgeMessage : null}
					policyHref="?tab=policy&policy.edge=on"
				/>
				<section id="access" class="mt-8">
					<h2 class="mb-3 text-lg font-semibold tracking-tight">{t('phost_access')}</h2>
					{#if data.accessMessage}
						<Notice tone="error"><MessageText text={data.accessMessage} /></Notice>
					{:else if data.accessNotes && data.accessNotes.length > 0}
						<Notice tone="error">{data.accessNotes.map((note) => t(note.text, { count: note.count })).join(' ')}</Notice>
					{/if}
					{#if data.accessLoaded}
						<HostAccessEditor
							hostId={data.host.id}
							hostName={data.host.name}
							rows={data.access ?? []}
							projects={data.accessProjects ?? []}
							programs={data.host.programs}
							setAction={actionUrlFrom(page.url, 'setAccess')}
							removeAction={actionUrlFrom(page.url, 'removeAccess')}
							message={accessFailure?.message ?? null}
							conflictProjectId={accessFailure?.accessConflict?.projectId ?? null}
						/>
					{/if}
				</section>
			{/if}
		</SectionNav>
	{:else}
		<ProcessesTab
			sort={data.processSort}
			processes={data.processes}
			message={data.processesMessage}
			serviceLinks={data.serviceLinks}
			unnamedPorts={data.unnamedPorts}
		/>
	{/if}
{/if}
