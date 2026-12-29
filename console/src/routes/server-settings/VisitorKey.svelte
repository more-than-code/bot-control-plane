<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { SecretOnce } from '@more-than-code/product-kit-web/secret-once';
	import { failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import { formatDay } from '$lib/format';
	import { t } from '$lib/i18n';
	import { preparePrompt, type CredentialJson } from '$lib/passkey';
	import { confirmStep } from '$lib/passkey-gate';
	import { timeZoneSource } from '$lib/time-zone';
	import { loadKey, makeKey, removeKey } from '$lib/visitor-questions';

	/**
	 * The demo server's key (docs/spec-visitor-key-on-server-settings.md): with it the demo server hands over ended chats
	 * and takes the daily limit. `on` says whether there is one; `onchanged` tells the list after a step.
	 */
	let { on, onchanged, onlost }: { on: boolean; onchanged: (on: boolean) => void; onlost: (err: unknown) => boolean } = $props();

	const zone = timeZoneSource();
	let row = $state<HTMLElement>();
	let since = $state<string | null>(null);
	let error = $state('');
	let busy = $state(false);
	/** The new key, here only until the owner has copied it or leaves the page. */
	let newKey = $state('');

	async function readSince() {
		try {
			since = (await loadKey(fetch)).madeAt;
		} catch (err) {
			if (!onlost(err)) error = failureMessage(err);
		}
	}

	onMount(() => {
		if (on) void readSince();
		// The list comes after a passkey, so the browser's own jump to a link's section was too early.
		if (page.url.hash === '#visitor-key') row?.scrollIntoView();
	});

	/** Runs a step with the answer to its own passkey prompt; closing the prompt changes nothing. */
	async function step(action: 'make_visitor_key' | 'remove_visitor_key', title: string, message: string, confirmLabel: string, run: (credential: CredentialJson) => Promise<void>) {
		if (busy) return;
		busy = true;
		error = '';
		try {
			const credential = await confirmStep({ title, message: `${message} ${t('pkgate_message_once')}`, confirmLabel, destructive: action === 'remove_visitor_key', prepare: () => preparePrompt(action) });
			if (credential) await run(credential);
		} catch (err) {
			if (!onlost(err)) error = failureMessage(err);
		} finally {
			busy = false;
		}
	}

	const make = () =>
		step('make_visitor_key', t(on ? 'visitq_new_key_title' : 'visitq_make_key_title'), t(on ? 'visitq_new_key_message' : 'visitq_make_key_message'), t('passkey_confirm'), async (credential) => {
			newKey = await makeKey(credential);
			onchanged(true);
			await readSince();
		});
	const remove = () =>
		step('remove_visitor_key', t('visitq_remove_key_title'), t('visitq_remove_key_message'), t('visitq_remove_key'), async (credential) => {
			await removeKey(credential);
			newKey = '';
			since = null;
			onchanged(false);
		});
</script>

<li bind:this={row} id="visitor-key" class="grid scroll-mt-20 gap-3 py-3">
	<div class="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
		<div class="grid min-w-0 max-w-prose flex-1 basis-72 gap-1 text-sm">
			<h3 class="flex flex-wrap items-center gap-2 font-medium">{t('visitq_key_name')} <Badge variant="outline" tone={on ? 'success' : 'neutral'}>{t(on ? 'common_on' : 'common_off')}</Badge></h3>
			<p class="text-muted-foreground">{t('visitq_key_about')}</p>
			{#if !on}<p>{t('visitq_key_off')}</p>{:else if since}<p>{t('visitq_since', { date: formatDay(since, zone?.current) })}</p>{/if}
		</div>
		<div class="flex flex-wrap gap-2">
			<Button type="button" variant="outline" class="max-sm:min-h-11" disabled={busy} onclick={make}>{t(on ? 'visitq_new_key' : 'visitq_make_key')}</Button>
			{#if on}<Button type="button" variant="outline" class="max-sm:min-h-11" disabled={busy} onclick={remove}>{t('visitq_remove_key')}</Button>{/if}
		</div>
	</div>
	{#if error}<Notice tone="error"><MessageText text={error} /></Notice>{/if}
	{#if newKey}<SecretOnce id="visitor-key-value" label={t('visitq_key')} value={newKey} note={t('visitq_key_note')} ondismiss={() => (newKey = '')} />{/if}
</li>
