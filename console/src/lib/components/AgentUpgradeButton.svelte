<script lang="ts">
	import CircleArrowUp from '@lucide/svelte/icons/circle-arrow-up';
	import { onDestroy, untrack } from 'svelte';
	import { goto, invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { readNewestUpgrade, requestAgentUpgrade } from '$lib/actions/agent-upgrade';
	import { browserEvent } from '$lib/browser-event';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { toastAgentUpgraded } from '$lib/success-toast';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import * as AlertDialog from '@more-than-code/product-kit-web/alert-dialog';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import type { AgentUpgrade } from '$lib/api-types';
	import { UPGRADE_POLL_MS, isTargetUpgrade, upgradeNotStartedText, upgradeOutcomeText, upgradePollNext, type UpgradeTarget } from '$lib/agent-upgrade';

	// The Upgrade action of the "Update available" badge (api-v1 v1.48): a confirm dialog, then a running note
	// polled from the API's upgrade history until the host reports back, then the outcome in plain words.
	let {
		hostId,
		hostName,
		from,
		latest,
		running = false,
		runningId = null,
		compact = false
	}: {
		hostId: string;
		hostName: string;
		from: string | null;
		latest: string;
		/** An upgrade is already running (from the host read): start polling instead of offering the button. */
		running?: boolean;
		/** The running upgrade's id (from the host read): the poll follows only that row. */
		runningId?: string | null;
		/** In a table row: an icon-only RowAction trigger. */
		compact?: boolean;
	} = $props();

	let open = $state(false);
	let busy = $state(false);
	// Set from the first render, so the server render already shows the running note.
	let polling = $state(untrack(() => running));
	let error = $state<string | null>(null);
	let outcome = $state<AgentUpgrade | null>(null);
	let notStarted = $state(false);
	let timer: ReturnType<typeof setTimeout> | null = null;
	let pollStarted = 0;
	let target: UpgradeTarget = { upgradeId: null, clickedMs: 0 };

	/** The API on the page's own origin, as the page's shared code sees it. */
	function apiEvent() {
		return browserEvent({ url: page.url, params: { id: hostId }, data: page.data });
	}

	async function poll() {
		const row = await readNewestUpgrade(apiEvent(), hostId);
		const step = upgradePollNext(row, target, pollStarted, Date.now());
		if (step === 'wait') {
			timer = setTimeout(poll, UPGRADE_POLL_MS);
			return;
		}
		timer = null;
		polling = false;
		if (step === 'not-started') notStarted = true;
		else if (row && isTargetUpgrade(row, target)) outcome = row;
		if (outcome?.state === 'succeeded') toastAgentUpgraded(hostName, upgradeOutcomeText(outcome));
		await invalidateAll();
	}

	function startPolling(follow: UpgradeTarget) {
		if (timer) return;
		target = follow;
		polling = true;
		pollStarted = Date.now();
		timer = setTimeout(poll, UPGRADE_POLL_MS);
	}

	$effect(() => {
		if (running) startPolling({ upgradeId: runningId, clickedMs: Date.now() });
	});

	onDestroy(() => {
		if (timer) clearTimeout(timer);
	});

	async function confirm() {
		busy = true;
		error = null;
		outcome = null;
		notStarted = false;
		const clickedMs = Date.now();
		try {
			const answer = await requestAgentUpgrade(apiEvent(), hostId, latest);
			if ('signin' in answer) {
				await goto(answer.signin);
				return;
			}
			if (!answer.follow) {
				error = answer.message;
				return;
			}
			open = false;
			startPolling({ upgradeId: answer.upgradeId, clickedMs });
		} finally {
			busy = false;
		}
	}

	const message = $derived(
		from ? t('upgrade_confirm_from', { host: hostName, version: latest, from }) : t('upgrade_confirm', { host: hostName, version: latest })
	);
</script>

{#if polling}
	<span class="text-muted-foreground text-sm" role="status">{t('upgrade_running', { version: latest })}</span>
{:else}
	<AlertDialog.Root bind:open>
		{#if compact}
			<RowAction label={t('upgrade_row', { host: hostName })} icon={CircleArrowUp}>
				{#snippet trigger(props)}
					<AlertDialog.Trigger {...props}>
						<CircleArrowUp class="size-4" />
					</AlertDialog.Trigger>
				{/snippet}
			</RowAction>
		{:else}
			<AlertDialog.Trigger class={buttonVariants({ variant: 'outline', size: 'sm' })}>
				<CircleArrowUp class="size-4" />
				{t('upgrade_action')}
			</AlertDialog.Trigger>
		{/if}
		<AlertDialog.Content>
			<AlertDialog.Header>
				<AlertDialog.Title>{t('upgrade_title', { host: hostName })}</AlertDialog.Title>
				<AlertDialog.Description>{message}</AlertDialog.Description>
			</AlertDialog.Header>
			{#if error}
				<p class="text-destructive text-sm" role="alert"><MessageText text={error} /></p>
			{/if}
			<AlertDialog.Footer>
				<AlertDialog.Cancel type="button" disabled={busy}>{t('common_cancel')}</AlertDialog.Cancel>
				<Button type="button" disabled={busy} onclick={confirm}>{busy ? t('upgrade_starting') : t('upgrade_to', { version: latest })}</Button>
			</AlertDialog.Footer>
		</AlertDialog.Content>
	</AlertDialog.Root>
{/if}
{#if outcome && !polling}
	<span class={outcome.state === 'succeeded' ? 'text-status-up text-sm' : 'text-destructive text-sm'} role="status">{upgradeOutcomeText(outcome)}</span>
{:else if notStarted && !polling}
	<span class="text-destructive text-sm" role="status">{upgradeNotStartedText(hostName)}</span>
{/if}
