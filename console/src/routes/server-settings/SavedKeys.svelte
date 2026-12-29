<script lang="ts">
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { t, type TextKey } from '$lib/i18n';
	import { actionChoice, clearKeys, KEY_GROUP_IDS, keysRefusal, keyState, keyText, prepareSettings, type KeyGroupId, type KeyState, type ServerSettings } from '$lib/owner-settings';
	import { PasskeyPrompt } from '$lib/passkey-step.svelte';

	/** The keys the owner can save here (api-v1 v1.118): where each one is now, and what can be done. */
	let { list, oncleared, onlost }: { list: ServerSettings; oncleared: (list: ServerSettings, group: KeyGroupId) => void; onlost: (err: unknown) => boolean } = $props();

	const STATES: Record<KeyState, { badge: TextKey; tone: 'success' | 'neutral' | 'warning'; help: TextKey }> = {
		host: { badge: 'srvkeys_state_host', tone: 'success', help: 'srvkeys_on_host_help' },
		host_unused: { badge: 'srvkeys_state_host', tone: 'success', help: 'srvkeys_host_unused_help' },
		set: { badge: 'srvkeys_state_set', tone: 'success', help: 'srvkeys_set_help' },
		saved: { badge: 'srvkeys_state_saved', tone: 'warning', help: 'srvkeys_saved_help' },
		cleared: { badge: 'srvkeys_state_cleared', tone: 'warning', help: 'srvkeys_cleared_help' },
		unreadable: { badge: 'srvkeys_state_unused', tone: 'warning', help: 'srvkeys_unreadable_help' },
		invalid: { badge: 'srvkeys_state_unused', tone: 'warning', help: 'srvkeys_invalid_help' },
		none: { badge: 'srvset_not_set', tone: 'neutral', help: 'srvkeys_none_help' }
	};
	const rows = $derived(
		KEY_GROUP_IDS.flatMap((id) => {
			const state = keyState(list, id);
			if (!state) return [];
			const onHost = state === 'host' || state === 'host_unused';
			const choice = id === 'assistant-actions' && state !== 'unreadable' && state !== 'invalid' ? t(`srvkeys_actions_${actionChoice(list)}`) : null;
			const help = state !== 'invalid' ? STATES[state].help : id === 'robot-check' ? 'srvkeys_invalid_robot_help' : id === 'support-agent' ? 'srvkeys_invalid_claude_help' : id === 'report-pictures' ? 'srvkeys_invalid_pictures_help' : 'srvkeys_invalid_help';
			return [{ id, ...STATES[state], help, choice, onHost, saved: !onHost && state !== 'none' && state !== 'cleared' }];
		})
	);

	let open = $state(false);
	let group = $state<KeyGroupId>('robot-check');
	let prompt = $state.raw<PasskeyPrompt | null>(null);
	let message = $state('');
	let sending = $state(false);

	function ask(id: KeyGroupId) {
		group = id;
		message = '';
		prompt = new PasskeyPrompt(() => prepareSettings('clear', id));
		void prompt.start();
		open = true;
	}

	async function clear() {
		const current = prompt;
		const credential = await current?.ask();
		if (!credential || !open || prompt !== current) return;
		sending = true;
		message = '';
		try {
			const next = await clearKeys(credential, group);
			open = false;
			oncleared(next, group);
		} catch (err) {
			if (onlost(err)) return;
			const own = keysRefusal(err, group, 'clear');
			message = own ? t(own) : failureMessage(err);
			void current?.start();
		} finally {
			sending = false;
		}
	}
</script>

{#if rows.length > 0}
	<section id="keys" class="grid gap-2" aria-labelledby="saved-keys">
		<h2 id="saved-keys" class="text-base font-medium">{t('srvkeys_title')}</h2>
		<ul class="divide-y border-y">
			{#each rows as row (row.id)}
				{@const name = t(keyText('name', row.id))}
				<li class="flex flex-wrap items-start justify-between gap-x-6 gap-y-3 py-3">
					<div class="grid min-w-0 max-w-prose flex-1 basis-72 gap-1 text-sm">
						<h3 class="flex flex-wrap items-center gap-2 font-medium">{name} <Badge variant="outline" tone={row.tone}>{t(row.badge)}</Badge></h3>
						<p class="text-muted-foreground">{t(keyText('about', row.id))}</p>
						{#if row.choice}<p>{t('srvkeys_actions_now', { who: row.choice })}</p>{/if}
						{#if !row.choice || row.onHost}<p>{t(row.help)}</p>{/if}
					</div>
					{#if !row.onHost}
						{@const verb = t(row.saved ? 'srvkeys_replace' : 'srvkeys_set')}
						<div class="flex flex-wrap gap-2">
							<Button href="/server-settings?set={row.id}" variant="outline" class="max-sm:min-h-11" aria-label={t('srvkeys_set_label', { action: verb, name })}>{verb}</Button>
							{#if row.saved}
								<Button type="button" variant="outline" class="max-sm:min-h-11" aria-haspopup="dialog" aria-label={t('srvkeys_set_label', { action: t('common_clear'), name })} onclick={() => ask(row.id)}>{t('common_clear')}</Button>
							{/if}
						</div>
					{/if}
				</li>
			{/each}
		</ul>
	</section>
	<Confirm
		bind:open
		title={t('srvkeys_clear_title', { name: t(keyText('name', group)) })}
		message={t(keyText('clear', group))}
		confirmLabel={t('common_clear')}
		cancelLabel={t('common_cancel')}
		busy={sending}
		confirmDisabled={!prompt?.ready || prompt.waiting}
		onconfirm={clear}
	>
		{#snippet details()}
			{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
			{#if prompt}<PasskeyNote step={prompt} busy={sending} asks={t('bstore_asks_passkey')} needs={t('srvkeys_needs')} />{/if}
		{/snippet}
	</Confirm>
{/if}
