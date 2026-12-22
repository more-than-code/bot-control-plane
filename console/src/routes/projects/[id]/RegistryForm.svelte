<script lang="ts">
	import type { Snippet } from 'svelte';
	import { enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { clearSecretField } from '$lib/secret-field';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { PASSWORD_MANAGER_IGNORE, secretInput, supportsTextMask } from '$lib/secret-input';

	// A masked secret is a CSS-masked text input where the browser can, so no "save password?" prompt ($lib/secret-input).
	let canMask = $state(false);
	$effect(() => {
		canMask = supportsTextMask();
	});
	const tokenField = $derived(secretInput(true, canMask));

	let {
		action,
		error = null,
		onSaved,
		onSettled,
		cancel
	}: {
		action: string;
		/** The saveRegistry failure message. */
		error?: string | null;
		/** The saved registry host, or null when a new save starts. */
		onSaved: (host: string | null) => void;
		onSettled: (resultType: string) => void;
		/** The dialog's Cancel button. */
		cancel?: Snippet;
	} = $props();

	// Write-only. Cleared on every result, and dropped when the dialog closes.
	let token = $state('');

	function clearToken({ formData }: { formData: FormData }) {
		const host = String(formData.get('host') ?? '').trim();
		onSaved(null);
		return async ({ update, result }: { update: () => Promise<void>; result: { type: string } }) => {
			await clearSecretField((value) => {
				token = value;
			}, update);
			if (result.type === 'redirect') onSaved(host);
			onSettled(result.type);
			document.getElementById('registry-token-error')?.focus();
		};
	}
</script>

<form method="POST" {action} class="grid gap-3" use:enhance={clearToken}>
	<Label class="grid gap-1.5" for="registry-host">
		{t('registry_host')}
		<Input id="registry-host" name="host" required maxlength={255} autocomplete="off" spellcheck="false" />
	</Label>
	<Label class="grid gap-1.5" for="registry-username">
		{t('registry_username')}
		<Input id="registry-username" name="username" required maxlength={255} autocomplete="off" spellcheck="false" />
	</Label>
	<Label class="grid gap-1.5" for="registry-token">
		{t('registry_token')}
		<Input
			id="registry-token"
			name="token"
			type={tokenField.type}
			class={tokenField.maskClass}
			bind:value={token}
			required
			maxlength={4096}
			autocomplete={tokenField.autocomplete}
			spellcheck="false"
			{...PASSWORD_MANAGER_IGNORE}
			aria-invalid={error ? true : undefined}
			aria-describedby={error ? 'registry-token-error' : undefined}
		/>
	</Label>
	{#if error}
		<div id="registry-token-error" tabindex="-1" class="max-w-full min-w-0 break-words focus-visible:ring-3 focus-visible:ring-ring">
			<Notice tone="error"><MessageText text={error} /></Notice>
		</div>
	{/if}
	<div class="flex flex-wrap items-center gap-2">
		<Button type="submit">{t('registry_add')}</Button>
		{@render cancel?.()}
	</div>
</form>
