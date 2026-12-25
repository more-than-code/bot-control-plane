<script lang="ts">
	import type { SubmitFunction } from '@sveltejs/kit';
	import { onMount, tick, untrack, type Snippet } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { apiCall, failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { parseRecoveryKey, recoveryPosted, type BackupStorage, type RecoveryKey } from '$lib/database-shape';
	import { enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { PasskeyStep } from '$lib/passkey-step.svelte';
	import { PASSWORD_MANAGER_IGNORE, secretInput, supportsTextMask } from '$lib/secret-input';

	/**
	 * The bucket, its key and the recovery key. The recovery key is made by the API, shown once here and typed back to
	 * prove it was saved; only its public half is sent again. It lives in this component alone and goes with the dialog.
	 */
	let {
		storage,
		orgId,
		action,
		message,
		stepUp,
		onSettled,
		cancel
	}: {
		storage: BackupStorage | null;
		orgId: string;
		action: string;
		message: string | null;
		stepUp: boolean;
		onSettled: (result: string) => void;
		cancel: Snippet;
	} = $props();

	const uid = $props.id();
	const errorId = `${uid}-error`;
	const saved = untrack(() => storage);
	const draft = $state({ endpoint: saved?.endpoint ?? '', region: saved?.region ?? '', bucket: saved?.bucket ?? '', key_id: saved?.key_id ?? '', secret: '' });
	let canMask = $state(false);
	const secretField = $derived(secretInput(true, canMask));
	/** The API keeps the secret only for the same endpoint and key. */
	const keepsSecret = $derived(saved != null && saved.endpoint === draft.endpoint.trim() && saved.key_id === draft.key_id.trim());

	let newRecovery = $state(saved == null);
	let made = $state.raw<RecoveryKey | null>(null);
	let making = $state(false);
	let makeError = $state('');
	let pasted = $state('');
	const posted = $derived(newRecovery ? recoveryPosted(pasted, made) : '');
	const mismatch = $derived(pasted.trim() !== '' && posted == null);

	const step = new PasskeyStep();
	let sending = $state(false);
	const busy = $derived(sending || making || step.waiting);
	onMount(() => {
		canMask = supportsTextMask();
		void step.start();
	});
	$effect(() => {
		if (stepUp) step.again();
	});

	async function make() {
		if (busy || !(await step.pass())) return;
		making = true;
		makeError = '';
		try {
			made = parseRecoveryKey(await apiCall(fetch, `/v1/orgs/${orgId}/backup-storage/recovery-key`, { method: 'POST', body: {} }));
			pasted = '';
			if (!made) makeError = t('bstore_recovery_failed');
		} catch (err) {
			makeError = failureMessage(err);
		} finally {
			making = false;
		}
	}

	const submit: SubmitFunction = async ({ cancel: stop }) => {
		if (busy || posted == null || !(await step.pass())) return stop();
		sending = true;
		return async ({ result, update }) => {
			sending = false;
			draft.secret = '';
			await update({ reset: false });
			onSettled(result.type);
			await tick();
			if (result.type === 'failure') document.getElementById(errorId)?.focus();
		};
	};
</script>

{#snippet field(key: 'endpoint' | 'region' | 'bucket' | 'key_id', label: string, help: string | null = null)}
	<div class="grid content-start gap-1.5">
		<Label for="{uid}-{key}">{label}</Label>
		<Input id="{uid}-{key}" name={key} bind:value={draft[key]} required maxlength={200} autocomplete="off" autocapitalize="none" spellcheck="false" aria-describedby={help ? `${uid}-${key}-help` : undefined} />
		{#if help}<p id="{uid}-{key}-help" class="text-muted-foreground text-sm break-words">{help}</p>{/if}
	</div>
{/snippet}

<form method="POST" {action} class="grid gap-4" use:enhance={submit}>
	{#if message}
		<div id={errorId} tabindex="-1" class="max-w-full min-w-0 rounded-md break-words focus-visible:ring-3 focus-visible:ring-ring">
			<Notice tone="error"><MessageText text={message} /></Notice>
		</div>
	{/if}
	{@render field('endpoint', t('bstore_endpoint'), t('bstore_endpoint_help'))}
	<div class="grid gap-3 sm:grid-cols-2">
		{@render field('region', t('bstore_region'))}
		{@render field('bucket', t('bstore_bucket'))}
	</div>
	{@render field('key_id', t('bstore_key_id'))}
	<div class="grid gap-1.5">
		<Label for="{uid}-secret">{t('bstore_secret')}</Label>
		<Input
			id="{uid}-secret"
			name="secret"
			type={secretField.type}
			class={secretField.maskClass}
			autocomplete={secretField.autocomplete}
			bind:value={draft.secret}
			required={!keepsSecret}
			maxlength={256}
			autocapitalize="none"
			spellcheck="false"
			{...PASSWORD_MANAGER_IGNORE}
			aria-describedby={keepsSecret ? `${uid}-secret-help` : undefined}
		/>
		{#if keepsSecret}<p id="{uid}-secret-help" class="text-muted-foreground text-sm">{t('bstore_secret_keep')}</p>{/if}
	</div>

	<PasskeyNote {step} {busy} asks={t('bstore_asks_passkey')} needs={t('bstore_needs_passkey')} />

	{#if newRecovery}
		<div class="grid gap-3" role="group" aria-labelledby="{uid}-recovery">
			<div class="grid gap-1">
				<h3 id="{uid}-recovery" class="text-sm font-medium">{t('bstore_recovery')}</h3>
				<p class="text-muted-foreground text-sm">{t('bstore_recovery_about')}</p>
				{#if saved}<p class="text-muted-foreground text-sm">{t('bstore_recovery_change_note')}</p>{/if}
			</div>
			{#if makeError}<Notice tone="error"><MessageText text={makeError} /></Notice>{/if}
			{#if made}
				<div class="grid justify-items-start gap-2">
					<p class="text-sm font-medium">{t('bstore_recovery_new')}</p>
					<p class="bg-muted max-w-full rounded-md p-2 font-mono text-sm break-all" translate="no" data-recovery-key>{made.recovery_key}</p>
					<CopyButton value={made.recovery_key} label={t('common_copy')} />
				</div>
			{:else}
				<div><Button type="button" variant="outline" disabled={busy || !step.ready} onclick={make}>{t('bstore_recovery_make')}</Button></div>
			{/if}
			<div class="grid gap-1.5">
				<Label for="{uid}-pasted">{t('bstore_recovery_back')}</Label>
				<!-- No name: what is typed here is never sent, only the public half below. -->
				<Input
					id="{uid}-pasted"
					bind:value={pasted}
					required
					autocomplete="off"
					autocapitalize="none"
					spellcheck="false"
					{...PASSWORD_MANAGER_IGNORE}
					aria-invalid={mismatch ? true : undefined}
					aria-describedby="{uid}-pasted-help"
				/>
				<p id="{uid}-pasted-help" class="text-sm {mismatch ? 'text-destructive' : 'text-muted-foreground'}" aria-live="polite">{mismatch ? t('bstore_recovery_mismatch') : t('bstore_recovery_back_help')}</p>
			</div>
			<Input type="hidden" name="recovery_key" value={posted ?? ''} />
		</div>
	{:else}
		<div><Button type="button" variant="outline" disabled={busy} onclick={() => (newRecovery = true)}>{t('bstore_recovery_change')}</Button></div>
	{/if}
	<div class="flex flex-wrap items-center gap-2">
		<Button type="submit" disabled={busy || posted == null || !step.ready}>{t('common_save')}</Button>
		{@render cancel()}
	</div>
</form>
