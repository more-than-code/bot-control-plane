<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { formatDay } from '$lib/format';
	import { t, type TextKey } from '$lib/i18n';
	import { confirmRecoveryKey, prepareRecoveryKey, recoveryKeyRefusal, type SecretLocks, type ServerSettings } from '$lib/owner-settings';
	import { PasskeyPrompt } from '$lib/passkey-step.svelte';
	import { timeZoneSource } from '$lib/time-zone';

	/** What the saved secrets are locked with (docs/spec-keys-in-kms.md): the key in AWS, and the owner's recovery key. */
	let { locks, onconfirmed, onlost }: { locks: SecretLocks; onconfirmed: (list: ServerSettings) => void; onlost: (err: unknown) => boolean } = $props();

	const SERVICE: Record<SecretLocks['service'], { badge: TextKey; tone: 'success' | 'warning'; help: TextKey | null }> = {
		ready: { badge: 'srvlock_ready', tone: 'success', help: null },
		unreachable: { badge: 'srvlock_unreachable', tone: 'warning', help: 'srvlock_unreachable_help' },
		refused: { badge: 'srvlock_refused', tone: 'warning', help: 'srvlock_refused_help' }
	};

	const zone = timeZoneSource();
	const service = $derived(SERVICE[locks.service]);
	const progress = $derived(locks.old > 0 ? t('srvlock_old', { old: locks.old, total: locks.total }) : t('srvlock_all_new'));
	let row = $state<HTMLElement>();
	let open = $state(false);
	/** The key the open dialog is about: the one the owner compares is the one that is sent. */
	let asked = $state('');
	let prompt = $state.raw<PasskeyPrompt | null>(null);
	let message = $state('');
	let sending = $state(false);

	// The list comes after a passkey, so the browser's own jump to the email's link was too early.
	onMount(() => {
		if (page.url.hash === '#recovery-key') row?.scrollIntoView();
	});

	function ask() {
		if (!locks.newRecovery) return;
		asked = locks.newRecovery;
		message = '';
		prompt = new PasskeyPrompt(prepareRecoveryKey);
		void prompt.start();
		open = true;
	}

	async function send() {
		const current = prompt;
		const credential = await current?.ask();
		if (!credential || !open || prompt !== current) return;
		sending = true;
		message = '';
		try {
			const next = await confirmRecoveryKey(credential, asked);
			open = false;
			onconfirmed(next);
		} catch (err) {
			if (onlost(err)) return;
			const own = recoveryKeyRefusal(err);
			message = own ? t(own) : failureMessage(err);
			void current?.start();
		} finally {
			sending = false;
		}
	}
</script>

{#snippet print(label: string, value: string)}
	<p class="text-muted-foreground">{label}</p>
	<p class="font-mono wrap-anywhere" translate="no">{value}</p>
{/snippet}

<section id="locks" class="grid gap-2" aria-labelledby="secret-locks">
	<h2 id="secret-locks" class="text-base font-medium">{t('srvlock_title')}</h2>
	<ul class="divide-y border-y">
		<li id="aws-key" class="flex flex-wrap items-start justify-between gap-x-6 gap-y-3 py-3">
			<div class="grid min-w-0 max-w-prose flex-1 basis-72 gap-1 text-sm">
				<h3 class="flex flex-wrap items-center gap-2 font-medium">{t('srvlock_aws')} <Badge variant="outline" tone={service.tone}>{t(service.badge)}</Badge></h3>
				<p class="text-muted-foreground">{t('srvlock_aws_about')}</p>
				{#if service.help}<p>{t(service.help)}</p>{/if}
				<!-- Nothing moves while a new recovery key waits. -->
				{#if locks.recovery && !(locks.old && locks.newRecovery)}<p>{progress}</p>{/if}
				{#if locks.oldUntil}<p>{t('srvlock_keep_until', { date: formatDay(locks.oldUntil, zone?.current) })}</p>{/if}
				{#if locks.oldUnknown}<p>{t('srvlock_keep_unknown')}</p>{/if}
			</div>
		</li>
		<li bind:this={row} id="recovery-key" class="flex scroll-mt-20 flex-wrap items-start justify-between gap-x-6 gap-y-3 py-3">
			<div class="grid min-w-0 max-w-prose flex-1 basis-72 gap-1 text-sm">
				<h3 class="flex flex-wrap items-center gap-2 font-medium">{t('bstore_recovery')} <Badge variant="outline" tone={locks.newRecovery ? 'warning' : 'success'}>{t(locks.newRecovery ? 'srvlock_waits' : 'srvlock_confirmed')}</Badge></h3>
				<p class="text-muted-foreground">{t('srvlock_recovery_about')}</p>
				{#if locks.newRecovery}<p>{t(locks.recovery ? 'srvlock_new_help' : 'srvlock_first_help')}</p>{/if}
				{#if locks.recovery}{@render print(t('srvlock_print_now'), locks.recovery)}{/if}
				{#if locks.newRecovery}{@render print(t('srvlock_print_new'), locks.newRecovery)}{/if}
			</div>
			{#if locks.newRecovery}
				<div class="flex flex-wrap gap-2">
					<Button type="button" variant="outline" class="max-sm:min-h-11" aria-haspopup="dialog" aria-label={t('srvkeys_set_label', { action: t('srvlock_confirm'), name: t('bstore_recovery') })} onclick={ask}>{t('srvlock_confirm')}</Button>
				</div>
			{/if}
		</li>
	</ul>
</section>
<Confirm
	bind:open
	title={t('srvlock_confirm_title')}
	message={t('srvlock_confirm_message')}
	destructive={false}
	confirmLabel={t('srvlock_confirm')}
	cancelLabel={t('common_cancel')}
	busy={sending}
	confirmDisabled={!prompt?.ready || prompt.waiting}
	onconfirm={send}
>
	{#snippet details()}
		<div class="grid gap-1 text-sm">{@render print(t('srvlock_print_new'), asked)}</div>
		{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
		{#if prompt}<PasskeyNote step={prompt} busy={sending} asks={t('bstore_asks_passkey')} needs={t('srvkeys_needs')} />{/if}
	{/snippet}
</Confirm>
