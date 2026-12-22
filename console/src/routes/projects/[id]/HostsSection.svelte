<script lang="ts">
	import ShieldOff from '@lucide/svelte/icons/shield-off';
	import Ban from '@lucide/svelte/icons/ban';
	import AgentVersion from '$lib/components/AgentVersion.svelte';
	import type { Snippet } from 'svelte';
	import LogOut from '@lucide/svelte/icons/log-out';
	import { page } from '$app/state';
	import { t, textParts } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import type { Host } from '$lib/api-types';
	import type { AccessActionData } from '$lib/host-access';
	import { hostLabel, revokedLast } from '$lib/host-name';
	import { tableUrl } from '$lib/table-url';
	import { CELL_LINK } from '$lib/table-cells';
	import { actionUrlFrom } from '$lib/url';
	import { Badge } from '@more-than-code/product-kit-web/badge';

	let {
		hosts,
		omitted,
		truncated,
		canAdmin,
		canOrgAdmin,
		projectId,
		orgId,
		message,
		hostsMessage,
		accessFailure = null,
		children
	}: {
		hosts: Host[];
		omitted: number;
		truncated: boolean;
		/** Admin+ of this project: may leave a host. */
		canAdmin: boolean;
		/** Owner or admin of the project's org: adds hosts and revokes credentials. */
		canOrgAdmin: boolean;
		projectId: string;
		orgId: string | null;
		message: string | null;
		hostsMessage: string | null;
		/** A failed Leave. A 409 offers to move this project's services to the organization. */
		accessFailure?: AccessActionData | null;
		/** Org-admin-only Add a host card, shown above the list. */
		children?: Snippet;
	} = $props();

	const columns = $derived<Column<Host>[]>([
		{ key: 'name', label: t('common_name'), class: 'whitespace-normal break-words' },
		{ key: 'access', label: t('phost_access') },
		{ key: 'status', label: t('common_status') },
		{ key: 'seen', label: t('host_last_seen') },
		{ key: 'version', label: t('host_version') },
		...(canAdmin || canOrgAdmin ? [{ key: 'actions', label: t('common_actions'), srLabel: true }] : [])
	]);
	const conflictHost = $derived(
		accessFailure?.accessConflict ? (hosts.find((host) => host.id === accessFailure.accessConflict?.hostId) ?? null) : null
	);
	const leaveFailureId = 'leave-host-error';
	// Revoked hosts after live ones (api-v1 v1.38: a revoked host keeps its name, which a live one may share).
	const rows = $derived(revokedLast(hosts));
	const table = tableUrl('hosts');
</script>

{#if message}
	<Notice tone="error"><MessageText text={message} /></Notice>
{/if}
{#if accessFailure}
	<div id={leaveFailureId} tabindex="-1" class="mb-4 grid gap-2 rounded-md focus-visible:ring-3 focus-visible:ring-ring">
		{#if conflictHost}
			<Notice tone="error">{t('phost_conflict', { host: conflictHost.name })}</Notice>
			<div>
				<ConfirmAction
					id="leave-reassign-{conflictHost.id}"
					action={actionUrlFrom(page.url, 'leaveAccess')}
					label={t('phost_move')}
					confirmLabel={t('phost_move')}
					icon={Ban}
					destructive={false}
					message={t('phost_move_confirm', { host: conflictHost.name })}
					hidden={[
						{ name: 'host_id', value: conflictHost.id },
						{ name: 'project_id', value: projectId },
						{ name: 'reassign', value: '1' }
					]}
				/>
			</div>
		{:else}
			<Notice tone="error"><MessageText text={accessFailure.message} /></Notice>
		{/if}
	</div>
{/if}
{@render children?.()}
{#if canAdmin && !canOrgAdmin && !hostsMessage}
	<p class="text-muted-foreground mb-4 text-sm">{t('phost_ask')}</p>
{/if}
{#if omitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_rows_omitted', { count: omitted })}</p>
{/if}
{#if truncated}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_more_items')}</p>
{/if}
<h2 class="sr-only">{t('host_list')}</h2>
<DataTable
	{rows}
	{columns}
	label={t('host_list')}
	rowKey={(host) => host.id}
	pageSize={25}
	bind:page={() => table.page, (next) => (table.page = next)}
>
	{#snippet empty()}
		{#if !hostsMessage && canOrgAdmin}
			{#each textParts('phost_none_add') as part, index (index)}{#if part.name === 'link'}<a class="text-primary underline underline-offset-4" href="#new-host">{t('addhost_title')}</a>{:else}{part.text}{/if}{/each}
		{:else if !hostsMessage && !canAdmin}
			{t('phost_none_ask')}
		{:else}
			{t('phost_none')}
		{/if}
	{/snippet}
	{#snippet cell(host, column)}
		{#if column.key === 'name'}
			<a class={CELL_LINK} href="/hosts/{host.id}" aria-label={host.status === 'revoked' ? hostLabel(host) : undefined}>{host.name}</a>
		{:else if column.key === 'access'}
			{#if host.access_level}
				<Badge variant="outline">{t(`access_${host.access_level}`)}</Badge>
			{:else}
				{t('common_na')}
			{/if}
		{:else if column.key === 'status'}
			<StatusBadge status={host.status} />
		{:else if column.key === 'seen'}
			<LocalTime iso={host.last_seen_at} />
		{:else if column.key === 'version'}
			<AgentVersion {host} canUpgrade={canOrgAdmin} compact />
		{:else}
			<div class="flex items-center gap-1">
				{#if canAdmin}
					<ConfirmAction
						id="leave-host-{host.id}"
						action={actionUrlFrom(page.url, 'leaveAccess')}
						label={t('phost_leave')}
						confirmLabel={t('phost_leave_host')}
						destructive={false}
						message={t('phost_leave_confirm', { host: host.name })}
						hidden={[
							{ name: 'host_id', value: host.id },
							{ name: 'project_id', value: projectId }
						]}
						rowLabel={t('phost_leave_row', { host: hostLabel(host) })}
						icon={LogOut}
						closeOnFailure
						failureFocusId={leaveFailureId}
					/>
				{/if}
				{#if canOrgAdmin && host.org_id === orgId && host.status !== 'revoked'}
					<ConfirmAction
						id="revoke-host-{host.id}"
						action={actionUrlFrom(page.url, 'revokeCredential')}
						label={t('host_revoke')}
						confirmLabel={t('host_revoke')}
						icon={ShieldOff}
						destructive
						message={t('host_revoke_confirm', { host: host.name })}
						hidden={[{ name: 'host_id', value: host.id }]}
						rowLabel={t('host_revoke_row', { host: host.name })}
					/>
				{/if}
			</div>
		{/if}
	{/snippet}
</DataTable>
