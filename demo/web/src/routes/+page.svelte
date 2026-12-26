<script lang="ts">
	import { onMount } from 'svelte';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { ErrorState, LoadingState } from '@more-than-code/product-kit-web/state';
	import Seat from '$lib/Seat.svelte';
	import Start from '$lib/Start.svelte';
	import { endDemo, readState, refusalText, type DemoState } from '$lib/demo';

	const POLL_MS = 3000;

	let demo = $state<DemoState | null>(null);
	let problem = $state('');
	let ended = $state(false);
	let sawRecovery = $state(false);
	let endsAt = $state(0); // by this browser's clock
	let now = $state(Date.now());

	async function refresh() {
		try {
			const next = await readState();
			if (demo?.seat && !next.seat) ended = true;
			if (next.seat) {
				ended = false;
				endsAt = Date.now() + next.seat.seconds_left * 1000;
				if (next.seat.action?.state === 'rolled_back') sawRecovery = true;
			} else sawRecovery = false;
			demo = next;
			problem = '';
		} catch (error) {
			problem = refusalText(error);
		}
	}

	async function end() {
		await endDemo().catch(() => {});
		await refresh();
	}

	onMount(() => {
		let stopped = false;
		let timer: ReturnType<typeof setTimeout>;
		const poll = async () => {
			if (!document.hidden) await refresh();
			if (!stopped) timer = setTimeout(poll, POLL_MS);
		};
		void poll();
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

<PageBody width={demo?.seat ? 'wide' : 'page'} class="space-y-6">
	{#if problem}<ErrorState message={problem} onretry={refresh} />{/if}
	{#if demo?.seat}
		<Seat seat={demo.seat} secondsLeft={(endsAt - now) / 1000} {sawRecovery} onchange={refresh} onend={end} />
	{:else if demo}
		<Start {demo} {ended} onseat={refresh} />
	{:else if !problem}
		<LoadingState />
	{/if}
</PageBody>
