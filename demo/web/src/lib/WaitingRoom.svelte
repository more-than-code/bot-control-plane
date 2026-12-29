<script lang="ts">
	import { onMount } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import Film from '$lib/Film.svelte';
	import { refusalKey, takeSeat, type Line } from '$lib/demo';
	import { t, type TextKey } from '$lib/i18n';
	import { aboutMinutes, LINE_MS, waitingLine, WAITING_LINES } from '$lib/waiting';

	/** The visitor's place in line, and the button that takes the seat when it is their turn. */
	let { line, offerLeft, onchange, onleave }: {
		line: Line;
		offerLeft: number;
		onchange: () => Promise<void>;
		onleave: () => Promise<void>;
	} = $props();

	const start = Math.floor(Math.random() * WAITING_LINES.length);
	let waited = $state(0);
	let taking = $state(false);
	let problem = $state<TextKey | null>(null);
	const turn = $derived(line.offer_seconds !== null);

	onMount(() => {
		const timer = setInterval(() => (waited += LINE_MS), LINE_MS);
		return () => clearInterval(timer);
	});

	async function take() {
		taking = true;
		problem = null;
		try {
			await takeSeat('');
		} catch (error) {
			problem = refusalKey(error);
		}
		await onchange();
		taking = false;
	}
</script>

<Card.Root>
	<Card.Header>
		<Card.Title><h2 aria-live="polite">{turn ? t('title_ready') : t('line_place', { place: line.place })}</h2></Card.Title>
		<Card.Description>
			{#if turn}
				<span class="tabular-nums">{t('line_hold', { seconds: Math.max(0, Math.ceil(offerLeft)) })}</span>
			{:else}
				{t('line_about', { count: aboutMinutes(line.about_seconds) })}
			{/if}
		</Card.Description>
	</Card.Header>
	<Card.Content class="space-y-4">
		{#if turn}
			<Button size="lg" class="max-sm:w-full" disabled={taking} onclick={take}>{taking ? t('line_opening') : t('start_button')}</Button>
		{:else}
			<!-- Jokes that change every few seconds: not read out. -->
			<div class="bg-secondary flex items-center gap-4 rounded-lg p-4 sm:gap-6 sm:p-6" aria-hidden="true">
				<img src="/brand/favicon.svg" alt="" class="size-14 shrink-0 motion-safe:animate-bounce motion-safe:[animation-duration:2s]" />
				<p class="flex min-h-21 items-center sm:min-h-14 text-xl font-medium sm:text-2xl">{t(waitingLine(start, waited))}</p>
			</div>
			<Button variant="outline" class="max-sm:w-full" onclick={onleave}>{t('line_leave')}</Button>
		{/if}
		{#if problem}<Notice tone="error" text={t(problem)} />{/if}
	</Card.Content>
</Card.Root>
{#if !turn}<Film />{/if}
