<script lang="ts">
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import { randomUuid } from '$lib/uuid';
	import { browser } from '$app/environment';
	import { enhance } from '$lib/forms';
	import type { SubmitFunction } from '@sveltejs/kit';
	import Loader2 from '@lucide/svelte/icons/loader-2';
	import { tick, untrack, type Snippet } from 'svelte';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { t, textLang, textParts } from '$lib/i18n';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Sheet from '@more-than-code/product-kit-web/sheet';
	import type { Host, ImageDeploy, ImageEntry } from '$lib/api-types';
	import { imageEnvHashNote, imageFilesBlockReason, imageHealthPolicyBlockReason, imageHostBlockReason, imageLoggingBlockReason, imageNetworksBlockReason, hasRunningConflict, isCatalogHost, policyAddProjectHref, projectListedBlockReason, reuseIdempotencyKey } from '$lib/catalog';
	import { blockInFlightSubmit, deployProgressNote, flightFocusTarget, flightLabel } from '$lib/catalog-flight';
	import {
		applyHistoryResponse,
		healthPolicyRule,
		historyAfterSwitch,
		historyFetch,
		historyNotice,
		imagePortText,
		isDefaultHealthPolicy,
		nextHistory,
		nextIdempotencyKey,
		nextRollbackKey,
		finishedOutcome,
		historyPollDelay,
		localConflictMessage,
		rollbackChoices,
		runningRow,
		shortDigest
	} from '$lib/image-spec';
	import { formatClock } from '$lib/format';
	import { timeZoneSource } from '$lib/time-zone';
	import type { DeployLogState, ImageDeployState } from '$lib/project-action';
	import { canShowLog, deployLogNote, outcomeText } from '$lib/deploy-log';
	import { serviceLogsHref } from '$lib/service-label';
	import { onPlainClick } from '$lib/url';
	import FlightStatus from './FlightStatus.svelte';
	import ReadinessList from './ReadinessList.svelte';

	let {
		entry,
		hosts,
		deployAction,
		rollbackAction,
		removeAction,
		confirmAction,
		historyAction,
		logAction,
		logRequest = null,
		result = null,
		active = true,
		historyInFlight = false,
		inFlight = null,
		flightDigest = null,
		onBusy,
		cancel,
		projectId = null,
		projectSlug = null,
		onViewLogs,
		onOpenEntry
	}: {
		entry: ImageEntry;
		hosts: Host[];
		deployAction: string;
		rollbackAction: string;
		removeAction: string;
		confirmAction: string;
		historyAction: string;
		/** Reads one stored deploy and its log for the Deploy log view (api-v1 v1.67). */
		logAction: string;
		/** Open on this deploy's log (a `catalog.deploy` link); a new `n` asks again. */
		logRequest?: { hostId: string; deployId: string; n: number } | null;
		result?: ImageDeployState | null;
		active?: boolean;
		/** Initial history fetch. The drawer leaves this false; the effect sets it when the request starts. */
		historyInFlight?: boolean;
		/** Renders Deploy or Rollback in flight without a browser submit. */
		inFlight?: 'deploy' | 'rollback' | null;
		/** Rollback target shown as in flight when `inFlight` is `rollback`. */
		flightDigest?: string | null;
		onBusy?: (busy: boolean) => void;
		cancel?: Snippet;
		/** A finished deploy or rollback on a host links to that copy on this tab, with its logs open. */
		projectId?: string | null;
		/** For the shared-network hint: an org admin's host view lists each network's member slugs. */
		projectSlug?: string | null;
		/** The link was clicked: the drawer closes while the page navigates. */
		onViewLogs?: () => void;
		/** Opens the entry's Edit drawer (a readiness fix for its private secrets). */
		onOpenEntry?: () => void;
	} = $props();

	const eligible = $derived(hosts.filter((host) => isCatalogHost(host)));
	const waitSec = $derived(entry.spec.kind === 'job' ? entry.spec.timeout_sec : entry.spec.healthy_after_sec);
	const actionLabel = $derived(t(entry.spec.kind === 'job' ? 'deploy_run_job' : 'deploy_action'));
	// The Deploy button sits in the pinned footer, outside the form, because History's rollback forms come between.
	const formIds = $props.id();
	const deployFormId = `${formIds}-deploy`;

	function firstHost(): string {
		return eligible[0]?.id ?? '';
	}

	let hostId = $state(untrack(() => result?.hostId || firstHost()));
	let force = $state(false);
	let history = $state<ImageDeploy[]>(untrack(() => (result?.history == null ? [] : [...result.history])));
	let historyReady = $state(untrack(() => result?.history != null));
	let historyPending = $state(untrack(() => historyInFlight));
	let historyError = $state<string | null>(null);
	let historyListedFor = $state(untrack(() => (result?.history != null ? (result.hostId ?? '') : '')));
	let seen = $state<string | null>(untrack(() => result?.resultId ?? null));
	let deployKey = $state('');
	let confirmKey = $state('');
	let removeKey = $state('');
	let deployRequest = $state<{ hostId: string; force: boolean; key: string } | null>(null);
	let rollbackRequest = $state<Record<string, { hostId: string; key: string }>>({});
	let submitting = $state(false);
	let flightAction = $state<'deploy' | 'rollback' | null>(null);
	let rollingDigest = $state<string | null>(null);
	let historyForm = $state<HTMLFormElement | null>(null);
	let historyHost = $state('');
	let deploySubmitEl = $state<HTMLButtonElement | null>(null);
	let noticeEl = $state<HTMLDivElement | null>(null);
	// Plain values so recording them does not rerun the focus effect.
	let previousFlight: 'deploy' | 'rollback' | null = null;
	let previousDigest: string | null = null;
	const rollbackButtons = new Map<string, HTMLButtonElement>();

	const selectedHost = $derived(eligible.find((host) => host.id === hostId) ?? null);
	const hostLabel = $derived(selectedHost?.name ?? '');
	const containerBlocked = $derived(selectedHost != null && imageHostBlockReason(selectedHost) != null);
	const filesBlocked = $derived(selectedHost != null && imageFilesBlockReason(selectedHost, entry.spec.files.length > 0) != null);
	const loggingBlocked = $derived(selectedHost != null && imageLoggingBlockReason(selectedHost, entry.spec.logging != null) != null);
	const hasHealthPolicy = $derived(entry.spec.kind === 'service' && !isDefaultHealthPolicy(entry.spec.health_policy));
	const healthPolicyBlocked = $derived(selectedHost != null && imageHealthPolicyBlockReason(selectedHost, hasHealthPolicy) != null);
	const projectBlocked = $derived(selectedHost != null && projectListedBlockReason(selectedHost) != null);
	const networksBlocked = $derived(selectedHost != null && imageNetworksBlockReason(selectedHost, entry.spec.networks, projectSlug) != null);
	/** Any host reason refuses Deploy for the chosen host; the button is then described by the reasons list. */
	const deployBlocked = $derived(containerBlocked || filesBlocked || loggingBlocked || healthPolicyBlocked || projectBlocked || networksBlocked);

	/** The reasons a Roll back button is disabled for the chosen host, for its aria-describedby. */
	function rollbackBlockedBy(rollingThis: boolean): string | undefined {
		if (rollingThis) return undefined;
		const ids = [
			...(healthPolicyBlocked ? [`rollback-${entry.name}-blocked`] : []),
			...(projectBlocked ? [`rollback-${entry.name}-project`] : []),
			...(networksBlocked ? [`rollback-${entry.name}-networks`] : [])
		];
		return ids.length > 0 ? ids.join(' ') : undefined;
	}
	const notice = $derived(historyNotice({ hostCount: eligible.length, pending: historyPending, ready: historyReady, count: history.length }));
	const targets = $derived(entry.spec.kind === 'job' ? [] : rollbackChoices(history));
	const digest = $derived(shortDigest(result?.outcome?.digest ?? result?.status?.digest));
	const portLine = $derived(entry.spec.ports.map((port) => imagePortText(port)).join(', '));
	const publishesPublic = $derived(entry.spec.ports.some((port) => port.public));
	const publishesPrivate = $derived(entry.spec.ports.some((port) => port.private));
	const activeFlight = $derived(inFlight ?? (submitting ? flightAction : null));
	const busy = $derived(activeFlight != null);
	// Only a finished deploy or rollback has an `outcome`; remove and a pending confirmation get no link.
	const logsHref = $derived(
		projectId && result?.hostId && result.outcome != null && result.confirmation == null
			? serviceLogsHref(projectId, result.hostId, entry.name)
			: null
	);
	const shownDigest = $derived(activeFlight === 'rollback' ? (rollingDigest ?? flightDigest) : null);
	const zones = timeZoneSource();
	// A running-operation conflict (api-v1 v1.42) names its times in UTC; show them in the viewer's zone.
	// Still running and a running-operation conflict are informational (role=status). They clear
	// once History shows the operation finished, or no longer lists a running row for that host.
	let clearedFor = $state<string | null>(null);
	const infoNotice = $derived(result?.message != null && (result.stillRunning === true || hasRunningConflict({ imageDeploy: result })));
	const noticeCleared = $derived(infoNotice && clearedFor != null && clearedFor === (result?.resultId ?? null));
	const noticeText = $derived(
		result?.message && !noticeCleared ? localConflictMessage(result.message, result.conflict ?? null, zones?.current) : null
	);
	// The Deploy log view (api-v1 v1.67): one History row's stored reason and log, in place of the list.
	let logForm = $state<HTMLFormElement | null>(null);
	let logDeployId = $state('');
	let logHost = $state('');
	let logView = $state<DeployLogState | null>(null);
	let logPending = $state(false);
	let logBackEl = $state<HTMLButtonElement | null>(null);
	/** "That deploy was not found." over the History list (an unknown or stale `catalog.deploy` link). */
	let logMissing = $state(false);
	const logOpen = $derived(logPending || logView != null);

	async function showLog(id: string) {
		logDeployId = id;
		logHost = hostId;
		logView = null;
		logMissing = false;
		logPending = true;
		await tick();
		logForm?.requestSubmit();
	}

	function closeLog() {
		logView = null;
		logMissing = false;
		logPending = false;
		logDeployId = '';
	}

	let logRequestSeen = untrack(() => 0);
	$effect(() => {
		const request = logRequest;
		if (!browser || request == null || request.n === logRequestSeen || logForm == null) return;
		logRequestSeen = request.n;
		untrack(() => {
			if (eligible.some((host) => host.id === request.hostId)) hostId = request.hostId;
			void showLog(request.deployId);
		});
	});
	// Another host shows its own History.
	$effect(() => {
		if (hostId !== logHost) untrack(closeLog);
	});
	$effect(() => {
		if (browser && logView != null) logBackEl?.focus();
	});

	/** Said once when a running row in History finishes; the row itself is not a live region. */
	let finishedNote = $state('');

	$effect(() => {
		onBusy?.(busy);
	});

	$effect(() => {
		const flying = activeFlight;
		const digestNow = shownDigest;
		const ended = previousFlight;
		const endedDigest = previousDigest;
		const hasNotice = Boolean(result?.message);
		previousFlight = flying;
		previousDigest = digestNow;
		if (!browser || ended == null || flying != null) return;
		if (flightFocusTarget(hasNotice) === 'notice' && noticeEl != null) {
			noticeEl.focus();
			return;
		}
		const rollbackEl = ended === 'rollback' && endedDigest != null ? rollbackButtons.get(endedDigest) : null;
		(rollbackEl ?? deploySubmitEl)?.focus();
	});

	$effect(() => {
		const id = result?.resultId ?? null;
		if (id == null || id === untrack(() => seen)) return;
		seen = id;
		const incoming = result?.history ?? null;
		history = nextHistory(untrack(() => history), incoming);
		if (incoming != null) {
			historyReady = true;
			historyError = null;
			historyPending = false;
			if (result?.hostId) historyListedFor = result.hostId;
		}
		if (result?.hostId) hostId = result.hostId;
	});

	$effect(() => {
		if (!browser || !active) {
			historyHost = '';
			return;
		}
		const step = historyFetch(hostId, historyHost, historyForm != null);
		if (!step.submit || historyForm == null) return;
		const next = historyAfterSwitch(historyListedFor, hostId, {
			history,
			ready: historyReady,
			pending: false,
			error: historyError
		});
		if (next.switched) {
			history = [...next.history];
			historyReady = next.ready;
			historyError = next.error;
		}
		historyPending = step.pending;
		historyHost = hostId;
		historyForm.requestSubmit();
	});

	// While History lists a running deploy, rollback or remove (api-v1 v1.42), read it again every 10 s
	// until a read no longer lists the row, or two minutes past its ends_by by the local clock. A new
	// list reruns this; closing the drawer stops it.
	$effect(() => {
		if (!browser || !active) return;
		const delay = historyPollDelay(history, Date.now());
		if (delay == null) return;
		const timer = setTimeout(() => {
			if (!historyPending) historyForm?.requestSubmit();
		}, delay);
		return () => clearTimeout(timer);
	});

	$effect(() => {
		if (!browser) return;
		if (deployKey === '') deployKey = randomUuid();
		if (confirmKey === '') confirmKey = randomUuid();
		if (removeKey === '') removeKey = randomUuid();
	});

	function freshKey(): string {
		return randomUuid();
	}

	function failureData(actionResult: { type: string; data?: unknown }): unknown {
		return actionResult.type === 'failure' ? actionResult.data : undefined;
	}

	// A running-operation conflict started nothing and the API did not store it under the key
	// (api-v1 v1.42 item 2): every action, Remove included, retries with a fresh key.
	let rotatedFor: string | null = null;
	$effect(() => {
		if (!browser || !result?.conflict || rotatedFor === result.resultId) return;
		rotatedFor = result.resultId;
		deployKey = freshKey();
		deployRequest = null;
		confirmKey = freshKey();
		removeKey = freshKey();
		rollbackRequest = {};
	});

	function rememberRollback(node: HTMLElement, digestValue: string) {
		const button = node.querySelector('button');
		if (!(button instanceof HTMLButtonElement)) return;
		rollbackButtons.set(digestValue, button);
		return {
			destroy() {
				if (rollbackButtons.get(digestValue) === button) rollbackButtons.delete(digestValue);
			}
		};
	}

	const deployEnhance: SubmitFunction = ({ formData, cancel }) => {
		if (blockInFlightSubmit(submitting || busy)) {
			cancel();
			return async () => {};
		}
		flightAction = 'deploy';
		submitting = true;
		const key = nextIdempotencyKey(deployRequest, { hostId, force }, freshKey());
		deployKey = key;
		deployRequest = { hostId, force, key };
		formData.set('idempotency_key', key);
		return async ({ result: actionResult, update }) => {
			try {
				await update({ reset: false });
			} finally {
				submitting = false;
				flightAction = null;
				if (!reuseIdempotencyKey(actionResult.type, failureData(actionResult))) {
					deployKey = freshKey();
					deployRequest = null;
				}
			}
		};
	};

	function rollbackEnhance(digestValue: string): SubmitFunction {
		return ({ formData, cancel }) => {
			if (blockInFlightSubmit(submitting || busy)) {
				cancel();
				return async () => {};
			}
			flightAction = 'rollback';
			rollingDigest = digestValue;
			submitting = true;
			const key = nextRollbackKey(rollbackRequest[digestValue] ?? null, hostId, freshKey());
			rollbackRequest = { ...rollbackRequest, [digestValue]: { hostId, key } };
			formData.set('idempotency_key', key);
			return async ({ result: actionResult, update }) => {
				try {
					await update({ reset: false });
				} finally {
					submitting = false;
					flightAction = null;
					rollingDigest = null;
					if (!reuseIdempotencyKey(actionResult.type, failureData(actionResult))) {
						const next = { ...rollbackRequest };
						delete next[digestValue];
						rollbackRequest = next;
					}
				}
			};
		};
	}

	// The confirm body is only the idempotency key, so a host change does not rotate it.
	const confirmEnhance: SubmitFunction = ({ formData, cancel }) => {
		if (blockInFlightSubmit(submitting)) {
			cancel();
			return async () => {};
		}
		submitting = true;
		if (confirmKey === '') confirmKey = freshKey();
		formData.set('idempotency_key', confirmKey);
		return async ({ result: actionResult, update }) => {
			try {
				await update({ reset: false });
			} finally {
				submitting = false;
				if (!reuseIdempotencyKey(actionResult.type, failureData(actionResult))) confirmKey = freshKey();
			}
		};
	};

	function takeHistory(data: Record<string, unknown> | null | undefined, ticket: string | null, requestedHost: string) {
		if ((result?.resultId ?? null) !== ticket) return;
		const deploy = data?.imageDeploy as ImageDeployState | undefined;
		const next = applyHistoryResponse(
			{ history, ready: historyReady, pending: historyPending, error: historyError, listedHost: historyListedFor },
			hostId,
			requestedHost,
			deploy?.hostId ?? null,
			deploy?.history ?? null,
			deploy?.message ?? null
		);
		const ended = finishedOutcome(history, next.history);
		if (ended != null) finishedNote = t('deploy_finished', { name: entry.name, outcome: outcomeText(ended) });
		// A refresh after this result that shows the operation finished, or no running row for the
		// result's host, clears the still-running or running-conflict notice.
		if (ended != null || (next.ready && next.listedHost === result?.hostId && runningRow(next.history) == null)) {
			clearedFor = result?.resultId ?? null;
		}
		history = [...next.history];
		historyReady = next.ready;
		historyPending = next.pending;
		historyError = next.error;
		historyListedFor = next.listedHost;
	}
