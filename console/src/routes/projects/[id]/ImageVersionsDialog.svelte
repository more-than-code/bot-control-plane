<script lang="ts">
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { untrack } from 'svelte';
	import { postAction } from '$lib/forms';
	import { t, textLang, textParts } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { restoreFocusTo } from '$lib/dialog-focus';
	import {
		confirmCode,
		deleteBlocked,
		deleteMessage,
		readImageVersions,
		shortDigest,
		splitStale,
		versionStatus,
		type ImageVersion,
		type VersionsState
	} from '$lib/image-versions';
	import { toastVersionDeleted } from '$lib/success-toast';

	/**
	 * Image versions of a ghcr.io entry (api-v1 v1.45): every package version with its tags, age and holders. Stale
	 * versions (unused and not updated for 14 days) are collapsed. An org owner or admin with a GitHub login that may
	 * delete can delete one unheld version, after typing the first 12 characters of its digest.
	 */
	let {
		image,
		entry,
		projectId,
		readAction,
		deleteAction,
		returnFocusId = null,
		onClosed
	}: {
		/** The ghcr.io repository, without a tag or digest. */
		image: string;
		entry: string;
		projectId: string;
		/** `?/catalogImageVersions`. */
		readAction: string;
		/** `?/catalogImageVersionDelete`. */
		deleteAction: string;
		returnFocusId?: string | null;
		/** Runs once the dialog has finished closing; the row then unmounts it. */
		onClosed: () => void;
	} = $props();

	let open = $state(true);
	let view = $state<VersionsState>({ state: 'loading' });
	let showStale = $state(false);
	let controller: AbortController | null = null;

	function load() {
		controller?.abort();
		const current = new AbortController();
		controller = current;
		view = { state: 'loading' };
		const deps = { post: postAction, action: readAction, origin: location.origin };
		void readImageVersions(deps, image, current.signal).then((read) => {
			if (current.signal.aborted) return;
			if (read.kind === 'redirect') void goto(read.path);
			else view = read.state;
		});
	}

	$effect(() => {
		untrack(load);
		return () => controller?.abort();
	});

	const groups = $derived(view.state === 'ready' ? splitStale(view.list.items) : { current: [], stale: [] });
	const failure = $derived.by(() => {
		const data = page.form as { imageVersionDelete?: { message?: string | null } } | null;
		return data?.imageVersionDelete?.message ?? null;
	});
	const noticeId = 'image-versions-error';

	function onOpenChangeComplete(isOpen: boolean) {
		if (!isOpen) onClosed();
	}

	function onCloseAutoFocus(event: Event) {
		if (returnFocusId) restoreFocusTo(returnFocusId)(event);
	}

	function deleted(version: ImageVersion) {
		toastVersionDeleted(shortDigest(version.digest), version.tags.length);
		load();
	}
</script>

{#snippet versionRow(version: ImageVersion)}
	{@const blocked = view.state === 'ready' ? deleteBlocked(view.list, version, projectId) : null}
	<li class="flex flex-wrap items-start justify-between gap-2 border-b py-2 last:border-b-0" data-version={version.version_id}>
		<div class="grid min-w-0 flex-1 gap-1">
			<p class="flex min-w-0 flex-wrap items-center gap-1 text-sm">
				{#each version.tags as tag (tag)}
					<Badge variant="secondary" class="font-mono">{tag}</Badge>
				{:else}
					<span class="text-muted-foreground">{t('version_no_tags')}</span>
				{/each}
				{#if version.release}
					<Badge variant="outline">{t('version_release')}</Badge>
				{/if}
			</p>
			<p class="text-muted-foreground min-w-0 text-xs break-all">
				<span class="font-mono" title={version.digest}>{shortDigest(version.digest)}</span>
				· {#each textParts('version_updated') as part, index (index)}{#if part.name}<LocalTime iso={version.updated_at} />{:else}{part.text}{/if}{/each}
			</p>
			<p class="min-w-0 text-xs break-words" data-status>{versionStatus(version, projectId)}</p>
		</div>
		{#if blocked == null}
			<ConfirmAction
				id="delete-version-{version.version_id}"
				action={deleteAction}
				label={t('catalog_delete')}
				confirmLabel={t('version_delete')}
				icon={Trash2}
				destructive
				rowLabel={t('version_delete_name', { digest: shortDigest(version.digest) })}
				message={deleteMessage(version)}
				messageClass="wrap-anywhere"
				hidden={[
					{ name: 'image', value: image },
					{ name: 'version_id', value: String(version.version_id) },
					{ name: 'digest', value: version.digest }
				]}
				typeToConfirm={{ name: 'confirm', expected: confirmCode(version.digest), label: t('version_type', { code: confirmCode(version.digest) }) }}
				closeOnFailure
				failureFocusId={noticeId}
				onSuccess={() => deleted(version)}
			/>
		{/if}
	</li>
{/snippet}

<Dialog.Root bind:open {onOpenChangeComplete}>
	<Dialog.Content class="flex max-h-[calc(100dvh-2rem)] flex-col overflow-y-auto sm:max-w-2xl" {onCloseAutoFocus}>
		<Dialog.Header class="pr-8">
			<Dialog.Title>{t('version_title', { name: entry })}</Dialog.Title>
			<Dialog.Description class="max-w-full min-w-0 break-all">{image}</Dialog.Description>
		</Dialog.Header>
		<div class="grid min-w-0 gap-3">
			{#if failure}
				<div id={noticeId} tabindex="-1" class="max-w-full min-w-0 break-words">
					<Notice tone="error"><MessageText text={failure} /></Notice>
				</div>
			{/if}
			{#if view.state === 'loading'}
				<p class="text-muted-foreground text-sm">{t('snippet_loading')}</p>
			{:else if view.state === 'failed'}
				<div class="max-w-full min-w-0 break-words">
					<Notice tone="error"><MessageText text={view.message} /></Notice>
				</div>
			{:else}
				{#if view.list.can_delete_reason}
					<p class="text-muted-foreground text-sm break-words" data-delete-reason lang={textLang(view.list.can_delete_reason)}>{view.list.can_delete_reason}</p>
				{/if}
				{#if view.list.items.length === 0}
					<p class="text-muted-foreground text-sm">{t('version_none')}</p>
				{/if}
				<ul class="min-w-0" aria-label={t('version_current')}>
					{#each groups.current as version (version.version_id)}
						{@render versionRow(version)}
					{/each}
				</ul>
				{#if groups.stale.length > 0}
					<Button type="button" variant="outline" size="sm" aria-expanded={showStale} onclick={() => (showStale = !showStale)}>
						{t(showStale ? 'version_hide' : 'version_show', { count: groups.stale.length })}
					</Button>
					{#if showStale}
						<ul class="min-w-0" aria-label={t('version_stale_list')}>
							{#each groups.stale as version (version.version_id)}
								{@render versionRow(version)}
							{/each}
						</ul>
					{/if}
				{/if}
				{#if view.list.truncated}
					<p class="text-muted-foreground text-xs">{t('version_cut')}</p>
				{/if}
			{/if}
		</div>
		<div>
			<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('run_close')}</Dialog.Close>
		</div>
	</Dialog.Content>
</Dialog.Root>
