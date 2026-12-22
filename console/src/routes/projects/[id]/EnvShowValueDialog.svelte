<script lang="ts">
	import { postAction } from '$lib/forms';
	import { untrack } from 'svelte';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { revealAnswer, revealFailedText } from '$lib/env-generate';
	import {
		SHOW_VALUE_MS,
		checkCurrent,
		loadPasskeys,
		passkeyUnsupported,
		prepareAdd,
		prepareCheck,
		preparedFresh,
		runAdd,
		runCheck,
		type CeremonyResult,
		type Prepared
	} from '$lib/passkey';
	import { PASSWORD_MANAGER_IGNORE, secretInput, supportsTextMask } from '$lib/secret-input';
	import { envDomId } from './env-set-panel';

	let {
		setName,
		showKey,
		action,
		onClose
	}: {
		setName: string;
		/** The key whose saved value to show again (api-v1 v1.81), or null when the dialog is closed. */
		showKey: string | null;
		/** revealEnvKey or revealPrivateKey: the same routes answer a saved value after a passkey check. */
		action: string;
		/** Called with the key when the dialog closes; the caller moves focus. */
		onClose: (key: string) => void;
	} = $props();

	const FETCH_TIMEOUT_MS = 45_000;

	/**
	 * Only `shown` holds the value, and only in this component: never in the URL, a store, storage or a toast.
	 * `add` and `check` hold a prepared ceremony, so the tap starts the browser prompt at once (Safari needs that).
	 */
	type Step =
		| { status: 'closed' }
		| { status: 'loading' }
		| { status: 'add'; prepared: Prepared<PublicKeyCredentialCreationOptions> | null }
		| { status: 'check'; prepared: Prepared<PublicKeyCredentialRequestOptions> | null }
		| { status: 'busy'; text: string }
		| { status: 'shown'; value: string; visible: boolean }
		| { status: 'failed'; message: string };

	let step = $state<Step>({ status: 'closed' });
	let key = $state('');
	let error = $state('');
	let token = 0;
	let closeTimer: ReturnType<typeof setTimeout> | null = null;

	const open = $derived(step.status !== 'closed');
	const unsupported = typeof window === 'undefined' ? null : passkeyUnsupported();
	const inputId = $derived(envDomId(setName, 'show-value'));
	const canMask = typeof window !== 'undefined' && supportsTextMask();
	// Masked until Show, and never offered to a password manager.
	const field = $derived(secretInput(step.status === 'shown' && !step.visible, canMask));

	// A step from an answer that arrives after the dialog closed or moved on is dropped.
	function settle(at: number, next: Step) {
		if (at === token && step.status !== 'closed') step = next;
	}

	async function fetchValue(at: number) {
		settle(at, { status: 'busy', text: t('envset_reveal_loading') });
		const body = new FormData();
		body.set('set', setName);
		body.set('key', key);
		let answer;
		try {
			// The action result is read here and never applied to the page, so the value is not in `form` or page data.
			answer = revealAnswer(await postAction(action, body, AbortSignal.timeout(FETCH_TIMEOUT_MS)), key);
		} catch {
			answer = { ok: false as const, message: revealFailedText(key) };
		}
		if (answer.ok) {
			settle(at, { status: 'shown', value: answer.value, visible: false });
			if (closeTimer) clearTimeout(closeTimer);
			closeTimer = setTimeout(() => at === token && close(), SHOW_VALUE_MS);
			return;
		}
		// The check ran out between the tap and the read: ask for it again.
		if (answer.code === 'step_up_required') return void toCheck(at);
		settle(at, { status: 'failed', message: answer.message });
	}

	async function toCheck(at: number) {
		settle(at, { status: 'check', prepared: null });
		try {
			const prepared = await prepareCheck();
			settle(at, { status: 'check', prepared });
		} catch {
			// The tap prepares again and shows what went wrong.
		}
	}

	async function start(at: number) {
		try {
			const status = await loadPasskeys();
			if (at !== token) return;
			if (checkCurrent(status)) return void fetchValue(at);
			if (unsupported) return settle(at, { status: 'failed', message: unsupported });
			if (status.passkeys.length > 0) return void toCheck(at);
			settle(at, { status: 'add', prepared: null });
			// An empty name becomes "Passkey" in the page's language.
			const prepared = await prepareAdd('');
			settle(at, { status: 'add', prepared });
		} catch (err) {
			settle(at, { status: 'failed', message: failureMessage(err) });
		}
	}

	$effect(() => {
		const next = showKey;
		if (next == null) return;
		untrack(() => {
			token += 1;
			key = next;
			error = '';
			step = { status: 'loading' };
			void start(token);
		});
	});

	// The tap: the prompt starts before any other await when the ceremony is ready.
	async function confirmTap() {
		const at = token;
		const current = step;
		if (current.status !== 'add' && current.status !== 'check') return;
		error = '';
		let result: CeremonyResult;
		try {
			if (current.status === 'check') {
				const prepared = preparedFresh(current.prepared) && current.prepared ? current.prepared : await prepareCheck();
				step = { status: 'busy', text: t('envset_show_waiting') };
				result = await runCheck(prepared);
				if (!result.ok) settle(at, { status: 'check', prepared: result.code === undefined ? prepared : null });
			} else {
				const prepared = preparedFresh(current.prepared) && current.prepared ? current.prepared : await prepareAdd('');
				step = { status: 'busy', text: t('envset_show_waiting') };
				result = await runAdd(prepared);
				if (!result.ok) settle(at, { status: 'add', prepared: result.code === undefined ? prepared : null });
			}
		} catch (err) {
			result = { ok: false, message: failureMessage(err) };
		}
		if (at !== token) return;
		if (result.ok) return void fetchValue(at);
		error = result.message;
	}

	function close() {
		if (step.status === 'closed') return;
		token += 1;
		if (closeTimer) clearTimeout(closeTimer);
		closeTimer = null;
		step = { status: 'closed' };
		error = '';
		onClose(key);
	}

	function onOpenChange(next: boolean) {
		if (!next) close();
	}

	// Unmount drops the value too.
	$effect(() => () => {
		token += 1;
		if (closeTimer) clearTimeout(closeTimer);
		step = { status: 'closed' };
	});

	function onCloseAutoFocus(event: Event) {
		// The caller focuses the row once the dialog is gone.
		event.preventDefault();
	}