</script>

<form
	bind:this={historyForm}
	method="POST"
	action={historyAction}
	class="hidden"
	use:enhance={() => {
		const ticket = result?.resultId ?? null;
		const requestedHost = hostId;
		return async ({ result: actionResult }) => {
			if (actionResult.type !== 'success' && actionResult.type !== 'failure') return;
			takeHistory(actionResult.data as Record<string, unknown>, ticket, requestedHost);
		};
	}}
>
	<Input type="hidden" name="name" value={entry.name} />
	<Input type="hidden" name="host_id" value={hostId} />
	<Input type="hidden" name="workload" value={entry.spec.kind} />
	<Input type="hidden" name="wait_sec" value={String(waitSec)} />
</form>

<form
	bind:this={logForm}
	method="POST"
	action={logAction}
	class="hidden"
	use:enhance={() => {
		const requested = logDeployId;
		return async ({ result: actionResult }) => {
			if (actionResult.type !== 'success' && actionResult.type !== 'failure') return;
			const data = actionResult.data as { deployLog?: DeployLogState } | undefined;
			// A late answer for a log that was closed or replaced is dropped.
			if (requested !== logDeployId || !logPending) return;
			logPending = false;
			if (data?.deployLog?.missing) {
				logMissing = true;
				logDeployId = '';
				return;
			}
			logView = data?.deployLog ?? { deployId: requested, hostId: logHost, deploy: null, lines: null, message: t('deploy_log_failed') };
		};
	}}
