<script lang="ts">
	import MessageText from '$lib/components/MessageText.svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { t } from '$lib/i18n';
	import { passkeyUnsupported } from '$lib/passkey';
	import type { PasskeyPrompt, PasskeyStep } from '$lib/passkey-step.svelte';

	/** What a guarded button still needs, shown above it: a first passkey, another browser, or that it will ask. */
	let { step, busy = false, asks = '', needs, onAdded }: { step: PasskeyStep | PasskeyPrompt; busy?: boolean; asks?: string; needs: string; onAdded?: () => void } = $props();

	async function add() {
		if (!busy && !step.waiting && (await step.add())) onAdded?.();
	}
</script>

{#if step.need === 'add'}
	<div class="grid justify-items-start gap-2">
		<p class="text-sm">{needs}</p>
		<Button type="button" variant="outline" disabled={busy || step.waiting} onclick={add}>{t('passkey_add')}</Button>
	</div>
{:else if step.need === 'unsupported'}
	<Notice tone="error">{passkeyUnsupported()}</Notice>
{:else if step.need === 'check' && asks}
	<p class="text-muted-foreground text-sm">{asks}</p>
{/if}
{#if step.error}
	<Notice tone="error"><MessageText text={step.error} /></Notice>
{/if}
{#if step.waiting}
	<p class="text-muted-foreground text-sm" role="status">{t('envset_show_waiting')}</p>
{/if}
