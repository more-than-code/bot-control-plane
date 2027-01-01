<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { onMount, tick } from 'svelte';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { askedMessage, askedText, claimBy } from '$lib/asked-by';
	import { actImpact, moveEffects } from '$lib/approval-pages';
	import { moveWho } from '$lib/approval-who';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import DatabaseRunState from '$lib/components/DatabaseRunState.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import StopServices from '$lib/components/StopServices.svelte';
	import { applyAction, enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { canMove, MOVE_REQUEST_TEXT, sideProject, type MoveSide } from '$lib/move-request';
	import { PasskeyStep } from '$lib/passkey-step.svelte';

	let { data, form } = $props();

	const request = $derived(data.request);
	const approved = $derived(form != null && 'approved' in form && form.approved === true);
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(askedMessage(data.request, form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message));
	const open = $derived(data.view === 'form' && request != null && !approved && !declined);
	const move = $derived(request?.move ?? null);
	const used = $derived(approved || declined || message || move || data.view === 'form' || data.view === 'error' ? null : askedText(data.request, MOVE_REQUEST_TEXT[data.view]));
	const final = $derived(request?.mode === 'final');
	const ready = $derived(request != null && canMove(request));
	const names = $derived({ from: request?.from || t('move_old_database'), name: request?.name ?? '' });
	const sides = $derived.by((): Array<[MoveSide, MoveSide]> => {
		const { source, target } = request ?? {};
		return source && target ? [[source, target], [target, source]] : [];
	});
	const missing = $derived([request?.source, request?.target].flatMap((side) => (side?.missing ?? []).map((item) => ({ database: side?.database ?? '', ...item }))));

	// The runs of an approved move, in their order.
	const steps = $derived(
		move
			? [
					{ label: t('move_step_backup', names), run: move.backup },
					{ label: t('move_step_restore', names), run: move.restore },
					{ label: t('move_step_check', names), run: move.check }
				].flatMap(({ label, run }) => (run ? [{ label, run }] : []))
			: []
	);
	// A failed run gives its own reason; the move's is said too when it is another one.
	const why = $derived(move?.state === 'failed' && !steps.some(({ run }) => run.state === 'failed' && run.reason?.code === move.reason?.code) ? move.reason : null);

	let typed = $state('');
	const named = $derived(request != null && typed.trim() === request.name);

	const step = new PasskeyStep();
	let sending = $state(false);
	const busy = $derived(step.waiting || sending);

	onMount(() => {
		if (open && ready) void step.start();
	});

	// Services are stopped during a final move: the page follows it to its end.
	const going = $derived(move?.state === 'running');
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
			if (answer?.stepUp) step.again();
			if (result.type === 'success' || answer?.stale) await invalidateAll();
			await tick();
			document.getElementById('move-result')?.focus();
		};

	const approve: SubmitFunction = async ({ cancel }) => {
		if (busy || !named || !ready || !(await step.pass())) return cancel();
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
	<title>{t('move_title')} · Deploybot</title>
</svelte:head>

{#snippet problems(request: NonNullable<typeof data.request>)}
	{#if !request.target}
		<div class="mt-4"><Notice tone="error">{t('move_no_target', names)}</Notice></div>
	{:else if !request.source}
		<div class="mt-4"><Notice tone="error">{t('move_no_source')}</Notice></div>
	{:else if request.problem}
		<div class="mt-4"><Notice tone="error"><MessageText text={request.problem} /></Notice></div>
	{:else if missing.length > 0}
		<section class="mt-4" aria-labelledby="move-missing">
			<Notice tone="error">
				<h2 id="move-missing" class="font-medium">{t('move_missing')}</h2>
				<ul class="mt-1 grid list-disc gap-1 pl-5">
					{#each missing as item (`${item.database} ${item.code}`)}<li class="break-words"><span class="font-mono">{item.database}</span>: <MessageText text={item.msg} /></li>{/each}
				</ul>
			</Notice>
		</section>
	{/if}
{/snippet}

<PageBody>
	<PageHeader title={request ? t(final ? 'move_title_final' : 'move_title_rehearsal', names) : t('move_title')} subtitle={askedText(data.request, 'move_about')} />
	{#if open && request && !ready}<div data-problems>{@render problems(request)}</div>{/if}
	<div id="move-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if used}
			<Notice tone="info">{used}</Notice>
		{/if}
		{#if declined}
			<Notice tone="info">{t('move_declined_now')}</Notice>
		{:else if move?.state === 'succeeded'}
			<Notice tone="info">{t(final ? 'move_done' : 'move_rehearsed', names)}</Notice>
		{:else if move?.state === 'failed'}
			<Notice tone="error">{t('move_failed', names)}{#if why}{' '}<MessageText text={why.msg} />{/if}</Notice>
		{:else if approved || move}
			<Notice tone="info">{t('move_started')}</Notice>
		{/if}
	</div>

	{#if open && request}
		{@const impact = actImpact(final ? 'move' : 'rehearsal')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={moveWho(data, request)} />
			{#if ready}
				<ApprovalEffects title={t('appr_does')} effects={moveEffects(final, names)} />
				<div class="grid gap-2">
					{#if !final}<Notice tone="info">{t('move_warning_rehearsal', names)}</Notice>{/if}
					<p class="text-muted-foreground text-sm">{t(request.reload ? 'move_reload' : 'move_empty', names)}</p>
				</div>
			{/if}
			<dl class="grid gap-x-4 gap-y-0.5 text-sm max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2">
				{#each sides as [side, other], index (index)}
					<dt class="text-muted-foreground">{t(index === 0 ? 'move_from' : 'move_to')}</dt>
					<dd class="wrap-anywhere">
						<span class="font-mono">{side.database}</span> · {sideProject(side, other)}{side.host_name ? ` · ${side.host_name}` : ''} · <span class="font-mono">{side.settings.url_ref}</span>
					</dd>
				{/each}
				{#if request.target}
					<dt class="text-muted-foreground">{t('db_schemas')}</dt>
					<dd class="font-mono wrap-anywhere">{request.target.settings.schemas.join(t('common_list_separator'))}</dd>
				{/if}
				<ApprovalMore>
					<dt class="text-muted-foreground">{t('invite_expires')}</dt>
					<dd><LocalTime iso={request.expires_at} /></dd>
				</ApprovalMore>
			</dl>
			<ApprovalClaim text={request.reason} by={claimBy(request)} />
		</ApprovalView>

		<form id="move-form" method="POST" action="?/approve" class="mt-6 grid gap-4" use:enhance={approve}>
			{#if ready}
				{#if final}<StopServices services={request.services} title={t('move_services')} help={t('move_services_help', names)} disabled={busy} />{/if}
				<div class="grid gap-1.5 sm:max-w-sm">
					<Label for="move-name">{t('move_type_name', names)}</Label>
					<Input id="move-name" name="name" bind:value={typed} required maxlength={24} autocomplete="off" autocapitalize="none" spellcheck="false" />
				</div>
				<PasskeyNote
					{step}
					{busy}
					asks={t('move_asks_passkey')}
					needs={t('move_needs_passkey')}
					onAdded={() => void tick().then(() => document.getElementById('move-approve')?.focus())}
				/>
			{/if}
			<div class="flex flex-wrap gap-2">
				{#if ready}<Button id="move-approve" type="submit" variant={final ? 'destructive' : 'default'} disabled={busy || !named || !step.ready}>{t(final ? 'move_go' : 'move_rehearse')}</Button>{/if}
				<Button type="submit" form="move-decline" variant="outline" disabled={busy}>{t('req_decline')}</Button>
			</div>
		</form>
		<form id="move-decline" method="POST" action="?/decline" class="hidden" use:enhance={decline}></form>
	{/if}

	{#if request && move && !open}
		<div class="mt-4 grid justify-items-start gap-3 text-sm" aria-live="polite">
			<ol class="grid gap-3">
				{#each steps as { label, run } (run.id)}
					<li class="grid gap-1"><span class="font-medium wrap-anywhere">{label}</span><DatabaseRunState {run} /></li>
				{/each}
			</ol>
			<p class="text-muted-foreground">
				{t('move_began')} <LocalTime iso={move.created_at} />{#if move.finished_at}<br />{t('move_ended')} <LocalTime iso={move.finished_at} />{/if}
			</p>
			<a class="inline-flex min-h-11 items-center underline underline-offset-3 wrap-anywhere" href="/projects/{request.project_id}?tab=databases">{t('dbreq_open', { project: request.project_name })}</a>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
