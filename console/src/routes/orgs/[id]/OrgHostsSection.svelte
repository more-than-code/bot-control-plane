<script lang="ts">
	import ShieldOff from '@lucide/svelte/icons/shield-off';
	import AgentVersion from '$lib/components/AgentVersion.svelte';
	import { ORG_ERROR_ID } from '$lib/org-view';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import Unplug from '@lucide/svelte/icons/unplug';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { page } from '$app/state';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { DataTable, searchRows, type Column } from '@more-than-code/product-kit-web/data-table';
	import { FilterBar } from '@more-than-code/product-kit-web/filter-bar';
	import HostAccessEditor from '$lib/components/HostAccessEditor.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import type { Host } from '$lib/api-types';
	import { accessSummary, type AccessActionData, type AccessProject } from '$lib/host-access';
	import { afterHostRemoved, canRenameHost, hostLabel, nextRenameToast, ORG_HOSTS_HEADING_ID, revokedLast, type HostRename } from '$lib/host-name';
	import { toastHostRemoved, toastHostRenamed } from '$lib/success-toast';
	import RenameHost from './RenameHost.svelte';
	import { CELL_LINK } from '$lib/table-cells';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';

	let {
		hosts,
		omitted,
		truncated,
		projects,
		message,
		accessFailure = null,
		renameFailure = null,
		personal = false
	}: {
		hosts: Host[];
		omitted: number;
		truncated: boolean;
		/** The org's projects, for the access editor. */
		projects: AccessProject[];
		message: string | null;
		/** The last failed access write; its host's dialog opens again on it. */
		accessFailure?: AccessActionData | null;
		/** The last failed rename: that host's Rename dialog opens again with the message. */
		renameFailure?: { hostId: string; message: string | null } | null;
		/** The person's own account (api-v1 v1.126). */
		personal?: boolean;
	} = $props();

	// Revoked hosts after live ones (api-v1 v1.38: a revoked host keeps its name, which a live one may share).
	const rows = $derived(revokedLast(hosts));

	const columns = $derived<Column<Host>[]>([
		{ key: 'name', label: t('common_name'), sortable: true, value: (host) => host.name, class: 'whitespace-normal break-words' },
		{ key: 'status', label: t('common_status'), sortable: true, searchable: false, value: (host) => host.status },
		{ key: 'access', label: t('host_access_column'), value: (host) => accessSummary(host.access), class: 'whitespace-normal break-words' },
		{ key: 'seen', label: t('host_last_seen'), sortable: true, searchable: false, value: (host) => host.last_seen_at },
		{ key: 'version', label: t('host_version'), searchable: false, value: (host) => host.agent_version },
		{ key: 'actions', label: t('common_actions'), srLabel: true }
	]);
	const table = tableUrl('hosts');
	const shown = $derived(searchRows(rows, columns, table.values.q));

	// The access dialog of the host whose write just failed opens again, with the message inside it.
	let openHostId = $state<string | null>(null);
	$effect(() => {
		if (accessFailure?.accessHostId) openHostId = accessFailure.accessHostId;
	});

	// The rename toast lives here, not in the dialog: the reload after a rename can unmount the row.
	let pendingRename: HostRename | null = null;
	function renameToast(event: Parameters<typeof nextRenameToast>[1]) {
		const next = nextRenameToast(pendingRename, event);
		pendingRename = next.pending;
		if (next.fire) toastHostRenamed(next.fire.from, next.fire.to);
	}

	// Remove (api-v1 v1.40): the reload drops the row, so the dialog is gone by the time this runs.
	function removed(label: string) {
		afterHostRemoved(label, toastHostRemoved, (id) => document.getElementById(id)?.focus());
	}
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
<h2 id={ORG_HOSTS_HEADING_ID} tabindex="-1" class="sr-only">{t('host_list')}</h2>
{#if rows.length > 0}
	<FilterBar
		bind:query={() => table.values.q, (next) => (table.values.q = next)}
		searchLabel={t('host_search')}
		count={shown.length}
		total={rows.length}
		active={table.values.q !== ''}
		onclear={() => table.reset(['q'])}
	/>
{/if}
<DataTable
	rows={shown}
	{columns}
	label={t('host_list')}
	emptyFiltered={t('host_no_match')}
	total={rows.length}
	rowKey={(host) => host.id}
	pageSize={25}
	resetOn={[table.values.q]}
	bind:sort={() => table.sort, (next) => (table.sort = next)}
	bind:page={() => table.page, (next) => (table.page = next)}
>
	{#snippet empty()}
		{t(personal ? 'host_none_in_account' : 'host_none_in_org')}
	{/snippet}
	{#snippet cell(host, column)}
		{#if column.key === 'name'}
			<a class={CELL_LINK} href="/hosts/{host.id}" aria-label={host.status === 'revoked' ? hostLabel(host) : undefined}>{host.name}</a>
		{:else if column.key === 'status'}
			<StatusBadge status={host.status} />
			{#if host.ssh_session}<a class="{CELL_LINK} block text-sm" href="/hosts/{host.id}?tab=ssh">{t('ssh_open_row')}</a>{/if}
		{:else if column.key === 'access'}
			{accessSummary(host.access)}
		{:else if column.key === 'seen'}
			<LocalTime iso={host.last_seen_at} />
		{:else if column.key === 'version'}
			<AgentVersion {host} canUpgrade compact />
		{:else}
			<div class="flex items-center gap-1">
				<Dialog.Root
					bind:open={() => openHostId === host.id, (next) => (openHostId = next ? host.id : openHostId === host.id ? null : openHostId)}
				>
					<RowAction label={t('host_manage_access', { host: hostLabel(host) })} icon={ShieldCheck}>
						{#snippet trigger(props)}
							<Dialog.Trigger {...props}>
								<ShieldCheck class="size-4" />
							</Dialog.Trigger>
						{/snippet}
					</RowAction>
					<Dialog.Content class="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-2xl">
						<Dialog.Header>
							<Dialog.Title>{t('host_access_title', { host: hostLabel(host) })}</Dialog.Title>
							<Dialog.Description>{t(personal ? 'host_access_about_account' : 'host_access_about')}</Dialog.Description>
						</Dialog.Header>
						<HostAccessEditor
							hostId={host.id}
							hostName={host.name}
							rows={host.access ?? []}
							{projects}
							programs={host.programs}
							setAction={actionUrlFrom(page.url, 'setAccess')}
							removeAction={actionUrlFrom(page.url, 'removeAccess')}
							tableId="hostaccess"
							message={accessFailure?.accessHostId === host.id ? accessFailure.message : null}
							conflictProjectId={accessFailure?.accessConflict?.hostId === host.id ? accessFailure.accessConflict.projectId : null}
						/>
					</Dialog.Content>
				</Dialog.Root>
				{#if host.ssh_session}
					<ConfirmAction
						closeOnFailure
						failureFocusId={ORG_ERROR_ID}
						id="end-ssh-session-{host.id}"
						action={actionUrlFrom(page.url, 'endHostSession')}
						label={t('ssh_end')}
						confirmLabel={t('ssh_end')}
						message={t('ssh_end_confirm', { host: host.name })}
						hidden={[{ name: 'session_id', value: host.ssh_session }]}
						rowLabel={t('ssh_end_row', { host: hostLabel(host) })}
						icon={Unplug}
						destructive
					/>
				{/if}
				{#if canRenameHost(host)}
					<RenameHost
						action={actionUrlFrom(page.url, 'renameHost')}
						hostId={host.id}
						name={host.name}
						failed={renameFailure?.hostId === host.id}
						message={renameFailure?.hostId === host.id ? renameFailure.message : null}
						onRenamed={(rename, dialogOpen) => renameToast({ kind: 'succeeded', rename, dialogOpen })}
						onClosed={() => renameToast({ kind: 'closed', hostId: host.id })}
					/>
				{/if}
				{#if host.status !== 'revoked'}
					<ConfirmAction
						closeOnFailure
						failureFocusId={ORG_ERROR_ID}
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
				{:else}
					{@const removedLabel = hostLabel(host)}
					<ConfirmAction
						closeOnFailure
						failureFocusId={ORG_ERROR_ID}
						id="remove-host-{host.id}"
						action={actionUrlFrom(page.url, 'removeHost')}
						label={t('common_remove')}
						confirmLabel={t('common_remove')}
						message={t('host_remove_confirm', { host: removedLabel })}
						hidden={[{ name: 'host_id', value: host.id }]}
						rowLabel={t('host_remove_row', { host: hostLabel(host) })}
						icon={Trash2}
						destructive
						onSuccess={() => removed(removedLabel)}
					/>
				{/if}
			</div>
		{/if}
	{/snippet}
</DataTable>
