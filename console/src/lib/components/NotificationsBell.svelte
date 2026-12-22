<script lang="ts">
	import { goto } from '$app/navigation';
	import { onMount, untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { browserProblemAlerts } from '$lib/problem-alerts';
	import { NotificationsBell as KitBell } from '@more-than-code/product-kit-web/notifications-bell';
	import type { NotificationList } from '$lib/api-types';
	import { bellIcon, bellRows } from '$lib/bell-rows';
	import { t } from '$lib/i18n';
	import { bellLabel } from '$lib/notifications';
	import { timeZoneSource } from '$lib/time-zone';
	import {
		bellNeedAction,
		bellUnread,
		browserPoll,
		createBell,
		initialBellState,
		type BellState
	} from '$lib/notifications-bell';

	/**
	 * The header bell (spec-header-org-project-bell §3.2). It reads the console route after the page has loaded, again
	 * whenever the popover opens, and every 2 minutes while the tab is visible and the popover is closed
	 * (spec-bell-problems §3.3), so no page load waits on it. A problem that newly needs action is alerted once, and with
	 * desktop notifications on a hidden tab may read every 60 s (spec-console-live-updates §0). Opening marks nothing read. The dot is red while an unread open problem needs action. The
	 * behaviour is `$lib/notifications-bell.ts`; this component only holds its state. The view is the kit's
	 * `NotificationsBell` (a popover, below `sm` a bottom sheet where a row's title and detail wrap, spec-console-phone
	 * §3.1); `$lib/bell-rows.ts` builds its rows and icons.
	 */
	let {
		initial = null
	}: {
		/** A first value before the read (server render in tests). The layout passes none. */
		initial?: { list: NotificationList | null; failed: boolean } | null;
	} = $props();

	let bell = $state<BellState>(untrack(() => initialBellState(initial)));
	let open = $state(false);
	// New problems that need action: a toast, or a desktop notification while every tab is hidden ($lib/problem-alerts).
	const alerts = browserProblemAlerts({
		toast,
		// View and a notification click: the same path as a row click (mark read, go, refresh).
		openProblem: (key, href) => controller.openKey(key, href),
		goto: (href) => goto(href),
		openBell: () => {
			open = true;
			void controller.openChanged(true);
		}
	});
	const controller = createBell(
		{
			fetch: (input, init) => fetch(input, init),
			goto: (href) => goto(href),
			update: (next) => (bell = next),
			onLoaded: (previous, next, first) => void alerts.onLoaded(previous, next, first),
			onSignedOut: () => alerts.onSignedOut()
		},
		untrack(() => bell)
	);
	const zones = timeZoneSource();
	const unread = $derived(bellUnread(bell));
	const needAction = $derived(bellNeedAction(bell));
	const items = $derived(bell.list?.items ?? null);
	const rows = $derived(items ? bellRows(items, zones?.current) : null);

	/** A row click: mark it read, then go to its page (the kit has already closed the bell). */
	function openRow(key: string): void {
		const item = items?.find((i) => i.key === key);
		if (item) void controller.openItem(item, () => (open = false));
	}

	onMount(() => {
		void controller.start();
		const stopPoll = controller.poll(browserPoll(() => open, undefined, alerts.hiddenPoll));
		const stopSeen = alerts.watchSeen();
		return () => {
			stopPoll();
			stopSeen();
			alerts.dispose();
		};
	});
</script>

<KitBell
	{rows}
	bind:open
	onOpenChange={(next) => void controller.openChanged(next)}
	unread={unread ?? 0}
	label={() => bellLabel(unread, needAction)}
	loadError={bell.loadFailed ? t('bell_load_failed') : undefined}
	markError={bell.markFailed ? t('bell_mark_failed') : undefined}
	marking={bell.marking}
	onopen={(row) => openRow(row.key)}
	onmarkall={() => controller.markAll()}
>
	{#snippet icon(row)}
		{@const item = items?.find((i) => i.key === row.key)}
		{#if item}
			{@const Icon = bellIcon(item)}
			<Icon />
		{/if}
	{/snippet}
	{#snippet footer(where)}
		<a
			class={where === 'sheet'
				? 'text-primary flex min-h-12 items-center text-sm underline-offset-4 hover:underline'
				: 'text-primary text-sm underline-offset-4 hover:underline'}
			href="/whats-new"
			onclick={() => (open = false)}>{t('bell_all_changes')}</a
		>
	{/snippet}
</KitBell>
