<script lang="ts">
	import { enhance } from '$lib/forms';
	import { confirmSubmitDisabled } from '$lib/confirm';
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
		hidden = [],
		typeToConfirm = null,
		typed = $bindable(''),
		form = $bindable(null),
		submitting = $bindable(false),
		guard = null,
		onSettled,
		onSubmitting
	}: {
		id: string;
		action: string;
		hidden?: Array<{ name: string; value: string }>;
		/** Visible text the user must type. Nothing hidden carries `expected`. */
		typeToConfirm?: TypeToConfirm | null;
		typed?: string;
		/** The form element: the dialog's confirm button submits it with `requestSubmit()`. */
		form?: HTMLFormElement | null;
		/** True while the post runs: the dialog's confirm button is disabled, its Cancel is not. */
		submitting?: boolean;
		/** Runs before the post, from the tap: false posts nothing. */
		guard?: (() => Promise<boolean>) | null;
		/** `form` is what was submitted, read before the reload changes the props. */
		onSettled?: (resultType: string, form: FormData) => void | Promise<void>;
		/** True while the post runs, then false (also when it fails), for a progress note outside the dialog. */
		onSubmitting?: (active: boolean) => void;
	} = $props();
</script>

<!-- No button of its own: Enter in the typed field also submits, so the confirm button's rule is checked here too.
     With nothing to type it takes no room in the dialog. -->
<form
	method="POST"
	{action}
	{id}
	class={typeToConfirm ? undefined : 'hidden'}
	bind:this={form}
	use:enhance={async ({ formData, cancel }) => {
		if (submitting || confirmSubmitDisabled(typed, typeToConfirm?.expected ?? null)) return cancel();
		if (guard && !(await guard())) return cancel();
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
		<Label class="grid gap-1.5">
			{typeToConfirm.label}
			<Input name={typeToConfirm.name} autocomplete="off" bind:value={typed} />
		</Label>
	{/if}
</form>
