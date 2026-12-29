<script lang="ts">
	import { onMount } from 'svelte';
	import { replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { ErrorState, LoadingState } from '@more-than-code/product-kit-web/state';
	import Seat from '$lib/Seat.svelte';
	import Start from '$lib/Start.svelte';
	import WaitingRoom from '$lib/WaitingRoom.svelte';
	import { count, stepOfLink, stepsTaken } from '$lib/count';
	import { endDemo, endedOf, readState, refusalKey, type DemoState, type Ended } from '$lib/demo';
	import { t, type TextKey } from '$lib/i18n';

	const POLL_MS = 3000;
	// In line, a hidden tab keeps asking, or its place would be given up.
	const HIDDEN_POLL_MS = 15_000;

	let demo = $state<DemoState | null>(null);
	let problem = $state<TextKey | null>(null);
	let ended = $state<Ended | null>(null);
	let lostPlace = $state(false);
	let offerEndsAt = $state(0);
	let sawRecovery = $state(false);
	let endsAt = $state(0); // by this browser's clock
	let now = $state(Date.now());

	async function refresh() {
		try {
			const next = await readState();
			// The server ends a visit on time; this browser's clock may be a poll behind.
			if (demo?.seat && !next.seat) ended = endsAt - Date.now() < 2 * POLL_MS ? 'time' : 'early';
			if (demo?.line && !next.line && !next.seat) lostPlace = true;
			if (next.line) [ended, lostPlace, offerEndsAt] = [null, false, Date.now() + (next.line.offer_seconds ?? 0) * 1000];
			if (next.seat) {
				[ended, lostPlace] = [null, false];
				endsAt = Date.now() + next.seat.seconds_left * 1000;
				if (next.seat.action?.state === 'rolled_back') sawRecovery = true;
			} else sawRecovery = false;
			demo = next;
			stepsTaken(next).forEach(count);
			problem = null;
		} catch (error) {
			problem = refusalKey(error);
		}
	}

	async function end() {
		await endDemo().catch(() => {});
		await refresh();
		if (demo?.seat === null && ended) ended = 'early';
		lostPlace = false; // leaving the line is not losing the place
	}

	/** Counts a followed link that is a step, wherever on the page it is: a button, a notice or the assistant's answer. */
	function followed(event: MouseEvent) {
		const link = event.target instanceof Element ? event.target.closest('a') : null;
		const step = link && stepOfLink(link.href, location.origin);
		if (step) count(step);
	}

	/** Takes `ended` out of the address, so that a reload or a copied link does not say it again. */
	function forgetEnded() {
		if (!page.url.searchParams.has('ended')) return;
		const rest = new URL(page.url);
		rest.searchParams.delete('ended');
		replaceState(rest, page.state);
	}

	onMount(() => {
		count('/demo.deploybot.dev');
		ended = endedOf(page.url.searchParams);
		let stopped = false;
		let timer: ReturnType<typeof setTimeout>;
		const poll = async () => {
			if (!document.hidden || demo?.line) await refresh();
			if (!stopped) timer = setTimeout(poll, document.hidden && demo?.line ? HIDDEN_POLL_MS : POLL_MS);
		};
		void poll().then(forgetEnded);
		const tick = setInterval(() => (now = Date.now()), 1000);
		const shown = () => void (document.hidden || refresh());
		document.addEventListener('visibilitychange', shown);
		return () => {
			stopped = true;
			clearTimeout(timer);
			clearInterval(tick);
			document.removeEventListener('visibilitychange', shown);
		};
	});
</script>

<svelte:document onclick={followed} />

<!-- A hidden tab shows the place in line, and that it is their turn, in its title. -->
<svelte:head><title>{!demo?.line ? t('title') : demo.line.offer_seconds !== null ? t('title_ready') : t('title_line', { place: demo.line.place })}</title></svelte:head>

<PageBody width={demo?.seat ? 'wide' : 'page'} class="space-y-6">
	{#if problem}<ErrorState message={t(problem)} onretry={refresh} />{/if}
	{#if demo?.seat}
		<Seat seat={demo.seat} host={demo.host} chat={demo.chat} secondsLeft={(endsAt - now) / 1000} {sawRecovery} onchange={refresh} onend={end} />
	{:else if demo?.line}
		<WaitingRoom line={demo.line} offerLeft={(offerEndsAt - now) / 1000} onchange={refresh} onleave={end} />
	{:else if demo}
		<Start {demo} {ended} {lostPlace} onseat={refresh} />
	{:else if !problem}
		<LoadingState />
	{/if}
</PageBody>
