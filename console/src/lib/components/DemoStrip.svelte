<script lang="ts">
	import { beforeNavigate, invalidate } from '$app/navigation';
	import { apiCall, isSignedOut } from '$lib/api';
	import { countdown, DEMO_DATA, DEMO_REFRESH_MS, demoMove, lastMinutes, parseDemo, secondsLeft, type Demo } from '$lib/demo';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { t } from '$lib/i18n';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { untrack } from 'svelte';

	/**
	 * The visitor's console in the public demo: the time left with the way back, on every page. It also reads the visit
	 * and the project again every 10 seconds, keeps the visitor on their project, and leaves when the visit ends.
	 * Stands in for Product Kit's strip until it exists (docs/spec-public-demo.md, Part B).
	 */
	let { demo, projectIds }: { demo: Demo; projectIds: string[] } = $props();

	let current = $state.raw(untrack(() => demo));
	let left = $state(untrack(() => secondsLeft(demo, performance.now())));
	const last = $derived(lastMinutes(left));

	function leave() {
		location.replace(current.backUrl);
	}

	$effect(() => {
		const timer = setInterval(() => {
			left = secondsLeft(current, performance.now());
			if (left === 0) leave();
		}, 1000);
		return () => clearInterval(timer);
	});

	$effect(() =>
		startHostsRefresh({
			doc: document,
			ms: DEMO_REFRESH_MS,
			refresh: async () => {
				try {
					current = parseDemo(await apiCall(fetch, '/v1/me'), true, performance.now()) ?? current;
				} catch (err) {
					if (isSignedOut(err)) leave();
					return;
				}
				await invalidate(DEMO_DATA);
			}
		})
	);

	beforeNavigate((navigation) => {
		const move = demoMove(navigation.to, projectIds);
		if (move === 'stay') return;
		navigation.cancel();
		if (move === 'leave') leave();
	});
</script>

<div class="mb-4" data-demo-strip>
	<Notice tone={last ? 'warning' : 'info'}>
		<!-- A screen reader hears the change at two minutes, not every second. -->
		<span class="sr-only">{last ? t('demo_last_minutes') : t('demo_view_only')}</span>
		<span aria-hidden="true">{t('demo_view_only')} <span class="tabular-nums">{t('demo_ends_in', { time: countdown(left) })}</span></span>
		<a class="text-primary underline underline-offset-4 max-sm:flex max-sm:min-h-11 max-sm:items-center" href={current.backUrl} data-sveltekit-reload>{t('demo_back')}</a>
	</Notice>
</div>
