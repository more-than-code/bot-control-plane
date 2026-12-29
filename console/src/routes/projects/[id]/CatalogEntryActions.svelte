<script lang="ts">
	import Trash2 from '@lucide/svelte/icons/trash-2';
	/** A catalog entry's Actions cell (the kit table's cell snippet): Deploy, Edit and the ⋯ menu, with their dialogs. */
	import { page } from '$app/state';
	import { untrack } from 'svelte';
	import type { CatalogEntry, Host } from '$lib/api-types';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { RowMenu } from '@more-than-code/product-kit-web/row-menu';
	import { t } from '$lib/i18n';
	import { demoSeat } from '$lib/demo-seat.svelte';
	import { CATALOG_CELL } from '$lib/catalog-copies';
	import type { CatalogEditorState, ImageDeployState, ImageEditorState } from '$lib/project-action';
	import { catalogEntryMenuId, demoMenuItems, entryMenuItems, type MenuKey, rowMenuItems } from '$lib/row-menu';
	import { actionUrlFrom } from '$lib/url';
	import CatalogDeployDialog from './CatalogDeployDialog.svelte';
	import DemoActions, { type DemoRequest } from './DemoActions.svelte';
	import DemoHistoryDialog from './DemoHistoryDialog.svelte';
	import CatalogEntryDialog from './CatalogEntryDialog.svelte';
	import CatalogImageDialog from './CatalogImageDialog.svelte';
	import ImageVersionsDialog from './ImageVersionsDialog.svelte';
	import CatalogCloneDialog from './CatalogCloneDialog.svelte';
	import { opensEditFor } from '$lib/catalog-clone';
	import { ghcrRepository } from '$lib/image-versions';

	let {
		entry,
		canOwner,
		canAdmin,
		hosts,
		projectId,
		projectSlug = null,
		hostsIncomplete = false,
		editor = null,
		imageEditor = null,
		imageDeploy = null,
		onImageSaved,
		onPermissions,
		taken = [],
		editRequest = 0,
		onEditRequestUsed,
		onCloned,
		deployLog = null,
		onDeployLogClosed,
		linkedKey = null,
		onLinkedKeyClosed
	}: {
		entry: CatalogEntry;
		canOwner: boolean;
		canAdmin: boolean;
		hosts: Host[];
		projectId: string;
		/** For the shared-network hints and block reasons. */
		projectSlug?: string | null;
		/** The host list was truncated or could not be read (the shared networks hint says so). */
		hostsIncomplete?: boolean;
		editor?: CatalogEditorState | null;
		imageEditor?: ImageEditorState | null;
		imageDeploy?: ImageDeployState | null;
		onImageSaved?: (name: string) => void;
		/** The ⋯ menu's Permissions item: the section opens the drawer, which reads the grants itself. */
		onPermissions?: () => void;
		/** The catalog's entry names, for the Clone dialog's default name. */
		taken?: string[];
		/** A new value (a counter) opens this entry's Edit dialog: the section asks for it after a clone made this entry. */
		editRequest?: number;
		/** The row opened Edit for `editRequest`: the section clears it, so a row that mounts again later does not reopen it. */
		onEditRequestUsed?: () => void;
		/** A clone of this entry was made (api-v1 v1.66). */
		onCloned?: (name: string) => void;
		/** A `catalog.deploy` link for this entry (api-v1 v1.67): open Deploy on that deploy's log. */
		deployLog?: { hostId: string; deployId: string } | null;
		/** The Deploy drawer opened for `deployLog` closed. */
		onDeployLogClosed?: () => void;
		/** A `catalog.key` link's key of this entry: open Edit on it. */
		linkedKey?: string | null;
		/** The Edit drawer opened for `linkedKey` closed. */
		onLinkedKeyClosed?: () => void;
	} = $props();

	const canEdit = $derived(canOwner || canAdmin);
	/** The public demo's visitor: view only but for the demo's own five actions, so these and the deploys have drawers of their own. */
	const demo = $derived(page.data.demo != null && entry.kind === 'image');
	const deploys = $derived(entry.kind === 'image' && entry.my_actions.includes('deploy'));
	/** api-v1 v1.45: a ghcr.io image's package versions, for owners and admins. */
	const versionsImage = $derived(entry.kind === 'image' && canEdit ? ghcrRepository(entry.spec.image) : null);
	const menuItems = $derived(
		demo
			? demoMenuItems(entry.name, demoSeat.view)
			: entryMenuItems({ name: entry.name, deploy: deploys, edit: canEdit, owner: canOwner, versions: versionsImage != null })
	);
	let showVersions = $state(false);
	const menuId = $derived(catalogEntryMenuId(entry.id));

	/** A deploy, rollback or remove is running: the row's actions wait. */
	let rowBusy = $state(false);

	function setRowBusy(busy: boolean) {
		rowBusy = busy;
	}

	// The ⋯ menu opens Deploy and Edit (below `sm`) and Delete by bumping these counters.
	let requests = $state({ history: 0, deploy: 0, edit: 0, delete: 0 });

	let demoRequest = $state.raw<DemoRequest | null>(null);

	// The section asks for this entry's Edit after cloning into it. The row may mount with the request already set
	// (the reload that shows the new entry), so it starts from 0 rather than from the first value.
	let editSeen = 0;
	$effect(() => {
		const request = editRequest;
		if (!opensEditFor(request, editSeen)) return;
		editSeen = request;
		untrack(() => {
			requests.edit += 1;
			onEditRequestUsed?.();
		});
	});
	let showClone = $state(false);

	// A new `catalog.deploy` link opens Deploy on that deploy's log, once per link.
	let logSeen = '';
	let logRequest = $state<{ hostId: string; deployId: string; n: number } | null>(null);
	$effect(() => {
		const link = deployLog;
		const key = link ? `${link.hostId}/${link.deployId}` : '';
		if (key === logSeen) return;
		logSeen = key;
		if (link == null || !deploys) return;
		untrack(() => {
			logRequest = { hostId: link.hostId, deployId: link.deployId, n: (logRequest?.n ?? 0) + 1 };
			requests.deploy += 1;
		});
	});

	// A new `catalog.key` link opens Edit on that key, once per link.
	let keySeen: string | null = null;
	$effect(() => {
		const key = linkedKey;
		if (key === keySeen) return;
		keySeen = key;
		if (key != null) untrack(() => (requests.edit += 1));
	});

	function cloneClosed(name: string | null) {
		showClone = false;
		if (name) onCloned?.(name);
	}

	function onMenu(key: MenuKey) {
		if (demo && key !== 'history') {
			if (key === 'deploy' || key === 'restart' || key === 'rollback' || key === 'stop' || key === 'remove')
				demoRequest = { action: key, n: (demoRequest?.n ?? 0) + 1 };
			return;
		}
		if (key === 'permissions') {
			// The drawer takes focus and closes back to the ⋯ button.
			onPermissions?.();
			return;
		}
		if (key === 'versions') {
			showVersions = true;
			return;
		}
		if (key === 'clone') {
			showClone = true;
			return;
		}
		if (key === 'history' || key === 'deploy' || key === 'edit' || key === 'delete') requests[key] += 1;
	}
