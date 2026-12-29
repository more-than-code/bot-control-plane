<script lang="ts">
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { formatWhen } from '$lib/format';
	import { t, type TextKey } from '$lib/i18n';
	import { actionChoice, clearKeys, dollars, KEY_GROUP_IDS, keysRefusal, keyState, keyText, prepareSettings, type KeyGroupId, type KeyState, type ServerSettings, type VisitorChats } from '$lib/owner-settings';
	import { PasskeyPrompt } from '$lib/passkey-step.svelte';
	import VisitorKey from './VisitorKey.svelte';

	/** The keys the owner can save here (api-v1 v1.118): where each one is now, and what can be done. */
	let { list, oncleared, onvisitorkey, onlost }: { list: ServerSettings; oncleared: (list: ServerSettings, group: KeyGroupId) => void; onvisitorkey: (on: boolean) => void; onlost: (err: unknown) => boolean } = $props();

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
	/** The visitors' chats' day: which amount counts, what was spent of it, and what is missing. */
	function dayLines({ key, saved, now }: VisitorChats): string[] {
		const lines = [saved != null ? t('srvkeys_day_saved', { amount: dollars(saved) }) : now ? t('srvkeys_day_own', { amount: dollars(now.inUse) }) : t('srvkeys_day_own_unknown')];
		if (now) {
			lines.push(t('srvkeys_day_spent', { spent: dollars(now.spent), when: formatWhen(now.resetsAt) }));
			if (saved != null && saved !== now.inUse) lines.push(t('srvkeys_day_waits', { amount: dollars(now.inUse) }));
		} else lines.push(t(key ? 'srvkeys_day_silent' : 'srvkeys_day_no_key'));
		return lines;
	}

	const rows = $derived(
		KEY_GROUP_IDS.flatMap((id) => {
			const state = keyState(list, id);
			if (!state) return [];
			const onHost = state === 'host' || state === 'host_unused';
			const choice = id === 'assistant-actions' && state !== 'unreadable' && state !== 'invalid' ? t(`srvkeys_actions_${actionChoice(list)}`) : null;
			const help = state !== 'invalid' ? STATES[state].help : id === 'robot-check' ? 'srvkeys_invalid_robot_help' : id === 'support-agent' ? 'srvkeys_invalid_claude_help' : id === 'report-pictures' ? 'srvkeys_invalid_pictures_help' : 'srvkeys_invalid_help';
			const chats = id === 'visitor-chats' ? list.visitorChats : null;
			const badge: TextKey = chats && state === 'none' ? 'srvkeys_day_badge' : STATES[state].badge;
			return [{ id, ...STATES[state], badge, lines: chats ? dayLines(chats) : choice ? [t('srvkeys_actions_now', { who: choice }), ...(onHost ? [t(help)] : [])] : [t(help)], connect: chats?.key === false, onHost, saved: !onHost && state !== 'none' && state !== 'cleared' }];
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
				{#if row.id === 'visitor-chats'}<VisitorKey on={list.visitorChats?.key === true} onchanged={onvisitorkey} {onlost} />{/if}
				<li class="flex flex-wrap items-start justify-between gap-x-6 gap-y-3 py-3">
					<div class="grid min-w-0 max-w-prose flex-1 basis-72 gap-1 text-sm">
						<h3 class="flex flex-wrap items-center gap-2 font-medium">{name} <Badge variant="outline" tone={row.tone}>{t(row.badge)}</Badge></h3>
						<p class="text-muted-foreground">{t(keyText('about', row.id))}</p>
						{#each row.lines as line (line)}<p>{line}</p>{/each}
					</div>
					{#if !row.onHost}
						{@const verb = t(row.saved ? 'srvkeys_replace' : 'srvkeys_set')}
						<div class="flex flex-wrap gap-2">
							{#if row.connect}
								<Button href="#visitor-key" variant="outline" class="max-sm:min-h-11">{t('visitq_key')}</Button>
							{:else}
								<Button href="/server-settings?set={row.id}" variant="outline" class="max-sm:min-h-11" aria-label={t('srvkeys_set_label', { action: verb, name })}>{verb}</Button>
							{/if}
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
