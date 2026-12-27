<script lang="ts">
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { t } from '$lib/i18n';

	/** A line of text to copy, such as an address or a command, under its label. */
	let { label, value, missing = '' }: { label: string; /** Null while something is still to be filled in: nothing to copy, `missing` says what. */ value: string | null; missing?: string } = $props();
</script>

<div class="grid gap-1" role="group" aria-label={label}>
	<p class="text-muted-foreground text-sm">{label}</p>
	<div class="bg-muted flex min-w-0 flex-wrap items-center gap-2 rounded-lg py-1 pr-1 pl-3">
		{#if value === null}
			<span class="text-muted-foreground py-1 text-sm">{missing}</span>
		{:else}
			<code class="min-w-0 flex-1 text-xs break-all" translate="no">{value}</code>
			<CopyButton {value} label={t('common_copy')} />
		{/if}
	</div>
</div>