</script>

<!-- Fixed slots: [Deploy] [Edit] [ ] [⋯ Permissions, Delete]. An action that does not apply keeps its
     slot empty, so icons line up with the copies' [Start/Stop] [Restart] [Logs] [⋯]. A click here never
     toggles the row. -->
<fieldset disabled={rowBusy} class={CATALOG_CELL.actionsGroup} data-no-row-toggle>
	<span class="max-sm:hidden" data-slot-deploy>
		{#if entry.kind === 'image' && demo}
			<DemoActions {entry} request={demoRequest} fallbackFocusId={menuId} />
		{:else if entry.kind === 'image' && deploys}
			<CatalogDeployDialog
				{entry}
				{hosts}
				deployAction={actionUrlFrom(page.url, 'catalogDeploy')}
				rollbackAction={actionUrlFrom(page.url, 'catalogRollback')}
				removeAction={actionUrlFrom(page.url, 'catalogRemove')}
				confirmAction={actionUrlFrom(page.url, 'catalogConfirm')}
				historyAction={actionUrlFrom(page.url, 'catalogDeploys')}
				logAction={actionUrlFrom(page.url, 'catalogDeployLog')}
				{logRequest}
				onClosed={logRequest ? onDeployLogClosed : undefined}
				result={imageDeploy?.name === entry.name ? imageDeploy : null}
				disabled={rowBusy}
				onRowBusy={setRowBusy}
				{projectId}
				{projectSlug}
				openRequest={requests.deploy}
				fallbackFocusId={menuId}
				onOpenEntry={canEdit ? () => (requests.edit += 1) : undefined}
			/>
		{:else}
			<span class="block size-7" aria-hidden="true" data-empty-slot></span>
		{/if}
	</span>
	<span class="max-sm:hidden" data-slot-edit>
		{#if entry.kind === 'image' && demo}
			<DemoHistoryDialog {entry} {projectId} host={hosts[0] ?? null} openRequest={requests.history} fallbackFocusId={menuId} />
		{:else if canEdit && entry.kind === 'program'}
			<CatalogEntryDialog
				mode="edit"
				{entry}
				{hosts}
				saveAction={actionUrlFrom(page.url, 'catalogUpdate')}
				parseAction={actionUrlFrom(page.url, 'catalogParse')}
				setsAction={actionUrlFrom(page.url, 'catalogEnvSets')}
				revealed={editor?.mode === 'edit' && editor.name === entry.name}
				editor={editor?.mode === 'edit' && editor.name === entry.name ? editor : null}
				disabled={rowBusy}
				openRequest={requests.edit}
				fallbackFocusId={menuId}
			/>
		{:else if canEdit && entry.kind === 'image'}
			<CatalogImageDialog
				mode="edit"
				{entry}
				{hosts}
				{hostsIncomplete}
				{projectSlug}
				saveAction={actionUrlFrom(page.url, 'catalogUpdate')}
				setsAction={actionUrlFrom(page.url, 'catalogEnvSets')}
				filesAction={actionUrlFrom(page.url, 'catalogFiles')}
				tagsAction={actionUrlFrom(page.url, 'catalogImageTags')}
				digestAction={actionUrlFrom(page.url, 'catalogImageDigest')}
				revealed={imageEditor?.mode === 'edit' && imageEditor.name === entry.name}
				editor={imageEditor?.mode === 'edit' && imageEditor.name === entry.name ? imageEditor : null}
				onSaved={onImageSaved}
				{linkedKey}
				onClosed={linkedKey ? onLinkedKeyClosed : undefined}
				disabled={rowBusy}
				openRequest={requests.edit}
				fallbackFocusId={menuId}
			/>
		{:else}
			<span class="block size-7" aria-hidden="true" data-empty-slot></span>
		{/if}
	</span>
	<span class="block size-7 max-sm:hidden" aria-hidden="true" data-empty-slot></span>
	<RowMenu
		id={menuId}
		label={t('catalog_more_actions', { name: entry.name })}
		subject={entry.name}
		items={rowMenuItems(menuItems, onMenu)}
		keepSlot
	/>
	{#if showVersions && versionsImage}
		<ImageVersionsDialog
			image={versionsImage}
			entry={entry.name}
			{projectId}
			readAction={actionUrlFrom(page.url, 'catalogImageVersions')}
			deleteAction={actionUrlFrom(page.url, 'catalogImageVersionDelete')}
			returnFocusId={menuId}
			onClosed={() => (showVersions = false)}
		/>
	{/if}
	{#if showClone && canOwner}
		<CatalogCloneDialog
			{entry}
			{taken}
			action={actionUrlFrom(page.url, 'catalogClone')}
			returnFocusId={menuId}
			onClosed={cloneClosed}
		/>
	{/if}
	{#if canOwner}
		<ConfirmAction
			id="delete-catalog-{entry.id}"
			action={actionUrlFrom(page.url, 'catalogDelete')}
			label={t('catalog_delete')}
			confirmLabel={t('catalog_delete')}
			icon={Trash2}
			destructive
			message={entry.kind === 'image'
				? t('catalog_delete_image', { name: entry.name })
				: t('catalog_delete_program', { name: entry.name })}
			hidden={[{ name: 'name', value: entry.name }]}
			rowLabel={t('menu_delete', { name: entry.name })}
			showTrigger={false}
			openRequest={requests.delete}
			fallbackFocusId={menuId}
		/>
	{/if}
</fieldset>