>
	<Input type="hidden" name="name" value={entry.name} />
	<Input type="hidden" name="host_id" value={logHost} />
	<Input type="hidden" name="deploy_id" value={logDeployId} />
</form>

<!-- Body and footer share one column, so the footer sits right under the body like the other drawers. -->
<div class="flex min-h-0 flex-1 flex-col">
	<div class="flex min-h-0 flex-1 flex-col overflow-y-auto scroll-py-4 px-4 pb-4" data-slot="deploy-body">
		<form
			id={deployFormId}
			method="POST"
			action={deployAction}
			class="flex shrink-0 flex-col gap-3"
			use:enhance={deployEnhance}
		>
			<Input type="hidden" name="name" value={entry.name} />
			<Input type="hidden" name="workload" value={entry.spec.kind} />
			<Input type="hidden" name="wait_sec" value={String(waitSec)} />
			<Input type="hidden" name="idempotency_key" value={deployKey} />
			<div class="grid min-w-0 gap-1.5">
				<Label id="deploy-{entry.name}-host">{t('catalog_host')}</Label>
				<div role="radiogroup" aria-labelledby="deploy-{entry.name}-host" class="grid min-w-0 gap-1">
					{#each eligible as host (host.id)}
						<Button
							type="button"
							role="radio"
							variant={hostId === host.id ? 'secondary' : 'outline'}
							aria-checked={hostId === host.id}
							class="h-auto w-full min-w-0 justify-start text-left whitespace-normal break-all"
							disabled={busy}
							onclick={() => {
								if (!busy) hostId = host.id;
							}}>{host.name}</Button>
					{/each}
				</div>
				<Input type="hidden" name="host_id" value={hostId} />
				<div id="deploy-{entry.name}-reasons" class="contents">
					{#each eligible as host (host.id)}
						{@const reason = imageHostBlockReason(host)}
						{@const filesReason = imageFilesBlockReason(host, entry.spec.files.length > 0)}
						{@const loggingReason = imageLoggingBlockReason(host, entry.spec.logging != null)}
						{@const policyReason = imageHealthPolicyBlockReason(host, hasHealthPolicy)}
						{@const projectReason = projectListedBlockReason(host)}
						{@const networksReason = imageNetworksBlockReason(host, entry.spec.networks, projectSlug)}
						{#if projectReason}
							<p class="text-muted-foreground text-sm">
								{t('block_row', { host: host.name, reason: projectReason })}
								{#if projectSlug}<a class="underline underline-offset-3" href={policyAddProjectHref(host.id, projectSlug)}>{t('block_open_policy', { host: host.name })}</a>{/if}
							</p>
						{/if}
						{#if reason}
							<p class="text-muted-foreground text-sm">{t('block_row', { host: host.name, reason: reason })}</p>
						{/if}
						{#if filesReason}
							<p class="text-muted-foreground text-sm">{t('block_row', { host: host.name, reason: filesReason })}</p>
						{/if}
						{#if loggingReason}
							<p class="text-muted-foreground text-sm">{t('block_row', { host: host.name, reason: loggingReason })}</p>
						{/if}
						{#if policyReason}
							<p class="text-muted-foreground text-sm">{t('block_row', { host: host.name, reason: policyReason })}</p>
						{/if}
						{#if networksReason}
							<p class="text-muted-foreground text-sm">{t('block_row', { host: host.name, reason: networksReason })}</p>
						{/if}
					{/each}
				</div>
				<!-- Notes, not block reasons: outside the element Deploy's aria-describedby points at. -->
				<div class="contents">
					{#each eligible as host (host.id)}
						{@const envHashNote = imageEnvHashNote(host, entry.spec.kind)}
						{#if envHashNote}
							<p class="text-muted-foreground text-sm">{t('block_row', { host: host.name, reason: envHashNote })}</p>
						{/if}
					{/each}
				</div>
			</div>
			{#if entry.spec.kind === 'service'}
				<p class="text-sm">{healthPolicyRule(entry.spec.health_policy)}</p>
			{/if}
			<Label class="flex items-center gap-2">
				<Checkbox name="force" value="1" bind:checked={force} disabled={busy} />
				{t('deploy_force')}
			</Label>
			{#if noticeText}
				<div bind:this={noticeEl} tabindex="-1" class="max-w-full min-w-0 focus-visible:ring-3 focus-visible:ring-ring break-words">
					<Notice tone={infoNotice ? 'info' : 'error'}><MessageText text={noticeText} /></Notice>
				</div>
			{/if}
			{#if result?.outcome}
				<!-- The link sits beside the status, not inside it, so the live region announces only the outcome. -->
				<div class="flex flex-wrap items-center gap-x-4 gap-y-2">
					<div class="flex flex-wrap items-center gap-2" role="status">
						<StatusBadge status={result.outcome.outcome} />
						{#if digest}
							<span class="font-mono text-sm">{digest}</span>
						{/if}
						<!-- No exit text when no container ran (a refused deploy). -->
						{#if result.outcome.exit_code != null}
							<span class="text-sm">{t('copy_exit', { code: result.outcome.exit_code })}</span>
						{/if}
						{#if result.outcome.reason}
							<span class="text-sm w-full break-words" lang={textLang(result.outcome.reason)}>{result.outcome.reason}</span>
						{/if}
					</div>
				{#if logsHref && !busy}
					<!-- On the outcome line, above the log, so it is always in view. A plain click closes the drawer; a new-tab click keeps it and its result. Hidden in flight, like Cancel. No hover preload: the tab's load reads container status from the hosts. -->
					<a
						class="text-primary w-fit rounded-sm text-sm underline underline-offset-4 outline-none focus-visible:ring-3 focus-visible:ring-ring"
						href={logsHref}
						data-sveltekit-preload-data="off"
						data-logs-link
						onclick={onPlainClick(onViewLogs)}>{t('deploy_view_logs')}</a
					>
				{/if}
				</div>
			{/if}
			{#if result?.status && (result.status.state === 'unknown' || !result.outcome)}
				<p role="status" class="flex flex-wrap items-center gap-2 text-sm">
					{result.status.container ?? t('deploy_unnamed')}
					{#if result.status.state === 'unknown'}
						<StatusBadge status="unknown" />
					{:else}
						{result.status.state}
					{/if}
				</p>
			{/if}
			{#if result && result.lines.length > 0}
				<!-- Half the screen (at most 32rem, at least 10rem) and scrolls inside: contain-size keeps its lines out of the body's height, so the link below stays in view. -->
				<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
				<pre
					role="region"
					tabindex="0"
					aria-label={t('deploy_log')}
					class="bg-muted h-[min(50dvh,32rem)] min-h-40 shrink-0 overflow-auto rounded-lg p-2 font-mono text-xs whitespace-pre-wrap contain-size focus-visible:ring-3 focus-visible:ring-ring">{result.lines.join('\n')}</pre>
			{/if}
			{#if portLine !== ''}
				<p class="font-mono text-sm">{portLine}</p>
			{/if}
			{#if publishesPublic}
				<p class="text-muted-foreground text-sm">{t('deploy_public_note')}</p>
			{/if}
			{#if publishesPrivate}
				<p class="text-muted-foreground text-sm">{t('deploy_private_note')}</p>
			{/if}
		</form>
		<!-- Advisory (api-v1 v1.29): Deploy stays enabled whatever it says. Outside the deploy form: it posts its own. -->
		<div class="mt-4 shrink-0">
			<ReadinessList entry={entry.name} hostId={hostId === '' ? null : hostId} hostName={hostLabel === '' ? null : hostLabel} refreshKey={result?.resultId ?? null} {onOpenEntry} />
		</div>

		{#if result?.confirmation && result.confirmKind}
			<form method="POST" action={confirmAction} class="mt-3 grid gap-3" use:enhance={confirmEnhance}>
				<Input type="hidden" name="name" value={entry.name} />
				<Input type="hidden" name="host_id" value={hostId} />
				<Input type="hidden" name="workload" value={entry.spec.kind} />
				<Input type="hidden" name="wait_sec" value={String(waitSec)} />
				<Input type="hidden" name="confirmation_id" value={result.confirmation.confirmation_id} />
				<Input type="hidden" name="confirm_kind" value={result.confirmKind} />
				<Input type="hidden" name="idempotency_key" value={confirmKey} />
				<div class="max-w-full min-w-0 break-words">
					<Notice tone="info"><MessageText text={result.confirmation.plan} /></Notice>
				</div>
				<div>
					<Button type="submit" disabled={busy || submitting}>{t('deploy_confirm')}</Button>
				</div>
			</form>
		{/if}

		<div class="mt-4 grid gap-2">
			<h3 class="text-sm font-medium">{logOpen ? t('deploy_log') : t('deploy_history')}</h3>
			<p class="sr-only" role="status">{finishedNote}</p>
			{#if logOpen}
				<div class="grid gap-2" data-deploy-log>
					<div>
						<Button type="button" variant="outline" size="sm" bind:ref={logBackEl} onclick={closeLog}>{t('deploy_back')}</Button>
					</div>
					{#if logPending}
						<p class="text-muted-foreground text-sm" role="status">{t('deploy_loading_log')}</p>
					{:else if logView?.message}
						<div class="max-w-full min-w-0 break-words">
							<Notice tone="error"><MessageText text={logView.message} /></Notice>
						</div>
					{:else if logView?.deploy}
						<p class="flex flex-wrap items-center gap-2 text-sm" role="status">
							<StatusBadge status={logView.deploy.outcome} />
							{#if logView.deploy.outcome !== 'auto_failed'}
								<span class="font-mono">{shortDigest(logView.deploy.digest) ?? t('deploy_no_digest')}</span>
							{/if}
							<span class="text-muted-foreground"><LocalTime iso={logView.deploy.finished_at ?? logView.deploy.started_at} /></span>
							{#if logView.deploy.via === 'agent'}
								<span class="text-muted-foreground">{t('deploy_by_agent')}</span>
							{/if}
							{#if logView.deploy.reason}
								<span class="w-full break-words" lang={textLang(logView.deploy.reason)}>{logView.deploy.reason}</span>
							{/if}
						</p>
						{#if deployLogNote(logView.lines)}
							<p class="text-muted-foreground text-sm">{deployLogNote(logView.lines)}</p>
						{:else}
							<!-- Like the deploy result's log: half the screen at most, scrolling inside. -->
							<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
							<pre
								role="region"
								tabindex="0"
								aria-label={t('deploy_stored_log')}
								class="bg-muted h-[min(50dvh,32rem)] min-h-40 shrink-0 overflow-auto rounded-lg p-2 font-mono text-xs whitespace-pre-wrap contain-size focus-visible:ring-3 focus-visible:ring-ring">{(logView.lines ?? []).join('\n')}</pre>
						{/if}
					{/if}
				</div>
			{:else}
			{#if logMissing}
				<div class="max-w-full min-w-0 break-words">
					<Notice tone="info">{t('deploy_not_found')}</Notice>
				</div>
			{/if}
			{#if historyError}
				<div class="max-w-full min-w-0 break-words">
					<Notice tone="error"><MessageText text={historyError} /></Notice>
				</div>
			{/if}
			{#if historyError || historyPending || (result?.message && result.history == null && !historyReady)}
				<div>
					<Button type="button" variant="outline" disabled={busy} onclick={() => historyForm?.requestSubmit()}>{t('deploy_retry')}</Button>
				</div>
			{/if}
			{#if notice === 'empty'}
				<p class="text-muted-foreground text-sm">{t('deploy_none')}</p>
			{:else if notice === 'list'}
				<ul class="grid gap-2">
					{#each history as item (item.id)}
						<li class="flex flex-wrap items-center gap-2 text-sm">
							<StatusBadge status={item.outcome} />
							{#if item.outcome === 'in_flight'}
								<span class="text-muted-foreground">{#each textParts('deploy_since') as part, index (index)}{#if part.name}<LocalTime iso={item.started_at} />{:else}{part.text}{/if}{/each}</span>
								{#if formatClock(item.ends_by, zones?.current) !== ''}
									<span class="text-muted-foreground">{t('deploy_ends_by', { time: formatClock(item.ends_by, zones?.current) })}</span>
								{/if}
							{:else}
								{#if item.outcome !== 'auto_failed'}
									<span class="font-mono">{shortDigest(item.digest) ?? t('deploy_no_digest')}</span>
								{/if}
								<span class="text-muted-foreground"><LocalTime iso={item.finished_at ?? item.started_at} /></span>
							{/if}
							{#if item.via === 'agent'}
								<span class="text-muted-foreground">{t('deploy_by_agent')}</span>
							{/if}
							{#if canShowLog(item)}
								<Button type="button" variant="link" size="sm" class="h-auto p-0" data-show-log onclick={() => showLog(item.id)}>{t('deploy_show_log')}</Button>
							{/if}
							{#if item.reason}
								<span class="text-muted-foreground w-full break-words" lang={textLang(item.reason)}>{item.reason}</span>
							{/if}
						</li>
					{/each}
				</ul>
			{:else if notice === 'no-hosts'}
				<p class="text-muted-foreground text-sm">{t('deploy_no_hosts')}</p>
			{:else if notice === 'loading'}
				<p class="text-muted-foreground text-sm">{t('deploy_loading_history')}</p>
			{/if}
			{#if historyReady && targets.length > 0 && healthPolicyBlocked && selectedHost}
				<p id="rollback-{entry.name}-blocked" class="text-muted-foreground text-sm">
					{t('block_row', { host: selectedHost.name, reason: imageHealthPolicyBlockReason(selectedHost, hasHealthPolicy) ?? '' })}
				</p>
			{/if}
			{#if historyReady && targets.length > 0 && projectBlocked && selectedHost}
				<p id="rollback-{entry.name}-project" class="text-muted-foreground text-sm">
					{t('block_row', { host: selectedHost.name, reason: projectListedBlockReason(selectedHost) ?? '' })}
					{#if projectSlug}<a class="underline underline-offset-3" href={policyAddProjectHref(selectedHost.id, projectSlug)}>{t('block_open_policy', { host: selectedHost.name })}</a>{/if}
				</p>
			{/if}
			{#if historyReady && targets.length > 0 && networksBlocked && selectedHost}
				<p id="rollback-{entry.name}-networks" class="text-muted-foreground text-sm">
					{t('block_row', { host: selectedHost.name, reason: imageNetworksBlockReason(selectedHost, entry.spec.networks, projectSlug) ?? '' })}
				</p>
			{/if}
			{#if historyReady}
				{#each targets as item (item.digest)}
					{@const rollingThis = activeFlight === 'rollback' && shownDigest === item.digest}
					<form method="POST" action={rollbackAction} class="grid gap-1" use:enhance={rollbackEnhance(item.digest)}>
						<Input type="hidden" name="name" value={entry.name} />
						<Input type="hidden" name="host_id" value={hostId} />
						<Input type="hidden" name="workload" value={entry.spec.kind} />
						<Input type="hidden" name="wait_sec" value={String(waitSec)} />
						<Input type="hidden" name="digest" value={item.digest} />
						<div class="flex flex-wrap items-center gap-2">
							<span class="contents" use:rememberRollback={item.digest}>
								<Button
									type="submit"
									variant="outline"
									disabled={rollingThis ? undefined : busy || submitting || hostId === '' || containerBlocked || healthPolicyBlocked || projectBlocked || networksBlocked}
									aria-describedby={rollbackBlockedBy(rollingThis)}
									aria-disabled={rollingThis ? 'true' : undefined}
									aria-busy={rollingThis ? 'true' : undefined}
									onclick={(event) => {
										if (blockInFlightSubmit(rollingThis)) event.preventDefault();
									}}
								>
									{#if rollingThis}
										<Loader2 class="size-4 motion-safe:animate-spin" />
										{flightLabel('rollback')}
									{:else}
										{item.sameImage ? t('deploy_previous') : t('deploy_roll_back_to', { digest: shortDigest(item.digest) ?? item.digest })}
									{/if}
								</Button>
							</span>
							{#if !item.sameImage}
								<span class="font-mono text-sm">{shortDigest(item.digest) ?? item.digest}</span>
							{/if}
						</div>
						{#if item.sameImage}
							<p class="text-muted-foreground text-sm">{t('deploy_previous_help')}</p>
						{/if}
						{#if activeFlight === 'rollback' && shownDigest === item.digest}
							<FlightStatus />
						{/if}
					</form>
				{/each}
			{/if}
			{/if}
			{#if hostId !== '' && hostLabel !== ''}
				<div class="mt-2">
					<ConfirmAction
						id="remove-image-{entry.name}"
						action={removeAction}
						label={t('common_remove')}
						confirmLabel={t('common_remove')}
						icon={UserMinus}
						destructive
						disabled={containerBlocked || busy}
						message={t('deploy_remove_confirm', { name: entry.name, host: hostLabel })}
						hidden={[
							{ name: 'name', value: entry.name },
							{ name: 'host_id', value: hostId },
							{ name: 'workload', value: entry.spec.kind },
							{ name: 'wait_sec', value: String(waitSec) },
							{ name: 'idempotency_key', value: removeKey }
						]}
					/>
				</div>
			{/if}
		</div>
	</div>
	<Sheet.Footer class="bg-popover border-t">
		<div class="flex flex-wrap items-center gap-2">
			<Button
				type="submit"
				form={deployFormId}
				bind:ref={deploySubmitEl}
				disabled={activeFlight === 'deploy' ? undefined : busy || submitting || hostId === '' || deployBlocked}
				aria-describedby={activeFlight !== 'deploy' && deployBlocked ? `deploy-${entry.name}-reasons` : undefined}
				aria-disabled={activeFlight === 'deploy' ? 'true' : undefined}
				aria-busy={activeFlight === 'deploy' ? 'true' : undefined}
				onclick={(event) => {
					if (blockInFlightSubmit(activeFlight === 'deploy')) event.preventDefault();
				}}
			>
				{#if activeFlight === 'deploy'}
					<Loader2 class="size-4 motion-safe:animate-spin" />
					{flightLabel('deploy')}
				{:else}
					{actionLabel}
				{/if}
			</Button>
			{#if cancel}
				{@render cancel()}
			{/if}
		</div>
		{#if activeFlight === 'deploy'}
			<FlightStatus note={deployProgressNote(entry.spec.healthcheck)} />
		{/if}
	</Sheet.Footer>
</div>
