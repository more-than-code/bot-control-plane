<script lang="ts">
	import Rocket from '@lucide/svelte/icons/rocket';
	import { browser } from '$app/environment';
	import { untrack } from 'svelte';
	import { focusFallbackAfterClose } from '$lib/dialog-open';
	import { buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Sheet from '@more-than-code/product-kit-web/sheet';
	import DrawerResize from '$lib/components/DrawerResize.svelte';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import type { Host, ImageEntry } from '$lib/api-types';
	import { t } from '$lib/i18n';
	import { flightFocusReturn } from '$lib/catalog-flight';
	import type { ImageDeployState } from '$lib/project-action';
	import CatalogDeployForm from './CatalogDeployForm.svelte';

	let {
		entry,
		hosts,
		deployAction,
		rollbackAction,
		removeAction,
		confirmAction,
		historyAction,
		logAction,
		logRequest = null,
		onClosed,
		result = null,
		disabled = false,
		onRowBusy,
		projectId = null,
		projectSlug = null,
		openRequest = 0,
		onOpenEntry,
		fallbackFocusId = null
	}: {
		entry: ImageEntry;
		hosts: Host[];
		deployAction: string;
		rollbackAction: string;
		removeAction: string;
		confirmAction: string;
		historyAction: string;
		/** The Deploy log view's action (api-v1 v1.67). */
		logAction: string;
		/** Open on this deploy's log (a `catalog.deploy` link); a new `n` asks again. */
		logRequest?: { hostId: string; deployId: string; n: number } | null;
		/** The drawer closed. */
		onClosed?: () => void;
		result?: ImageDeployState | null;
		disabled?: boolean;
		onRowBusy?: (busy: boolean) => void;
		/** For the "View logs" link. */
		projectId?: string | null;
		/** For the shared-network block reasons. */
		projectSlug?: string | null;
		/** A new value (a counter) opens it: the row's "⋯" menu asks for it (below `sm`, where its icon is hidden). */
		openRequest?: number;
		/** Where focus goes when it closes and its own trigger is hidden (the menu button). */
		fallbackFocusId?: string | null;
		/** Opens the entry's Edit drawer; this drawer closes first. */
		onOpenEntry?: () => void;
	} = $props();

	let open = $state(untrack(() => result != null));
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
		if (openBefore && !now) {
			focusFallbackAfterClose(untrack(() => fallbackFocusId));
			untrack(() => onClosed?.());
		}
		openBefore = now;
	});
	let seen = $state<string | null>(untrack(() => result?.resultId ?? null));
	let flight = $state(false);
	let contentEl = $state<HTMLDivElement | null>(null);

	function onBusy(busy: boolean) {
		flight = busy;
		onRowBusy?.(busy);
	}

	// While a flight runs, a focus move onto the page is pulled back. The submit stays focusable.
	$effect(() => {
		const current = contentEl;
		if (!browser || !flight || current == null) return;
		const node: HTMLDivElement = current;
		function onFocusOut(event: FocusEvent) {
			const next = event.relatedTarget;
			if (next instanceof Node && node.contains(next)) return;
			flightFocusReturn(node);
		}
		node.addEventListener('focusout', onFocusOut);
		return () => node.removeEventListener('focusout', onFocusOut);
	});

	$effect(() => {
		const id = result?.resultId ?? null;
		if (id != null && id !== untrack(() => seen)) open = true;
		seen = id;
	});
</script>

<Sheet.Root bind:open>
	<RowAction label={t('deploy_title', { name: entry.name })} tip={t('deploy_tip')} icon={Rocket} {disabled}>
		{#snippet trigger(props)}
			<Sheet.Trigger {...props}>
				<Rocket class="size-4" />
			</Sheet.Trigger>
		{/snippet}
	</RowAction>
	<!-- A drawer from the right, full width on a phone. The log grows into the free height; Deploy and Cancel stay pinned at the bottom. -->
	<Sheet.Content
		bind:ref={contentEl}
		side="right"
		tabindex={flight ? -1 : undefined}
		class="data-[side=right]:w-full data-[side=right]:sm:max-w-2xl"
		showCloseButton={!flight}
		escapeKeydownBehavior={flight ? 'ignore' : 'close'}
		interactOutsideBehavior={flight ? 'ignore' : 'close'}
	>
		{#snippet after()}<DrawerResize type="deploy" />{/snippet}
		<Sheet.Header class="pr-12 pb-0">
			<Sheet.Title class="break-all">{t(entry.spec.kind === 'job' ? 'deploy_title_job' : 'deploy_title', { name: entry.name })}</Sheet.Title>
			<Sheet.Description>{t('deploy_choose_host')}</Sheet.Description>
		</Sheet.Header>
		<CatalogDeployForm
			{entry}
			{hosts}
			{deployAction}
			{rollbackAction}
			{removeAction}
			{confirmAction}
			{historyAction}
			{logAction}
			{logRequest}
			{result}
			active={open}
			{onBusy}
			{projectId}
			{projectSlug}
			onViewLogs={() => (open = false)}
			onOpenEntry={onOpenEntry
				? () => {
						open = false;
						onOpenEntry();
					}
				: undefined}
		>
			{#snippet cancel()}
				<Sheet.Close type="button" class={buttonVariants({ variant: 'outline' })} disabled={flight}>{t('common_cancel')}</Sheet.Close>
			{/snippet}
		</CatalogDeployForm>
	</Sheet.Content>
</Sheet.Root>
