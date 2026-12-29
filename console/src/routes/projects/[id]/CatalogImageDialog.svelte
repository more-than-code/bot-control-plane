<script lang="ts">
	import { browser } from '$app/environment';
	import { enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import Pencil from '@lucide/svelte/icons/pencil';
	import Plus from '@lucide/svelte/icons/plus';
	import { untrack } from 'svelte';
	import { focusFallbackAfterClose } from '$lib/dialog-open';
	import { buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Sheet from '@more-than-code/product-kit-web/sheet';
	import DrawerResize from '$lib/components/DrawerResize.svelte';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import type { Host, ImageEntry } from '$lib/api-types';
	import {
		imageDialogReveal,
		imageNoticeOnCloseComplete,
		imageSaveView,
		settleImageAuxLoad,
		type DialogOutcome
	} from '$lib/dialog-open';
	import type { KnownSet } from '$lib/image-spec';
	import type { ImageEditorState } from '$lib/project-action';
	import CatalogImageForm from './CatalogImageForm.svelte';
	import EntryRoutes from './EntryRoutes.svelte';
	import PrivateKeys from './PrivateKeys.svelte';
	import ReadinessList from './ReadinessList.svelte';

	let {
		mode,
		entry = null,
		hosts = [],
		hostsIncomplete = false,
		projectSlug = null,
		saveAction,
		setsAction,
		filesAction,
		tagsAction = null,
		digestAction = null,
		revealed = false,
		editor = null,
		onSaved,
		disabled = false,
		openRequest = 0,
		fallbackFocusId = null,
		linkedKey = null,
		onClosed
	}: {
		mode: 'create' | 'edit';
		entry?: ImageEntry | null;
		/** The project's hosts, for the shared networks hint. */
		hosts?: Host[];
		/** The host list was truncated or could not be read. */
		hostsIncomplete?: boolean;
		projectSlug?: string | null;
		saveAction: string;
		setsAction: string;
		filesAction: string;
		tagsAction?: string | null;
		digestAction?: string | null;
		revealed?: boolean;
		editor?: ImageEditorState | null;
		onSaved?: (name: string) => void;
		disabled?: boolean;
		/** A new value (a counter) opens it: the row's "⋯" menu asks for it (below `sm`, where its icon is hidden). */
		openRequest?: number;
		/** Where focus goes when it closes and its own trigger is hidden (the menu button). */
		fallbackFocusId?: string | null;
		/** A `catalog.key` link's key: a plain one is pointed at in the form; for a private one the drawer lists the secrets first. */
		linkedKey?: string | null;
		/** The drawer has closed. */
		onClosed?: () => void;
	} = $props();

	/** The link's key is in the entry's own `env` (a plain value, api-v1 v1.128). */
	const inlineKey = $derived(linkedKey != null && entry != null && Object.hasOwn(entry.spec.env, linkedKey) ? linkedKey : null);
	const privateKey = $derived(inlineKey == null ? linkedKey : null);
	// The form points at the key once the checks above it are read: until then they still move the page and take the focus.
	let checksRead = $state(false);

	let open = $state(untrack(() => revealed));
	// The readiness band sits above the scrolling form (spec-agent-usability-1 §3 A): the first scroll of the form folds it. A new open starts unfolded.
	let readinessCollapsed = $state(false);
	// A confirmed public-address change re-runs the readiness list (its `routes` check).
	let routesSaved = $state(0);
	let readinessBand = $state<HTMLElement | null>(null);
	$effect(() => {
		if (open) readinessCollapsed = false;
	});
	function foldReadinessOnScroll(event: Event) {
		const target = event.target;
		if (readinessCollapsed || !(target instanceof HTMLElement) || readinessBand?.contains(target)) return;
		if (target.scrollTop > 24) readinessCollapsed = true;
	}
	// The row's "⋯" menu opens this by changing `openRequest`; closing returns focus to that menu button.
	let requestSeen = untrack(() => openRequest);
	$effect(() => {
		const request = openRequest;
		if (request === requestSeen) return;
		requestSeen = request;
		untrack(() => (open = true));
	});
	let openBefore = untrack(() => open);
	$effect(() => {
		const now = open;
		if (openBefore && !now) focusFallbackAfterClose(untrack(() => fallbackFocusId));
		openBefore = now;
	});
	let sawReveal = $state(untrack(() => revealed));
	let sawFailure = $state(untrack(() => revealed));
	let wasOpen = $state(untrack(() => revealed));
	let pendingSaved = $state<string | null>(null);
	// Resolved when bits-ui finishes closing, so the save's update() waits until the toast has fired.
	let closeWait: (() => void) | null = null;
	let sets = $state<KnownSet[]>([]);
	let setsMessage = $state<string | null>(null);
	let setsStatus = $state<'loading' | 'ready' | 'error'>('loading');
	let fetched = $state(false);
	let setsForm = $state<HTMLFormElement | null>(null);
	let files = $state<Array<{ name: string }>>([]);
	let filesMessage = $state<string | null>(null);
	let filesStatus = $state<'loading' | 'ready' | 'error'>('loading');
	let filesFetched = $state(false);
	let filesForm = $state<HTMLFormElement | null>(null);

	// A new failure opens the dialog. A run while it is still revealed does not write it open again.
	$effect(() => {
		const next = imageDialogReveal(untrack(() => ({ open, sawReveal })), revealed);
		open = next.open;
		sawReveal = next.sawReveal;
	});

	// Opening create or edit drops a name still waiting for its toast. A close keeps it.
	$effect(() => {
		const now = open;
		const previous = untrack(() => wasOpen);
		if (!previous && now) pendingSaved = null;
		wasOpen = now;
	});

	function settle(outcome: DialogOutcome, name: string): void | Promise<void> {
		const next = imageSaveView({ open, sawFailure }, outcome, name);
		open = next.open;
		sawFailure = next.sawFailure;
		if (next.savedName == null) {
			pendingSaved = null;
			return;
		}
		pendingSaved = next.savedName;
		return new Promise<void>((resolve) => {
			closeWait = resolve;
			// If bits-ui never reports the close, do not hold the save's update() forever.
			setTimeout(() => {
				if (closeWait === resolve) onDialogOpenChangeComplete(false);
			}, 1000);
		});
	}

	// bits-ui calls this after the drawer content has left the tree, so the toast is not announced inside aria-modal.
	function onDialogOpenChangeComplete(isOpen: boolean) {
		const next = imageNoticeOnCloseComplete(pendingSaved, isOpen);
		pendingSaved = next.pending;
		if (next.announce != null) onSaved?.(next.announce);
		if (!isOpen) {
			closeWait?.();
			closeWait = null;
			onClosed?.();
		}
	}

	// Names and key names only. This post does not replace the page form, so a later save keeps the list.
	$effect(() => {
		if (!open) {
			fetched = false;
			setsStatus = 'loading';
			setsMessage = null;
			sets = [];
			filesFetched = false;
			filesStatus = 'loading';
			filesMessage = null;
			files = [];
			return;
		}
		if (!browser || fetched || setsForm == null) return;
		fetched = true;
		setsForm.requestSubmit();
	});

	// File names only. Content is never on this post.
	$effect(() => {
		if (!open || !browser || filesFetched || filesForm == null) return;
		filesFetched = true;
		filesForm.requestSubmit();
	});

	function takeSets(data: Record<string, unknown> | null | undefined) {
		if (!data || !('catalogSets' in data)) {
			setsStatus = 'error';
			setsMessage = t('env_sets_failed');
			return;
		}
		const next = data.catalogSets;
		sets = Array.isArray(next) ? (next as KnownSet[]) : [];
		setsMessage = typeof data.catalogSetsMessage === 'string' ? data.catalogSetsMessage : null;
		setsStatus = setsMessage ? 'error' : 'ready';
	}

	function retrySets() {
		setsMessage = null;
		setsStatus = 'loading';
		setsForm?.requestSubmit();
	}

	function takeFiles(data: Record<string, unknown> | null | undefined) {
		if (!data || !('catalogFiles' in data)) {
			filesStatus = 'error';
			filesMessage = t('editor_files_failed');
			return;
		}
		const next = data.catalogFiles;
		files = Array.isArray(next) ? (next as Array<{ name: string }>) : [];
		filesMessage = typeof data.catalogFilesMessage === 'string' ? data.catalogFilesMessage : null;
		filesStatus = filesMessage ? 'error' : 'ready';
	}

	function retryFiles() {
		filesMessage = null;
		filesStatus = 'loading';
		filesForm?.requestSubmit();
	}
</script>

<Sheet.Root bind:open onOpenChangeComplete={onDialogOpenChangeComplete}>
	{#if mode === 'create'}
		<Sheet.Trigger class={buttonVariants()}>
			<Plus class="size-4" />
			{t('common_panel_container')}
		</Sheet.Trigger>
	{:else if entry}
		<RowAction label={t('editor_edit', { name: entry.name })} icon={Pencil} {disabled}>
			{#snippet trigger(props)}
				<Sheet.Trigger {...props}>
					<Pencil class="size-4" />
				</Sheet.Trigger>
			{/snippet}
		</RowAction>
	{/if}
	<!-- A drawer from the right, full width on a phone. The form scrolls between the header and its pinned Save footer. -->
	<Sheet.Content side="right" class="data-[side=right]:w-full data-[side=right]:sm:max-w-2xl" onscrollcapture={foldReadinessOnScroll}>
		{#snippet after()}<DrawerResize type="container" />{/snippet}
		<Sheet.Header class="pr-12 pb-0">
			<Sheet.Title class="break-all">{mode === 'create' ? t('common_panel_container') : t('editor_edit', { name: entry?.name ?? '' })}</Sheet.Title>
			<Sheet.Description>{t('editor_container_help')}</Sheet.Description>
		</Sheet.Header>
		<form
			bind:this={setsForm}
			method="POST"
			action={setsAction}
			class="hidden"
			use:enhance={() => {
				return async ({ result }) => {
					open = settleImageAuxLoad(result, open, takeSets);
				};
			}}
		></form>
		<form
			bind:this={filesForm}
			method="POST"
			action={filesAction}
			class="hidden"
			use:enhance={() => {
				return async ({ result }) => {
					open = settleImageAuxLoad(result, open, takeFiles);
				};
			}}
		></form>
		{#if mode === 'edit' && entry}
			<!-- The entry checks (no host): what this entry still needs before a deploy (api-v1 v1.29). -->
			<div bind:this={readinessBand} class="max-h-[35dvh] shrink-0 overflow-y-auto border-b px-4 pb-3">
				<!-- A link's key comes first, so the checks loading above it cannot push it out of view. -->
				{#if privateKey}<PrivateKeys entry={entry.name} collapsed={readinessCollapsed} linkedKey={privateKey} />{/if}
				<ReadinessList entry={entry.name} collapsed={readinessCollapsed} privateKeysId="private-keys-{entry.name}" refreshKey={routesSaved} onChecked={() => (checksRead = true)} />
				{#if !privateKey}<PrivateKeys entry={entry.name} collapsed={readinessCollapsed} />{/if}
				<EntryRoutes {entry} collapsed={readinessCollapsed} onSaved={() => (routesSaved += 1)} />
			</div>
		{/if}
		<CatalogImageForm {mode} {entry} {hosts} {hostsIncomplete} {projectSlug} {saveAction} {sets} {setsMessage} {setsStatus} {retrySets} {files} {filesMessage} {filesStatus} {retryFiles} {tagsAction} {digestAction} {editor} linkedKey={checksRead ? inlineKey : null} onSettled={settle}>
			{#snippet cancel()}
				<Sheet.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('common_cancel')}</Sheet.Close>
			{/snippet}
		</CatalogImageForm>
	</Sheet.Content>
</Sheet.Root>
