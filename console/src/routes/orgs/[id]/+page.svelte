<script lang="ts">
	import { browser } from '$app/environment';
	import { page } from '$app/state';
	import { refusedTabNote } from '$lib/tab-refused';
	import type { Host } from '$lib/api-types';
	import AddHost from '$lib/components/AddHost.svelte';
	import NewProject from '$lib/components/NewProject.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import MessageText from '$lib/components/MessageText.svelte';
	import RefreshButton from '$lib/components/RefreshButton.svelte';
	import Tabs from '$lib/components/Tabs.svelte';
	import { accessFailureOf } from '$lib/host-access';
	import { t } from '$lib/i18n';
	import { readHosts, startHostsRefresh } from '$lib/hosts-refresh';
	import type { OrgActionData, OrgScope } from '$lib/org-view';
	import { orgInWords, orgName } from '$lib/org-name';
	import { roleName } from '$lib/roles';
	import { actionUrlFrom } from '$lib/url';
	import BackupStorageCard from './BackupStorageCard.svelte';
	import OrgDomainsSection from './OrgDomainsSection.svelte';
	import OrgHostsSection from './OrgHostsSection.svelte';
	import OrgMembersSection from './OrgMembersSection.svelte';
	import OrgProjectsSection from './OrgProjectsSection.svelte';
	import OrgSettingsSection from './OrgSettingsSection.svelte';

	let { data, form } = $props();

	const action = $derived((form ?? null) as OrgActionData | null);
	const accessFailure = $derived(accessFailureOf(form));
	const renameFailure = $derived(action?.field === 'renameHost' && action.hostId ? { hostId: action.hostId, message: action.message ?? null } : null);
	const name = $derived(data.org ? orgName(data.org) : '');
	const inWords = $derived(data.org ? orgInWords(data.org) : '');
	const scope = $derived<OrgScope>(action?.scope ?? data.tab ?? 'projects');
	// A link to an admin-only tab that this role cannot use says so (DD i3pt).
	const refusedNote = $derived(data.org && !action?.scope ? refusedTabNote('org', page.url.searchParams.get('tab'), scope, name) : null);

	// The Hosts tab re-reads its hosts while open (status, agent version, "Update available"). A read counts only
	// for the load it started from (`base`, kept raw so it stays that array), so a fresh load or navigation always
	// wins; a failed read keeps the list.
	let refreshed = $state.raw<{ base: Host[]; hosts: Host[] } | null>(null);
	const hosts = $derived(refreshed && refreshed.base === data.hosts.items ? refreshed.hosts : data.hosts.items);
	const hostsMessage = $derived(hosts === data.hosts.items ? data.hosts.message : null);
	const hostsOpen = $derived(scope === 'hosts' && data.org != null);
	$effect(() => {
		if (!browser || !hostsOpen || !data.org) return;
		const path = `/v1/orgs/${data.org.id}/hosts`;
		return startHostsRefresh({
			doc: document,
			refresh: async () => {
				const base = data.hosts.items;
				const next = await readHosts(fetch, path);
				if (base === data.hosts.items) refreshed = { base, hosts: next };
			}
		});
	});

	// A dialog form's message shows in its dialog, not on the page.
	const sectionMessage = $derived(action?.scope === scope && !action.field && !accessFailure ? (action.message ?? null) : null);
	const fieldMessage = (field: OrgActionData['field']) => (action?.field === field ? (action?.message ?? null) : null);
	const accessProjects = $derived(data.projects.items.map((project) => ({ id: project.id, name: project.name, slug: project.slug })));

	const tabs = $derived(
		data.org
			? [
					{ key: 'projects', label: t('shell_projects'), href: `/orgs/${data.org.id}?tab=projects` },
					...(data.canAdmin ? [{ key: 'hosts', label: t('host_list'), href: `/orgs/${data.org.id}?tab=hosts` }] : []),
					...(data.org.personal ? [] : [{ key: 'members', label: t('perm_members'), href: `/orgs/${data.org.id}?tab=members` }]),
					...(data.canAdmin ? [{ key: 'settings', label: t('project_settings'), href: `/orgs/${data.org.id}?tab=settings` }] : [])
				]
			: []
	);
</script>

<svelte:head>
	<title>{name || t('common_organization')} · Deploybot</title>
</svelte:head>

{#if !data.org}
	<PageHeader title={t('common_organization')} />
	<Notice tone="error"><MessageText text={data.message ?? t('org_unavailable')} /></Notice>
{:else}
	<PageHeader
		title={name}
		subtitle={data.org.personal
			? t('org_subtitle_account')
			: data.org.handle
			? t('org_subtitle_handle', { handle: data.org.handle, role: roleName(data.org.role) })
			: t('org_subtitle', { role: roleName(data.org.role) })}
	>
		{#snippet actions()}
			<RefreshButton />
			{#if scope === 'projects' && data.canAdmin}
				<NewProject
					action={actionUrlFrom(page.url, 'createProject')}
					failed={fieldMessage('createProject') != null}
					message={fieldMessage('createProject')}
				/>
			{:else if scope === 'hosts' && !data.projects.message}
				<AddHost projects={accessProjects} {hosts} />
			{/if}
		{/snippet}
	</PageHeader>
	<Tabs label={t('org_sections')} current={scope} items={tabs} />
	{#if refusedNote}
		<div class="mt-4 max-w-full min-w-0 break-words" data-refused-tab><Notice tone="info">{refusedNote}</Notice></div>
	{/if}

	{#if scope === 'projects'}
		<OrgProjectsSection
			projects={data.projects.items}
			omitted={data.projects.omitted}
			truncated={data.projects.truncated}
			message={sectionMessage ?? data.projects.message}
			canAdmin={data.canAdmin}
		/>
	{:else if scope === 'hosts'}
		{#if data.owner && data.canOwner}
			<p class="mb-4 text-sm"><a class="underline underline-offset-3" href="/orgs/{data.org.id}/relay">{t('relay_title')}</a></p>
		{/if}
		<OrgHostsSection
			{hosts}
			omitted={data.hosts.omitted}
			truncated={data.hosts.truncated}
			projects={accessProjects}
			message={sectionMessage ?? hostsMessage ?? data.projects.message}
			{accessFailure}
			{renameFailure}
			personal={data.org.personal}
		/>
	{:else if scope === 'members'}
		<OrgMembersSection
			members={data.members.items}
			omitted={data.members.omitted}
			truncated={data.members.truncated}
			canAdmin={data.canAdmin}
			canOwner={data.canOwner}
			currentUserId={data.userId}
			orgId={data.org.id}
			orgName={inWords}
			message={sectionMessage ?? data.members.message}
			addMemberMessage={fieldMessage('addMember')}
		/>
	{:else if scope === 'settings'}
		<OrgDomainsSection
			domains={data.domains.items}
			omitted={data.domains.omitted}
			projects={data.projects.items}
			message={data.domains.message}
			addMessage={fieldMessage('addDomain')}
			rowMessage={fieldMessage('domain')}
			rowMessageId={action?.domainId ?? null}
			verifiedId={action?.field === 'domainVerified' ? (action.domainId ?? null) : null}
		/>
		<BackupStorageCard
			storage={data.storage}
			message={data.storageMessage}
			saveMessage={fieldMessage('saveStorage')}
			removeMessage={fieldMessage('removeStorage')}
			stepUp={action?.stepUp === true}
			orgId={data.org.id}
			orgName={inWords}
			personal={data.org.personal}
		/>
		<OrgSettingsSection org={data.org} canOwner={data.canOwner} message={sectionMessage} handleError={action?.field === 'handle' ? action.handleError : null} />
	{/if}
{/if}
