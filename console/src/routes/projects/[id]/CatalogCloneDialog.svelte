<script lang="ts">
	import { untrack } from 'svelte';
	import { enhance } from '$lib/forms';
	import type { CatalogEntry } from '$lib/api-types';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { restoreFocusTo } from '$lib/dialog-focus';
	import { CLONE_FAILED, cloneNameMessage, cloneOutcome, clonePortWarnings, cloneVolumes, defaultCloneName } from '$lib/catalog-clone';

	/**
	 * Clone an entry (api-v1 v1.66): copies its definition, env and private secrets into a new entry in this project.
	 * Volumes are renamed so the clone starts empty; routes, permissions and health checks are not copied. On success
	 * the row opens the new entry's Edit dialog, so ports and the rest can change before the first deploy.
	 */
	let {
		entry,
		taken,
		action,
		returnFocusId = null,
		onClosed
	}: {
		entry: CatalogEntry;
		/** The names already in the catalog, for the default name and the check. */
		taken: string[];
		/** `?/catalogClone`. */
		action: string;
		returnFocusId?: string | null;
		/** Runs once the dialog has finished closing, with the new entry's name after a clone; the row then unmounts it. */
		onClosed: (cloned: string | null) => void;
	} = $props();

	let open = $state(true);
	let name = $state(untrack(() => defaultCloneName(entry.name, taken)));
	let busy = $state(false);
	let message = $state<string | null>(null);
	let cloned: string | null = null;

	const trimmed = $derived(name.trim());
	const nameProblem = $derived(trimmed === '' ? null : cloneNameMessage(entry, trimmed, taken));
	const volumes = $derived(cloneVolumes(entry, trimmed === '' ? 'name' : trimmed));
	const portWarnings = $derived(clonePortWarnings(entry));
	const noticeId = `clone-error-${untrack(() => entry.id)}`;

	function onOpenChangeComplete(isOpen: boolean) {
		if (!isOpen) onClosed(cloned);
	}

	function onCloseAutoFocus(event: Event) {
		// After a clone the new entry's Edit dialog takes focus instead.
		if (cloned == null && returnFocusId) restoreFocusTo(returnFocusId)(event);
	}
</script>

<Dialog.Root bind:open {onOpenChangeComplete}>
	<Dialog.Content class="sm:max-w-lg" {onCloseAutoFocus}>
		<Dialog.Header class="pr-8">
			<Dialog.Title>Clone {entry.name}</Dialog.Title>
			<Dialog.Description>Makes a new entry in this project with the same definition. Nothing is deployed.</Dialog.Description>
		</Dialog.Header>
		<form
			method="POST"
			{action}
			class="grid min-w-0 gap-3"
			use:enhance={({ cancel }) => {
				if (nameProblem != null || trimmed === '') {
					cancel();
					return;
				}
				busy = true;
				message = null;
				return async ({ result, update }) => {
					busy = false;
					if (result.type === 'success' || result.type === 'failure') {
						const outcome = cloneOutcome(result.data);
						if (outcome.result) {
							cloned = outcome.result.name;
							await update({ reset: false });
							open = false;
							return;
						}
						message = outcome.message;
						return;
					}
					if (result.type === 'redirect' || result.type === 'error') {
						message = CLONE_FAILED;
						await update();
					}
				};
			}}
		>
			{#if message}
				<div id={noticeId} class="max-w-full min-w-0 break-words" data-clone-error><Notice tone="error">{message}</Notice></div>
			{/if}
			<Input type="hidden" name="source" value={entry.name} />
			<Label class="grid gap-1.5">
				<span>Name of the new entry</span>
				<Input
					type="text"
					name="name"
					maxlength={48}
					autocomplete="off"
					spellcheck={false}
					bind:value={name}
					aria-invalid={nameProblem != null}
					aria-describedby={nameProblem != null ? 'clone-name-problem' : undefined}
				/>
			</Label>
			{#if nameProblem}
				<p id="clone-name-problem" class="text-destructive text-sm break-words" data-name-problem>{nameProblem}</p>
			{/if}
			<ul class="text-muted-foreground grid min-w-0 gap-1 text-sm break-words" data-clone-notes>
				<li>Copied: the image or command, settings, env and secrets.</li>
				{#if volumes.length > 0}
					<li>
						Volumes start empty:
						{#each volumes as volume, index (volume.from)}<span class="font-mono">{volume.from} → {volume.to}</span
							>{index < volumes.length - 1 ? ', ' : ''}{/each}.
					</li>
				{/if}
				<li>Not copied: routes, permissions and health checks.</li>
			</ul>
			{#each portWarnings as warning (warning)}
				<Notice tone="info">{warning}</Notice>
			{/each}
			<div class="flex flex-wrap items-center gap-2">
				<Button type="submit" disabled={busy || nameProblem != null || trimmed === ''}>{busy ? 'Cloning…' : 'Clone'}</Button>
				<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>Cancel</Dialog.Close>
			</div>
		</form>
	</Dialog.Content>
</Dialog.Root>
