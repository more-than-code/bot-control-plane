<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { onMount, tick } from 'svelte';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { askedMessage, askedText, claimBy } from '$lib/asked-by';
	import { actImpact, volumeCopyEffects } from '$lib/approval-pages';
	import { volumeCopyWho } from '$lib/approval-who';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { applyAction, enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { PasskeyStep } from '$lib/passkey-step.svelte';
	import { canCopyVolume, countsText, leftOut, lengthText, VOLUME_COPY_TEXT } from '$lib/volume-copy';

	let { data, form } = $props();

	const request = $derived(data.request);
	const approved = $derived(form != null && 'approved' in form && form.approved === true);
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(askedMessage(data.request, form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message));
	const open = $derived(data.view === 'form' && request != null && !approved && !declined);
	const copy = $derived(request?.copy ?? null);
	const used = $derived(approved || declined || message || copy || data.view === 'form' || data.view === 'error' ? null : askedText(data.request, VOLUME_COPY_TEXT[data.view]));
	const final = $derived(request?.mode === 'final');
	const ready = $derived(request != null && canCopyVolume(request));
	const names = $derived({
		entry: request?.entry ?? '',
		from: request?.from.name || t('net_the_host'),
		to: request?.to.name || t('net_the_host'),
		volume: request?.volume ?? '',
		target: request?.to_volume ?? ''
	});
	const list = (items: readonly string[]) => items.join(t('common_list_separator'));
	const missing = $derived([request?.from, request?.to].flatMap((host) => (host?.missing ?? []).map((item) => ({ host: host?.name ?? '', ...item }))));

	const ended = $derived(copy?.state === 'succeeded' || copy?.state === 'failed');
	const step = $derived(!copy || ended ? '' : copy.state === 'queued' ? t('vcopy_step_queued') : t(`vcopy_step_${copy.step}`));
	const inState = (state: string) => list((copy?.services ?? []).filter((service) => service.state === state).map((service) => service.name));
	const notStarted = $derived(inState('not_started'));
	const stopped = $derived(inState('stopped'));

	const passkey = new PasskeyStep();
	let sending = $state(false);
	const busy = $derived(passkey.waiting || sending);

	onMount(() => {
		if (open && ready) void passkey.start();
	});

	// The page follows the copy until nothing of it is left to do.
	const going = $derived(copy != null && (!ended || copy.tidying));
	$effect(() => {
		if (!going) return;
		const timer = setInterval(() => {
			if (document.visibilityState === 'visible') void invalidateAll();
		}, 5000);
		return () => clearInterval(timer);
	});

	/** Shows the answer first, then loads the page again, so its outcome is never replaced by "already used". */
	const settle =
		(): ReturnType<SubmitFunction> =>
		async ({ result }) => {
			sending = false;
			await applyAction(result);
			const answer = result.type === 'failure' ? result.data : null;
			if (answer?.stepUp) passkey.again();
			if (result.type === 'success' || answer?.stale) await invalidateAll();
			await tick();
			document.getElementById('copy-result')?.focus();
		};

	const approve: SubmitFunction = async ({ cancel }) => {
		if (busy || !ready || !(await passkey.pass())) return cancel();
		sending = true;
		return settle();
	};

	const decline: SubmitFunction = ({ cancel }) => {
		if (busy) return cancel();
		sending = true;
		return settle();
	};
</script>

<svelte:head>
	<title>{t('vcopy_title')} · Deploybot</title>
</svelte:head>

<PageBody>
	<PageHeader title={request ? t(final ? 'vcopy_title_final' : 'vcopy_title_rehearsal', names) : t('vcopy_title')} subtitle={askedText(data.request, 'vcopy_about')} />
	{#if open && request && !ready}
		<section class="mt-4" aria-labelledby="copy-missing" data-problems>
			<Notice tone="error">
				<h2 id="copy-missing" class="font-medium">{t('vcopy_blocked')}</h2>
				<ul class="mt-1 grid list-disc gap-1 pl-5">
					{#if request.problem}<li class="wrap-anywhere"><MessageText text={request.problem} /></li>{/if}
					{#each missing as item (`${item.host} ${item.code}`)}<li class="wrap-anywhere">{item.host ? `${item.host}: ` : ''}<MessageText text={item.msg} /></li>{/each}
				</ul>
			</Notice>
		</section>
	{/if}
	<div id="copy-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if used}
			<Notice tone="info">{used}</Notice>
		{/if}
		{#if declined}
			<Notice tone="info">{t('vcopy_declined_now')}</Notice>
		{:else if copy?.state === 'succeeded'}
			<Notice tone="info">{t(final ? 'vcopy_done' : 'vcopy_rehearsed', names)}</Notice>
		{:else if copy?.state === 'failed'}
			<Notice tone="error">{t('vcopy_failed', names)}{#if copy.reason}{' '}<MessageText text={copy.reason.msg} />{/if}</Notice>
		{:else if approved || copy}
			<Notice tone="info">{t('vcopy_started')}</Notice>
		{/if}
	</div>

	{#if open && request}
		{@const impact = actImpact(final ? 'volume' : 'volumetry')}
		{@const last = request.rehearsal}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={volumeCopyWho(data, request)} />
			{#if ready}
				<ApprovalEffects title={t('appr_does')} effects={volumeCopyEffects(final, names, list(request.stops))} />
				{#if request.other_processor}<Notice tone="warning">{t('vcopy_processor')}</Notice>{/if}
			{/if}
			<dl class="grid gap-x-4 gap-y-0.5 text-sm max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2">
				<dt class="text-muted-foreground">{t('move_from')}</dt>
				<dd class="wrap-anywhere">{names.from} · {t('vcopy_volume')} <span class="font-mono">{request.volume}</span></dd>
				<dt class="text-muted-foreground">{t('move_to')}</dt>
				<dd class="wrap-anywhere">{names.to} · {t('vcopy_volume')} <span class="font-mono">{request.to_volume}</span></dd>
				<dt class="text-muted-foreground">{t('vcopy_last')}</dt>
				<dd>
					{#if last}
						{t('vcopy_last_took', { length: lengthText(last.seconds), counts: countsText(last.counts) })} (<LocalTime iso={last.finished_at} />)
						{#each leftOut(last.counts) as line (line)}<br />{line}{/each}
					{:else}
						{t('vcopy_last_none')}
					{/if}
				</dd>
				<ApprovalMore>
					{#if request.listens}
						<dt class="text-muted-foreground">{t('vcopy_way')}</dt>
						<dd class="wrap-anywhere">{t('vcopy_way_detail', { host: request.listens })}</dd>
					{/if}
					<dt class="text-muted-foreground">{t('invite_expires')}</dt>
					<dd><LocalTime iso={request.expires_at} /></dd>
				</ApprovalMore>
			</dl>
			<ApprovalClaim text={request.reason} by={claimBy(request)} />
		</ApprovalView>

		<form id="copy-form" method="POST" action="?/approve" class="mt-6 grid gap-4" use:enhance={approve}>
			{#if ready}
				{#each request.stops as name (name)}<Input type="hidden" name="stop" value={name} />{/each}
				<PasskeyNote
					step={passkey}
					{busy}
					asks={t('move_asks_passkey')}
					needs={t('vcopy_needs_passkey')}
					onAdded={() => void tick().then(() => document.getElementById('copy-approve')?.focus())}
				/>
			{/if}
			<div class="flex flex-wrap gap-2">
				{#if ready}<Button id="copy-approve" type="submit" variant={final ? 'destructive' : 'default'} disabled={busy || !passkey.ready}>{t(final ? 'vcopy_go' : 'move_rehearse')}</Button>{/if}
				<Button type="submit" form="copy-decline" variant="outline" disabled={busy}>{t('req_decline')}</Button>
			</div>
		</form>
		<form id="copy-decline" method="POST" action="?/decline" class="hidden" use:enhance={decline}></form>
	{/if}

	{#if request && copy && !open}
		<div class="mt-4 grid justify-items-start gap-3 text-sm" aria-live="polite">
			{#if step}
				<StatusBadge status="in_flight" text={step} />
				{#if copy.wait}<p class="text-muted-foreground wrap-anywhere"><MessageText text={copy.wait.msg} /></p>{/if}
			{/if}
			{#if copy.step === 'copy'}
				<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1">
					<dt class="text-muted-foreground">{t('vcopy_read')}</dt>
					<dd>{countsText(copy.read)}</dd>
					<dt class="text-muted-foreground">{t('vcopy_written')}</dt>
					<dd>{countsText(copy.written)}</dd>
				</dl>
				{#each ended ? leftOut(copy.read) : [] as line (line)}<p class="text-muted-foreground">{line}</p>{/each}
			{/if}
			{#if stopped}<p class="wrap-anywhere">{t('vcopy_stopped', { apps: stopped })}</p>{/if}
			{#if notStarted}<p class="text-destructive wrap-anywhere">{t('vcopy_not_started', { apps: notStarted, from: names.from })}</p>{/if}
			{#if final && copy.state === 'succeeded'}
				<section aria-labelledby="copy-next">
					<h2 id="copy-next" class="font-medium">{t('vcopy_next')}</h2>
					<ol class="mt-1 grid list-decimal gap-1 pl-5">
						{#if request.to_volume !== request.volume}<li>{t('vcopy_next_volume', names)}</li>{/if}
						<li>{t('vcopy_next_deploy', names)}</li>
						<li>{t('vcopy_next_route', names)}</li>
					</ol>
					<p class="text-muted-foreground mt-2 wrap-anywhere">{t('vcopy_back', names)}</p>
				</section>
			{/if}
			{#if ended && copy.new_volume === 'left_alone'}<p class="wrap-anywhere">{t('vcopy_left_alone', names)}</p>{/if}
			{#if ended && copy.new_volume === 'unknown'}<p class="wrap-anywhere">{t('vcopy_unknown', names)}</p>{/if}
			{#if copy.tidying}<p class="text-muted-foreground wrap-anywhere">{t('vcopy_tidying', names)}</p>{/if}
			<p class="text-muted-foreground">
				{t('move_began')} <LocalTime iso={copy.created_at} />{#if copy.finished_at}<br />{t('move_ended')} <LocalTime iso={copy.finished_at} />{/if}
			</p>
			<a class="inline-flex min-h-11 items-center underline underline-offset-3 wrap-anywhere" href="/projects/{request.project_id}?tab=catalog">{t('vcopy_open', { project: request.project_name })}</a>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
