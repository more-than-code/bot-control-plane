<script lang="ts">
	import type { Snippet } from 'svelte';
	import Check from '@lucide/svelte/icons/check';
	import { t } from '$lib/i18n';

	/** All the steps in order, with only the current one open: what is done is ticked, what comes later is one line. */
	let {
		steps,
		now,
		heading = 'h3',
		children
	}: {
		steps: readonly { title: string; /** Under a step that is still to come. */ later?: string }[];
		/** The current step, from 1. One more than there are steps when all are done. */
		now: number;
		heading?: 'h3' | 'p';
		/** What the current step holds. */
		children: Snippet;
	} = $props();
</script>

<ol class="divide-border divide-y">
	{#each steps as step, index (index)}
		{@const n = index + 1}
		<li class="flex gap-3 py-4 first:pt-0 last:pb-0" aria-current={n === now ? 'step' : undefined}>
			<span
				class={[
					'flex size-7 shrink-0 items-center justify-center rounded-full border text-sm font-medium',
					n < now ? 'border-primary text-primary' : n === now ? 'border-primary bg-primary text-primary-foreground' : 'border-border text-muted-foreground'
				]}
			>
				{#if n < now}<Check class="size-4" aria-hidden="true" /><span class="sr-only">{t('steps_done')}</span>{:else}{n}{/if}
			</span>
			<div class="min-w-0 flex-1">
				<svelte:element this={heading} class={['mt-0.5 text-sm font-medium break-words', n !== now && 'text-muted-foreground']}>{step.title}</svelte:element>
				{#if n === now}{@render children()}{:else if n > now && step.later}<p class="text-muted-foreground text-sm">{step.later}</p>{/if}
			</div>
		</li>
	{/each}
</ol>
