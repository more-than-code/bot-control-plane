<script lang="ts">
	import Plus from '@lucide/svelte/icons/plus';
	import { browser } from '$app/environment';
	import { enhance } from '$lib/forms';
	import { tick, untrack } from 'svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { Textarea } from '@more-than-code/product-kit-web/textarea';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import MessageText from '$lib/components/MessageText.svelte';
	import { dotenvWarnings } from '$lib/env-lint';
	import { t } from '$lib/i18n';
	import { looksSecretLine, secretLookingKeys } from '$lib/env-secret-name';
	import { ENV_SET_STATUS_ID, savedEnvSetNote, settleEnvSetSave } from './env-set-panel';

	let {
		action,
		message,
		settingsField = null,
		onStatus = () => {}
	}: {
		action: string;
		message: string | null;
		settingsField?: 'dotenv' | 'token' | 'file' | 'merge' | null;
		/** Sets the Env sets card's status line: empty when a save starts, "Saved env set {name}." on success. */
		onStatus?: (text: string) => void;
	} = $props();

	const failedNow = () => settingsField === 'dotenv' && !!message;
	let open = $state(untrack(failedNow));
	let sawFailure = $state(untrack(failedNow));
	let dotenv = $state('');
	// Paste lint (spec-env-generate §3.6): warnings only, naming the key, never the value.
	const pasteWarnings = $derived(dotenvWarnings(dotenv));
	let setName = $state('');
	let newKeysSecret = $state(false);
	// Secret suggestion by name (spec rev 3 §3.4): pre-ticks the box until the user sets it, with a visible line.
	const looksSecretText = $derived(looksSecretLine(secretLookingKeys(dotenv)));
	// Set when a success closes the dialog: focus moves to the status line after the reload, not on close.
	let closingAfterSave = false;

	// A new failure opens the dialog. Closing it stays closed while that failure is still current.
	$effect(() => {
		const next = settingsField === 'dotenv' && !!message;
		if (next && !untrack(() => sawFailure)) open = true;
		sawFailure = next;
	});

	$effect(() => {
		if (!browser || settingsField !== 'dotenv' || !message) return;
		void tick().then(() => document.getElementById('env-set-error')?.focus());
	});

	function focusById(target: string) {
		document.getElementById(target)?.focus();
	}

	// bits-ui would restore focus to the trigger, which Safari and Firefox never focused on click.
	function onCloseAutoFocus(event: Event) {
		event.preventDefault();
		if (closingAfterSave) {
			closingAfterSave = false;
			return;
		}
		focusById('new-env-set');
	}

	function submit({ formData }: { formData: FormData }) {
		const name = String(formData.get('set') ?? '');
		onStatus('');
		return async ({ update, result }: { update: () => Promise<void>; result: { type: string } }) => {
			await settleEnvSetSave(open, result.type, {
				clearPaste: () => {
					dotenv = '';
				},
				saved: () => {
					onStatus(savedEnvSetNote(name));
					// The next set starts empty and with the safe default.
					setName = '';
					newKeysSecret = false;
				},
				close: () => {
					if (!open) return;
					closingAfterSave = true;
					open = false;
				},
				update,
				tick,
				focusStatus: () => focusById(ENV_SET_STATUS_ID),
				focusError: () => focusById('env-set-error')
			});
		};
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Trigger id="new-env-set" class={buttonVariants({ variant: 'outline' })}>
		<Plus class="size-4" />
		{t('envset_add_set')}
	</Dialog.Trigger>
	<Dialog.Content class="flex max-h-[calc(100dvh-2rem)] flex-col overflow-hidden sm:max-w-xl" {onCloseAutoFocus}>
		<Dialog.Header class="shrink-0 pr-8">
			<Dialog.Title>{t('envset_add_set')}</Dialog.Title>
			<Dialog.Description>{t('envset_paste_help')}</Dialog.Description>
		</Dialog.Header>
		<form method="POST" {action} class="grid min-h-0 gap-3 overflow-y-auto" use:enhance={submit}>
			<Label class="grid gap-1.5" for="env-set-name">
				{t('envset_set_name')}
				<Input id="env-set-name" name="set" bind:value={setName} required maxlength={48} autocomplete="off" spellcheck="false" />
			</Label>
			<Label class="grid gap-1.5" for="env-set-dotenv">
				{t('envset_paste_label')}
				<Textarea
					id="env-set-dotenv"
					name="dotenv"
					bind:value={dotenv}
					rows={6}
					class="field-sizing-fixed"
					spellcheck="false"
					autocomplete="off"
					aria-label={t('envset_paste_box')}
					aria-invalid={settingsField === 'dotenv' && message ? true : undefined}
					aria-describedby={[settingsField === 'dotenv' && message ? 'env-set-error' : null, pasteWarnings.length > 0 ? 'env-set-warnings' : null].filter(Boolean).join(' ') || undefined}
				/>
			</Label>
			{#if pasteWarnings.length > 0}
				<ul id="env-set-warnings" class="text-muted-foreground grid gap-1 text-sm break-words">
					{#each pasteWarnings as warning, index (index)}
						<li>{warning}</li>
					{/each}
				</ul>
			{/if}
			<Input type="hidden" name="new_keys_secret" value={newKeysSecret ? '1' : '0'} />
			<Label class="flex items-center gap-2">
				<Checkbox
					id="env-set-new-secret"
					checked={newKeysSecret}
					aria-describedby={looksSecretText ? 'env-set-looks-secret' : undefined}
					onCheckedChange={(value) => {
						newKeysSecret = value === true;
					}}
				/>
				{t('envset_new_keys_secret')}
			</Label>
			{#if looksSecretText}
				<p id="env-set-looks-secret" class="text-muted-foreground text-sm break-words">{looksSecretText}</p>
			{/if}
			{#if settingsField === 'dotenv' && message}
				<div id="env-set-error" tabindex="-1" class="max-w-full min-w-0 break-words focus-visible:ring-3 focus-visible:ring-ring">
					<Notice tone="error"><MessageText text={message} /></Notice>
				</div>
			{/if}
			<div class="flex flex-wrap items-center gap-2">
				<Button type="submit">{t('envset_add_set')}</Button>
				<Dialog.Close type="button">{t('common_cancel')}</Dialog.Close>
			</div>
		</form>
	</Dialog.Content>
</Dialog.Root>
