<script lang="ts">
	import { enhance } from '$lib/forms';
	import type { Snippet } from 'svelte';
	import { confirmSubmitDisabled } from '$lib/confirm';
	import { t } from '$lib/i18n';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';

	type TypeToConfirm = {
		name: string;
		expected: string;
		label: string;
	};

	let {
		id,
		action,
		confirmLabel,
		destructive = true,
		hidden = [],
		typeToConfirm = null,
		typed = $bindable(''),
		onSettled,
		onSubmitting,
		pendingLabel = null,
		cancel
	}: {
		id: string;
		action: string;
		confirmLabel: string;
		/** The confirm button's style: destructive (default) or the neutral default variant. */
		destructive?: boolean;
		hidden?: Array<{ name: string; value: string }>;
		/** Visible text the user must type. Nothing hidden carries `expected`. */
		typeToConfirm?: TypeToConfirm | null;
		typed?: string;
		/** `form` is what was submitted, read before the reload changes the props. */
		onSettled?: (resultType: string, form: FormData) => void | Promise<void>;
		/** True while the post runs, then false (also when it fails), for a progress note outside the dialog. */
		onSubmitting?: (active: boolean) => void;
		/** The confirm button's text while the post runs (it is disabled then, so a second tap sends nothing). */
		pendingLabel?: string | null;
		cancel?: Snippet;
	} = $props();

	let submitting = $state(false);
	const disabled = $derived(submitting || confirmSubmitDisabled(typed, typeToConfirm?.expected ?? null));
</script>

<form
	method="POST"
	{action}
	{id}
	use:enhance={({ formData }) => {
		submitting = true;
		onSubmitting?.(true);
		return async ({ result, update }) => {
			try {
				await update();
				await onSettled?.(result.type, formData);
			} finally {
				submitting = false;
				onSubmitting?.(false);
			}
		};
	}}
>
	{#each hidden as field, index (index)}
		<Input type="hidden" name={field.name} value={field.value} />
	{/each}
	{#if typeToConfirm}
		<Label class="mb-3 grid gap-1.5">
			{typeToConfirm.label}
			<Input name={typeToConfirm.name} autocomplete="off" bind:value={typed} />
		</Label>
	{/if}
	<div class="flex flex-wrap items-center gap-2">
		<Button type="submit" variant={destructive ? 'destructive' : 'default'} {disabled} aria-busy={submitting ? 'true' : undefined}>{submitting && pendingLabel ? pendingLabel : confirmLabel}</Button>
		{#if cancel}
			{@render cancel()}
		{:else}
			<Button type="button">{t('common_cancel')}</Button>
		{/if}
	</div>
</form>
