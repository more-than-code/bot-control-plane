<script lang="ts">
	import type { SubmitFunction } from '@sveltejs/kit';
	import { onMount, type Snippet } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { PasskeyStep } from '$lib/passkey-step.svelte';

	/** A dialog's one button that removes something, after the passkey check the API asks for. */
	let {
		action,
		label,
		needs,
		name = null,
		message,
		stepUp,
		onSettled,
		cancel
	}: {
		action: string;
		label: string;
		/** Said to someone without a passkey. */
		needs: string;
		/** Sent as `name`: which one to remove. */
		name?: string | null;
		message: string | null;
		/** The API asked for the check on the last try. */
		stepUp: boolean;
		onSettled: (result: string) => void;
		cancel: Snippet;
	} = $props();

	const step = new PasskeyStep();
	let sending = $state(false);
	const busy = $derived(sending || step.waiting);
	onMount(() => void step.start());
	$effect(() => {
		if (stepUp) step.again();
	});

	const submit: SubmitFunction = async ({ cancel: stop }) => {
		if (busy || !(await step.pass())) return stop();
		sending = true;
		return async ({ result, update }) => {
			sending = false;
			await update();
			onSettled(result.type);
		};
	};
</script>

<form method="POST" {action} class="grid gap-4" use:enhance={submit}>
	{#if name != null}<Input type="hidden" name="name" value={name} />{/if}
	{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
	<PasskeyNote {step} {busy} asks={t('bstore_asks_passkey')} {needs} />
	<div class="flex flex-wrap items-center gap-2">
		<Button type="submit" variant="destructive" disabled={busy || !step.ready}>{label}</Button>
		{@render cancel()}
	</div>
</form>
