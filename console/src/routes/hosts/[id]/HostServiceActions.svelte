<script lang="ts">
	import { t } from '$lib/i18n';
	import { browser } from '$app/environment';
	import { page } from '$app/state';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { RowMenu } from '@more-than-code/product-kit-web/row-menu';
	import type { ServiceRuntime } from '$lib/api-types';
	import { CATALOG_CELL } from '$lib/catalog-copies';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { canRemoveContainer, hostServiceControls, hostServiceMenu, hostServiceName, removeContainerMessage, type HostServiceRow } from '$lib/host-services';
	import type { CatalogRunState } from '$lib/project-action';
	import type { MenuKey } from '$lib/row-menu';
	import { toastContainerRemoved } from '$lib/success-toast';
	import { catalogActionUrl } from '$lib/url';
	import { randomUuid } from '$lib/uuid';
	import ServiceRowActions from '../../projects/[id]/ServiceRowActions.svelte';

	/** One row's actions on the host's Services tab: the project page's own controls, plus Open in project and Remove container. */
	let {
		row,
		runtime,
		runResult = null,
		removeResultId = null,
		failureFocusId
	}: {
		row: HostServiceRow;
		/** Null: its state is still being read. */
		runtime: ServiceRuntime | null;
		runResult?: CatalogRunState | null;
		/** The last Remove's answer on this page: a new one starts a new idempotency key. */
		removeResultId?: string | null;
		/** The tab's notice for a failed Remove. */
		failureFocusId: string;
	} = $props();

	let requests = $state({ state: 0, restart: 0, logs: 0, remove: 0 });
	const name = $derived(hostServiceName(row));
	const menuId = $derived(`host-service-menu-${row.id}`);
	const items = $derived(hostServiceMenu(row, runtime, { action: onMenu, remove: () => (requests.remove += 1) }));

	function onMenu(key: MenuKey) {
		if (key === 'state' || key === 'restart' || key === 'logs') requests[key] += 1;
	}

	let removeKey = $state('');
	$effect(() => {
		void removeResultId;
		if (browser) removeKey = randomUuid();
	});
</script>

{#if items.length > 0}
	<ServiceRowActions
		class={CATALOG_CELL.actionsGroup}
		controls={hostServiceControls(row, runtime)}
		hostId={row.host_id}
		hostName={row.host_name}
		serviceId={row.id}
		project={row.project}
		{runResult}
		stateRequest={requests.state}
		restartRequest={requests.restart}
		logsRequest={requests.logs}
		fallbackFocusId={menuId}
		extra={more}
	/>
	{#if canRemoveContainer(row)}
		<ConfirmAction
			id="remove-container-{row.id}"
			action={catalogActionUrl(page.url, 'catalogRemove', row.project)}
			label={t('hsvc_remove')}
			confirmLabel={t('hsvc_remove_name', { name })}
			destructive
			message={removeContainerMessage(row)}
			messageClass="break-words"
			icon={Trash2}
			hidden={[
				{ name: 'name', value: name },
				{ name: 'host_id', value: row.host_id },
				{ name: 'idempotency_key', value: removeKey }
			]}
			showTrigger={false}
			openRequest={requests.remove}
			fallbackFocusId={menuId}
			closeOnFailure
			{failureFocusId}
			pendingLabel={t('hsvc_removing')}
			onSuccess={() => toastContainerRemoved(name, row.host_name)}
		/>
	{/if}
{/if}

{#snippet more()}
	<RowMenu id={menuId} label={t('catalog_more_actions', { name })} subject={name} drop={[t('copy_on_host', { name, host: row.host_name })]} {items} keepSlot />
{/snippet}
