<script lang="ts">
	import SquareTerminal from '@lucide/svelte/icons/square-terminal';
	import { tick } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Select from '@more-than-code/product-kit-web/select';
	import { page } from '$app/state';
	import { failureMessage, isSignedOut } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { signinLocation } from '$lib/safe-next';
	import type { RelayState, SshAccess } from '$lib/ssh-access';
	import { requestTerminal, terminalLengths } from '$lib/terminal-key';

	/** The way to a terminal that the person types in (api-v1 v1.155): on to the approval page with this tab's key kept. */
	let { hostId, terminal, relay }: { hostId: string; terminal: NonNullable<SshAccess['terminal']>; relay: RelayState } = $props();

	const uid = $props.id();
	const asleep = $derived(relay.state === 'asleep');
	const lengths = $derived(terminalLengths(terminal.minutes));
	let picked = $state<number | null>(null);
	const minutes = $derived(picked ?? terminal.minutes);
	let sending = $state(false);
	let message = $state('');

	async function open() {
		if (sending) return;
		sending = true;
		message = '';
		try {
			const link = await requestTerminal(fetch, hostId, minutes);
			if (link) return location.assign(link);
			message = t('ssh_bad_link');
		} catch (err) {
			if (isSignedOut(err)) return location.assign(signinLocation(page.url));
			message = failureMessage(err);
		}
		sending = false;
		await tick();
		document.getElementById(`${uid}-result`)?.focus();
	}
</script>

<section class="grid min-w-0 gap-3" aria-labelledby="{uid}-title">
	<h3 id="{uid}-title" class="mt-2 font-semibold">{t('term_kind')}</h3>
	<p class="text-muted-foreground max-w-prose text-sm">{t('term_tab_about')}</p>
	{#if asleep}
		<Notice tone="warning">
			{t('ssh_asleep')}
			{#if relay.url}<a class="underline underline-offset-3" href={relay.url} target="_blank" rel="noreferrer">{t('ssh_asleep_link')}</a>{/if}
		</Notice>
	{:else if terminal.blocked}
		<Notice tone="error"><MessageText text={terminal.blocked} /></Notice>
	{/if}
	<div id="{uid}-result" tabindex="-1" class="rounded-md outline-none empty:hidden" role="status">{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}</div>
	<div class="flex flex-wrap items-center gap-2">
		<Label for="{uid}-length">{t('ssh_length')}</Label>
		<Select.Root type="single" bind:value={() => String(minutes), (next) => (picked = Number(next))}>
			<Select.Trigger id="{uid}-length" class="w-36"><Select.Value>{t('ssh_minutes', { minutes })}</Select.Value></Select.Trigger>
			<Select.Content>
				{#each lengths as length (length)}<Select.Item value={String(length)} label={t('ssh_minutes', { minutes: length })} />{/each}
			</Select.Content>
		</Select.Root>
		<Button type="button" disabled={sending || asleep || terminal.blocked !== ''} onclick={open}><SquareTerminal class="size-4" />{t('term_open')}</Button>
	</div>
</section>