</script>

<Dialog.Root {open} {onOpenChange}>
	<Dialog.Content class="sm:max-w-lg" interactOutsideBehavior="ignore" {onCloseAutoFocus}>
		<Dialog.Header class="pr-8">
			<Dialog.Title class="break-all">{t('envset_reveal_title', { key })}</Dialog.Title>
			<Dialog.Description>{t('envset_show_help')}</Dialog.Description>
		</Dialog.Header>
		{#if step.status === 'loading' || step.status === 'busy'}
			<p class="text-muted-foreground text-sm" role="status" aria-live="polite">{step.status === 'busy' ? step.text : t('envset_show_checking')}</p>
		{:else if step.status === 'add'}
			<p class="text-sm">{t('envset_show_add_help')}</p>
			<div><Button type="button" onclick={confirmTap}>{t('passkey_add')}</Button></div>
		{:else if step.status === 'check'}
			<p class="text-sm">{t('envset_show_confirm_help')}</p>
			<div><Button type="button" onclick={confirmTap}>{t('passkey_confirm')}</Button></div>
		{:else if step.status === 'shown'}
			<div class="grid gap-2">
				<Label for={inputId}>{key}</Label>
				<div class="flex min-w-0 flex-wrap items-center gap-2">
					<Input
						id={inputId}
						readonly
						type={field.type}
						value={step.value}
						class="min-w-0 flex-1 font-mono {field.maskClass}"
						autocomplete={field.autocomplete}
						spellcheck="false"
						{...PASSWORD_MANAGER_IGNORE}
					/>
					<Button type="button" variant="outline" aria-pressed={step.visible} onclick={() => step.status === 'shown' && (step = { ...step, visible: !step.visible })}>
						{step.visible ? t('envset_show_off') : t('envset_show_on')}
					</Button>
					<CopyButton value={step.value} label={t('common_copy')} />
				</div>
				<p class="text-muted-foreground text-sm">{t('envset_show_closes')}</p>
			</div>
		{:else if step.status === 'failed'}
			<div class="max-w-full min-w-0 break-words"><Notice tone="error"><MessageText text={step.message} /></Notice></div>
		{/if}
		{#if error}
			<div class="max-w-full min-w-0 break-words"><Notice tone="error"><MessageText text={error} /></Notice></div>
		{/if}
		<div class="flex flex-wrap items-center gap-2">
			<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>{step.status === 'shown' ? t('envset_done') : t('run_close')}</Dialog.Close>
		</div>
	</Dialog.Content>
</Dialog.Root>
