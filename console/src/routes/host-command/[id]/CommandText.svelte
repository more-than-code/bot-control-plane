<script lang="ts">
	import { t } from '$lib/i18n';
	import type { CommandStream } from '$lib/own-command';

	/** A command or what it printed, whole and as it is: what the person reads here is what the agent would get. */
	let { id, label, text }: { id: string; label: string; text: string | CommandStream } = $props();

	const parts = $derived(typeof text === 'string' ? { head: text, tail: '', cut: 0 } : text);
</script>

<section class="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2" aria-labelledby={id}>
	<h2 {id} class="text-sm font-medium">{label}</h2>
	{#if parts.cut > 0}
		<pre class="rounded-md border p-3 font-mono text-xs whitespace-pre-wrap wrap-anywhere" translate="no">{parts.head}</pre>
		<p class="text-muted-foreground text-sm">{t('cmd_cut', { bytes: parts.cut })}</p>
		<pre class="rounded-md border p-3 font-mono text-xs whitespace-pre-wrap wrap-anywhere" translate="no">{parts.tail}</pre>
	{:else if parts.head + parts.tail}
		<pre class="rounded-md border p-3 font-mono text-xs whitespace-pre-wrap wrap-anywhere" translate="no">{parts.head + parts.tail}</pre>
	{:else}
		<p class="text-muted-foreground text-sm">{t('cmd_empty')}</p>
	{/if}
</section>
