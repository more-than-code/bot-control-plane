<script lang="ts">
	import type { SubmitFunction } from '@sveltejs/kit';
	import type { Snippet } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Select from '@more-than-code/product-kit-web/select';
	import MessageText from '$lib/components/MessageText.svelte';
	import { enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { MOVE_MODES, type MoveMode } from '$lib/move-request';

	/** Chooses where a database moves and how, and opens the page where the move is confirmed. */
	let {
		name,
		others,
		action,
		message = null,
		onSettled,
		cancel
	}: {
		name: string;
		/** The project's other databases. */
		others: string[];
		action: string;
		message?: string | null;
		onSettled: (result: string) => void;
		cancel: Snippet;
	} = $props();

	const uid = $props.id();
	const MODE = { rehearsal: 'move_mode_rehearsal', final: 'move_mode_final' } as const;
	let to = $state('');
	let mode = $state<MoveMode>('rehearsal');
	let sending = $state(false);

	const submit: SubmitFunction = ({ cancel: stop }) => {
		if (sending || to === '') return stop();
		sending = true;
		return async ({ result, update }) => {
			sending = false;
			await update({ reset: false });
			onSettled(result.type);
		};
	};
</script>

<form method="POST" {action} class="grid gap-4" use:enhance={submit}>
	<Input type="hidden" name="from" value={name} />
	{#if message}
		<Notice tone="error"><MessageText text={message} /></Notice>
	{/if}
	<div class="grid gap-1.5">
		<Label for="{uid}-to">{t('move_to')}</Label>
		<Select.Root type="single" name="name" bind:value={to}>
			<Select.Trigger id="{uid}-to" class="w-full min-w-0" aria-describedby="{uid}-to-help"><Select.Value>{to || t('route_choose')}</Select.Value></Select.Trigger>
			<Select.Content>
				{#each others as other (other)}<Select.Item value={other} label={other}>{other}</Select.Item>{/each}
			</Select.Content>
		</Select.Root>
		<p id="{uid}-to-help" class="text-muted-foreground text-sm">{t('move_to_help')}</p>
	</div>
	<div class="grid gap-1.5">
		<Label for="{uid}-mode">{t('move_mode')}</Label>
		<Select.Root type="single" name="mode" bind:value={mode}>
			<Select.Trigger id="{uid}-mode" class="w-full min-w-0" aria-describedby="{uid}-mode-help"><Select.Value>{t(MODE[mode])}</Select.Value></Select.Trigger>
			<Select.Content>
				{#each MOVE_MODES as item (item)}<Select.Item value={item} label={t(MODE[item])}>{t(MODE[item])}</Select.Item>{/each}
			</Select.Content>
		</Select.Root>
		<p id="{uid}-mode-help" class="text-muted-foreground text-sm">{t('move_mode_help')}</p>
	</div>
	<div class="flex flex-wrap gap-2">
		<Button type="submit" disabled={sending || to === ''}>{t('move_continue')}</Button>
		{@render cancel()}
	</div>
</form>
