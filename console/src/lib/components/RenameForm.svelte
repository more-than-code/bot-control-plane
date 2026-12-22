<script lang="ts">
	import { enhance } from '$lib/forms';
	import type { Snippet } from 'svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { formDialogOutcome, type DialogOutcome } from '$lib/dialog-open';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';

	let {
		action,
		serviceId,
		value = $bindable(''),
		message = null,
		onSettled,
		cancel
	}: {
		action: string;
		serviceId: string;
		value?: string;
		message?: string | null;
		onSettled?: (outcome: DialogOutcome) => void | Promise<void>;
		cancel?: Snippet;
	} = $props();
</script>

<form
	method="POST"
	{action}
	class="grid gap-3"
	use:enhance={() => {
		return async ({ result, update }) => {
			await update();
			await onSettled?.(formDialogOutcome(result.type));
		};
	}}
>
	{#if message}
		<Notice tone="error"><MessageText text={message} /></Notice>
	{/if}
	<Input type="hidden" name="service_id" value={serviceId} />
	<Label class="grid gap-1.5">
		<span class="sr-only">{t('common_display_name')}</span>
		<Input type="text" name="display_name" maxlength={64} autocomplete="off" bind:value />
	</Label>
	<div class="flex flex-wrap items-center gap-2">
		<Button type="submit">{t('common_save')}</Button>
		<Button type="submit" name="clear" value="1" variant="outline">{t('common_clear')}</Button>
		{#if cancel}
			{@render cancel()}
		{:else}
			<Button type="button">{t('common_cancel')}</Button>
		{/if}
	</div>
</form>
