<script lang="ts">
	import { Button } from '@more-than-code/product-kit-web/button';
	import { HumanCheck } from '@more-than-code/product-kit-web/human-check';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import Film from '$lib/Film.svelte';
	import { runsOn } from '$lib/server';
	import { SIGNUP_URL } from '$lib/site';
	import { refusalKey, takeSeat, type DemoState, type Ended } from '$lib/demo';
	import { i18n, t, type TextKey } from '$lib/i18n';

	/** The page before and after a seat: what the demo is, the human check, and the film when nobody can start now. */
	let { demo, ended, lostPlace, onseat }: { demo: DemoState; ended: Ended | null; lostPlace: boolean; onseat: () => Promise<void> } = $props();

	let token = $state<string | null>(null);
	let tries = $state(0);
	let starting = $state(false);
	let checkMissing = $state(false);
	let problem = $state<TextKey | null>(null);
	const server = $derived(runsOn(demo.host, t, i18n.locale));
	const label = $derived(t(!demo.free ? 'start_join' : ended ? 'start_again' : 'start_button'));

	function passed(value: string | null) {
		token = value;
		checkMissing = false;
	}

	async function start() {
		if (!token || starting) return;
		starting = true;
		problem = null;
		try {
			await takeSeat(token);
			await onseat();
		} catch (error) {
			problem = refusalKey(error);
			token = null;
			tries++; // a token works once: show a new check
		}
		starting = false;
	}

	const story = ['start_story_deploy', 'start_story_change', 'start_story_recover'] as const;
</script>

<PageHeader title={t('title')} subtitle={t('start_subtitle')} />
{#if server}<p class="text-muted-foreground text-sm">{server}</p>{/if}
{#if ended}
	<Notice tone="success" text={t(ended === 'time' ? 'start_ended_time' : 'start_ended_early')} />
	<Button size="lg" class="max-sm:w-full" href={SIGNUP_URL}>{t('sign_up')}</Button>
{/if}
{#if lostPlace}<Notice tone="warning" text={t('start_lost_place')} />{/if}
{#if demo.open}
	{#if !demo.free}
		<Notice tone="info" text={t('start_full')} />
	{/if}
	<div class="space-y-3">
		<!-- Anew after each try, and in the language chosen meanwhile. -->
		{#key `${tries} ${i18n.locale}`}
			<HumanCheck siteKey={demo.site_key} action="demo" onpass={passed} onfail={() => (checkMissing = true)} class="max-w-sm" />
		{/key}
		{#if checkMissing}<Notice tone="error" text={t('start_check_missing')} />{/if}
		<Button size="lg" variant={ended ? 'outline' : 'default'} class="max-sm:w-full" disabled={!token || starting} onclick={start}>{starting ? t('start_moment') : label}</Button>
	</div>
	{#if problem}<Notice tone="error" text={t(problem)} />{/if}
{:else}
	<Notice tone="info" text={t('start_closed')} />
{/if}
{#if !demo.open || !demo.free}<Film />{/if}
<section class="space-y-3">
	<h2 class="font-medium">{t('start_story')}</h2>
	<ol class="space-y-3">
		{#each story as step, i (step)}
			<li class="flex gap-3">
				<span class="bg-secondary flex size-6 shrink-0 items-center justify-center rounded-full text-sm font-medium" aria-hidden="true">{i + 1}</span>
				<span>{t(step)}</span>
			</li>
		{/each}
	</ol>
</section>
