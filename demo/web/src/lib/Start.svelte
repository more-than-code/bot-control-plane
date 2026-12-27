<script lang="ts">
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import Film from '$lib/Film.svelte';
	import { SIGNUP_URL } from '$lib/site';
	import HumanCheck from '$lib/HumanCheck.svelte';
	import { refusalText, takeSeat, type DemoState, type Ended } from '$lib/demo';

	/** The page before and after a seat: what the demo is, the human check, and the film when nobody can start now. */
	let { demo, ended, lostPlace, onseat }: { demo: DemoState; ended: Ended | null; lostPlace: boolean; onseat: () => Promise<void> } = $props();

	let token = $state<string | null>(null);
	let tries = $state(0);
	let starting = $state(false);
	let problem = $state('');
	const label = $derived(!demo.free ? 'Join the line' : ended ? 'Go again' : 'Start the demo');

	async function start() {
		if (!token || starting) return;
		starting = true;
		problem = '';
		try {
			await takeSeat(token);
			await onseat();
		} catch (error) {
			problem = refusalText(error);
			token = null;
			tries++; // a token works once: show a new check
		}
		starting = false;
	}

	const story = [
		'Deploy a small app to a real server and open it at its own address.',
		'Deploy version 2 and see the page change.',
		'Deploy a version that is broken, and watch Deploybot put the good one back.'
	];
</script>

<PageHeader
	title="Try Deploybot"
	subtitle="You get your own spot on a real server for 10 minutes. No account, nothing to install."
/>
{#if ended}
	<Notice tone="success">
		{ended === 'time' ? 'Your 10 minutes are up' : 'Your demo has ended'}, and the robots have cleared the room. Do the same on your own server:
	</Notice>
	<Button size="lg" class="max-sm:w-full" href={SIGNUP_URL}>Create your account</Button>
{/if}
{#if lostPlace}<Notice tone="warning" text="Your place in line is gone: your turn passed, or the demo restarted. Join again below." />{/if}
{#if demo.open}
	{#if !demo.free}
		<Notice tone="info" text="Full house! All rooms are taken right now. Join the line and we will hold the next one for you." />
	{/if}
	<div class="space-y-3">
		{#key tries}
			<HumanCheck siteKey={demo.site_key} onpass={(t) => (token = t)} />
		{/key}
		<Button size="lg" variant={ended ? 'outline' : 'default'} class="max-sm:w-full" disabled={!token || starting} onclick={start}>{starting ? 'One moment' : label}</Button>
	</div>
	{#if problem}<Notice tone="error" text={problem} />{/if}
{:else}
	<Notice tone="info" text="The demo is closed for now. Here is what it shows, as a film." />
{/if}
{#if !demo.open || !demo.free}<Film />{/if}
<section class="space-y-3">
	<h2 class="font-medium">What you can do</h2>
	<ol class="space-y-3">
		{#each story as step, i (step)}
			<li class="flex gap-3">
				<span class="bg-secondary flex size-6 shrink-0 items-center justify-center rounded-full text-sm font-medium" aria-hidden="true">{i + 1}</span>
				<span>{step}</span>
			</li>
		{/each}
	</ol>
</section>
