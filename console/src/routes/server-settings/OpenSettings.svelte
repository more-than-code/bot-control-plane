<script lang="ts">
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import type { SettingsVisit } from '$lib/settings-visit.svelte';

	/** What stands where the settings will be until the passkey opened them. `says` is why it asks. */
	let { visit, says }: { visit: SettingsVisit; says: string } = $props();
</script>

<div class="grid max-w-prose justify-items-start gap-3">
	{#if visit.unsupported}
		<Notice tone="error">{visit.unsupported}</Notice>
	{:else if visit.needsPasskey}
		<p class="text-sm">{t('srvset_needs')}</p>
		<Button href="/account/passkeys" class="max-sm:min-h-11">{t('passkey_add')}</Button>
	{:else}
		<p class="text-muted-foreground text-sm">{says}</p>
		{#if visit.message}<Notice tone="error"><MessageText text={visit.message} /></Notice>{/if}
		{#if visit.busy}
			<p class="text-muted-foreground text-sm" role="status">{t('envset_show_waiting')}</p>
		{:else}
			<Button type="button" class="max-sm:min-h-11" onclick={visit.open}>{t('passkey_confirm')}</Button>
		{/if}
	{/if}
</div>
