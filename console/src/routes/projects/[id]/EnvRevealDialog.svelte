<script lang="ts">
	import { postAction } from '$lib/forms';
	import { tick, untrack } from 'svelte';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import {
		REVEAL_CLOSED,
		revealAnswer,
		revealAsking,
		revealCanClose,
		revealClosed,
		revealFailedText,
		revealOpened,
		revealSettled,
		type RevealState
	} from '$lib/env-generate';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { stepUp } from '$lib/passkey-gate';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { envDomId } from './env-set-panel';

	let {
		setName,
		revealKey,
		action,
		onClose,
		note = ''
	}: {
		setName: string;
		/** The key to show once, or null when the dialog is closed. */
		revealKey: string | null;
		/** revealEnvKey (api-v1 v1.27 item 3). */
		action: string;
		/** Called with the key when the dialog closes; the caller moves focus and reloads. */
		onClose: (key: string) => void;
		/** A line after the note under the title, such as the fill page's copy hint (api-v1 v1.78). */
		note?: string;
	} = $props();

	const FETCH_TIMEOUT_MS = 45_000;

	// The value lives only here, and only while the dialog is open.
	let reveal = $state<RevealState>(REVEAL_CLOSED);
	// What the dialog shows: the open state, kept through the close animation and cleared when it ends.
	let frame = $state<RevealState>(REVEAL_CLOSED);
	let nextToken = 0;
	const open = $derived(reveal.status !== 'closed');
	const closable = $derived(revealCanClose(reveal));
	// The value is shown once: while it is on screen only the Done button closes the dialog, never Escape or the X.
	const holdsValue = $derived(reveal.status === 'shown');
	const inputId = $derived(envDomId(setName, 'reveal-value'));
	const liveText = $derived(frame.status === 'loading' ? t('envset_reveal_loading') : frame.status === 'shown' ? t('envset_reveal_ready', { key: frame.key }) : '');

	function setReveal(next: RevealState) {
		reveal = next;
		if (next.status !== 'closed') frame = next;
	}

	async function fetchValue(key: string, token: number) {
		const body = new FormData();
		body.set('set', setName);
		body.set('key', key);
		// The action result is read here and never applied to the page, so the value is not in `form` or page data.
		const read = async () => revealAnswer(await postAction(action, body, AbortSignal.timeout(FETCH_TIMEOUT_MS)), key);
		// A dialog that went away meanwhile must not use up the one-time view.
		const ask = async () => (await stepUp()) && reveal.status === 'loading' && reveal.token === token;
		try {
			setReveal(revealSettled(reveal, key, token, await revealAsking(read, ask)));
		} catch {
			setReveal(revealSettled(reveal, key, token, { ok: false, message: revealFailedText(key) }));
		}
	}

	function start(key: string) {
		nextToken += 1;
		const token = nextToken;
		setReveal(revealOpened(key, token));
		void fetchValue(key, token);
	}

	$effect(() => {
		const key = revealKey;
		if (key != null) untrack(() => start(key));
	});

	// A shown value gets focus and is selected, ready to copy.
	$effect(() => {
		if (reveal.status !== 'shown') return;
		void tick().then(() => {
			const input = document.getElementById(inputId);
			if (input instanceof HTMLInputElement) {
				input.focus();
				input.select();
			}
		});
	});

	// Unmount (a reload that removes the set) drops the value too, even while loading.
	$effect(() => () => {
		reveal = REVEAL_CLOSED;
		frame = REVEAL_CLOSED;
	});

	function onOpenChange(next: boolean) {
		if (next || !revealCanClose(reveal)) return;
		const key = reveal.status === 'closed' ? null : reveal.key;
		reveal = revealClosed(reveal);
		if (key != null) onClose(key);
	}

	// The close animation has ended: the frame (and any value in it) goes too.
	function onOpenChangeComplete(next: boolean) {
		if (!next && reveal.status === 'closed') frame = REVEAL_CLOSED;
	}

	function onCloseAutoFocus(event: Event) {
		// The caller focuses the row once the dialog is gone. The frame goes now at the latest.
		event.preventDefault();
		if (reveal.status === 'closed') frame = REVEAL_CLOSED;
	}
</script>

<Dialog.Root {open} {onOpenChange} {onOpenChangeComplete}>
	<!-- Outside clicks never close it (this is the only copy); Escape and Close do once the answer is in, and only Done while the value shows. -->
	<Dialog.Content
		class="sm:max-w-lg"
		showCloseButton={closable && !holdsValue}
		interactOutsideBehavior="ignore"
		escapeKeydownBehavior={closable && !holdsValue ? 'close' : 'ignore'}
		{onCloseAutoFocus}
	>
		{#if frame.status !== 'closed'}
			<Dialog.Header class="pr-8">
				<Dialog.Title class="break-all">{t('envset_reveal_title', { key: frame.key })}</Dialog.Title>
				{#if frame.status === 'shown'}
					<Dialog.Description>{note === '' ? t('envset_reveal_once') : `${t('envset_reveal_once')} ${note}`}</Dialog.Description>
				{/if}
			</Dialog.Header>
			<p class={frame.status === 'loading' ? 'text-muted-foreground text-sm' : 'sr-only'} role="status" aria-live="polite">{liveText}</p>
			{#if frame.status === 'shown'}
				<div class="grid gap-2">
					<Label for={inputId}>{frame.key}</Label>
					<div class="flex min-w-0 flex-wrap items-center gap-2">
						<Input id={inputId} readonly value={frame.value} class="min-w-0 flex-1 font-mono" autocomplete="off" spellcheck="false" />
						<CopyButton value={frame.value} label={t('common_copy')} />
					</div>
				</div>
			{:else if frame.status === 'passkey'}
				{@const key = frame.key}
				<p class="text-sm">{t('envset_show_confirm_help')}</p>
				<div><Button type="button" onclick={() => start(key)}>{t('passkey_confirm')}</Button></div>
			{:else if frame.status === 'failed'}
				<div class="max-w-full min-w-0 break-words">
					<Notice tone="error"><MessageText text={frame.message} /></Notice>
				</div>
			{/if}
			<div class="flex flex-wrap items-center gap-2">
				<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })} disabled={!closable}>{holdsValue ? t('envset_reveal_done') : t('run_close')}</Dialog.Close>
			</div>
		{/if}
	</Dialog.Content>
</Dialog.Root>
