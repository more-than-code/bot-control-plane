<script lang="ts">
	import type { Snippet } from 'svelte';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import RefreshButton from '$lib/components/RefreshButton.svelte';
	import Tabs from '$lib/components/Tabs.svelte';
	import type { Org } from '$lib/api-types';
	import { t } from '$lib/i18n';
	import { orgName } from '$lib/org-name';
	import type { OrgScope } from '$lib/org-view';
	import { roleName } from '$lib/roles';

	/** The heading and the tabs of an organization's pages: `/orgs/[id]` and `/orgs/[id]/relay`. */
	let {
		org,
		canAdmin,
		ssh,
		current,
		buttons
	}: {
		org: Pick<Org, 'id' | 'name' | 'role' | 'personal' | 'account'> & { handle?: string | null };
		canAdmin: boolean;
		/** SSH access, with the relay, is for the server's owner, in an organization they own. */
		ssh: boolean;
		current: OrgScope | 'ssh';
		/** The open tab's own buttons, after Refresh. */
		buttons?: Snippet;
	} = $props();

	const tabs = $derived([
		{ key: 'projects', label: t('shell_projects'), href: `/orgs/${org.id}?tab=projects` },
		...(canAdmin ? [{ key: 'hosts', label: t('host_list'), href: `/orgs/${org.id}?tab=hosts` }] : []),
		...(ssh ? [{ key: 'ssh', label: t('ssh_tab'), href: `/orgs/${org.id}/relay` }] : []),
		...(org.personal ? [] : [{ key: 'members', label: t('perm_members'), href: `/orgs/${org.id}?tab=members` }]),
		...(canAdmin ? [{ key: 'settings', label: t('project_settings'), href: `/orgs/${org.id}?tab=settings` }] : [])
	]);
</script>

<PageHeader
	title={orgName(org)}
	subtitle={org.personal
		? t('org_subtitle_account')
		: org.handle
		? t('org_subtitle_handle', { handle: org.handle, role: roleName(org.role) })
		: t('org_subtitle', { role: roleName(org.role) })}
>
	{#snippet actions()}
		<RefreshButton />
		{@render buttons?.()}
	{/snippet}
</PageHeader>
<Tabs label={t('org_sections')} {current} items={tabs} />
