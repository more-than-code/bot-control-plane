<script lang="ts">
	import { beforeNavigate, invalidate } from '$app/navigation';
	import { apiCall, isSignedOut } from '$lib/api';
	import { countdown, DEMO_DATA, DEMO_REFRESH_MS, DEMO_WATCH_MS, demoActionText, demoMove, endUrl, lastMinutes, parseDemo, secondsLeft, type Demo } from '$lib/demo';
	import { demoChat } from '$lib/demo-chat.svelte';
	import { demoSeat } from '$lib/demo-seat.svelte';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { t } from '$lib/i18n';
	import { SIGNUP_URL } from '$lib/site-url';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { untrack } from 'svelte';

	/**
	 * The visitor's console in the public demo: the time left, the way to an account, End demo, and what the last action
	 * does, on every page. It also reads the visit and the project again every 10 seconds, keeps the visitor on their
	 * project and its server, and leaves when the visit ends.
	 * Stands in for Product Kit's strip until it exists (docs/spec-public-demo.md, Parts B and C).
	 */
	let { demo, projectIds }: { demo: Demo; projectIds: string[] } = $props();

	let current = $state.raw(untrack(() => demo));
	let left = $state(untrack(() => secondsLeft(demo, performance.now())));
	let ending = $state(false);
	const last = $derived(lastMinutes(left));
	const action = $derived(demoSeat.refused ? { text: t(demoSeat.refused), tone: 'error' as const } : demoActionText(demoSeat.view));

	function leave() {
		location.replace(endUrl(current, performance.now()));
	}

	async function readSeat() {
		if (!(await demoSeat.read())) leave();
	}

	$effect(() => {
		const timer = setInterval(() => {
			left = secondsLeft(current, performance.now());
			if (left === 0) leave();
		}, 1000);
		return () => clearInterval(timer);
	});

	$effect(() => {
		void readSeat();
		return startHostsRefresh({
			doc: document,
			ms: DEMO_REFRESH_MS,
			refresh: async () => {
				try {
					current = parseDemo(await apiCall(fetch, '/v1/me'), true, performance.now()) ?? current;
				} catch (err) {
					if (isSignedOut(err)) leave();
					return;
				}
				await Promise.all([readSeat(), invalidate(DEMO_DATA)]);
			}
		});
	});

	// While an action runs, wherever it began, or the assistant works, it is followed closely; when it ends, the page shows the result at once.
	$effect(() => {
		if (!demoSeat.busy && !demoChat.session?.busy) return;
		const stop = startHostsRefresh({ doc: document, ms: DEMO_WATCH_MS, refresh: readSeat });
		return () => {
			stop();
			void invalidate(DEMO_DATA);
		};
	});

	beforeNavigate((navigation) => {
		const move = demoMove(navigation.to, projectIds, current.hostId);
		if (move === 'stay') return;
		navigation.cancel();
		if (move === 'leave') leave();
	});
</script>

<div class="mb-4 grid gap-2" data-demo-strip>
	<Notice tone={last ? 'warning' : 'info'}>
		<!-- A screen reader hears the change at two minutes, not every second. -->
		<span class="sr-only">{last ? t('demo_last_minutes') : t('demo_strip')}</span>
		<span aria-hidden="true">{t('demo_strip')} <span class="tabular-nums">{t('demo_ends_in', { time: countdown(left) })}</span></span>
		<span class="flex flex-wrap items-center gap-x-4 gap-y-1">
			<a class="text-primary underline underline-offset-4 max-sm:flex max-sm:min-h-11 max-sm:items-center" href={SIGNUP_URL} target="_blank" rel="noopener">{t('demo_sign_up')}</a>
			<Button variant="outline" size="sm" aria-haspopup="dialog" onclick={() => (ending = true)}>{t('demo_end')}</Button>
		</span>
	</Notice>
	<div aria-live="polite" data-demo-action>
		{#if action}<Notice tone={action.tone} text={action.text} />{/if}
	</div>
</div>
<Confirm
	bind:open={ending}
	title={t('demo_end')}
	message={t('demo_end_confirm')}
	confirmLabel={t('demo_end')}
	cancelLabel={t('common_cancel')}
	destructive
	onconfirm={async () => {
		if (await demoSeat.end()) leave();
		else ending = false;
	}}
/>
