<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { onMount, tick } from 'svelte';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalStory, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { askedMessage, askedText, claimBy } from '$lib/asked-by';
	import { actImpact, databaseEffects, requestStory } from '$lib/approval-pages';
	import { databaseWho } from '$lib/approval-who';
	import type { SetupStatus } from '$lib/setup-story';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { DATABASE_REQUEST_TEXT, databaseRequestTitle, settingRows, type SettingRow } from '$lib/database-request';
	import { applyAction, enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { PasskeyStep } from '$lib/passkey-step.svelte';

	let { data, form } = $props();

	const request = $derived(data.request);
	const approved = $derived(form != null && 'approved' in form && form.approved === true);
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(askedMessage(data.request, form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message));
	const open = $derived(data.view === 'form' && request != null && !approved && !declined);
	const outcome = $derived(approved || declined || message || data.view === 'form' || data.view === 'error' ? null : askedText(data.request, DATABASE_REQUEST_TEXT[data.view]));

	const status = $derived<SetupStatus | null>(
		approved ? 'approved' : declined ? 'declined' : open ? 'pending' : data.view === 'approved' || data.view === 'declined' || data.view === 'expired' ? data.view : null
	);
	const next = $derived(request && request.settings.schedule.every !== 'off' && request.missing.length === 0 ? t('appr_story_runs') : null);
	const story = $derived(status && request ? requestStory(status, t('appr_story_backup'), next, request.reason, request) : null);

	// Only a request that keeps copies for a shorter time needs the passkey check. The API says which, and checks again.
	const step = new PasskeyStep();
	let refused = $state(false);
	const guarded = $derived(refused || request?.needs_passkey === true);
	let sending = $state(false);
	const busy = $derived(step.waiting || sending);

	onMount(() => {
		if (open && guarded) void step.start();
	});

	/** Shows the answer first, then loads the page again, so its outcome is never replaced by "already used". */
	const settle =
		(): ReturnType<SubmitFunction> =>
		async ({ result }) => {
			sending = false;
			await applyAction(result);
			const answer = result.type === 'failure' ? result.data : null;
			if (answer?.stepUp) {
				refused = true;
				void step.start();
			}
			if (result.type === 'success' || answer?.stale) await invalidateAll();
			await tick();
			document.getElementById('database-result')?.focus();
		};

	const approve: SubmitFunction = async ({ cancel }) => {
		if (busy || (guarded && !(await step.pass()))) return cancel();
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
	<title>{t('dbreq_title')} · Deploybot</title>
</svelte:head>

{#snippet setting(row: SettingRow)}
	<dt class="text-muted-foreground">{row.label}</dt>
	<dd class="wrap-anywhere">
		{row.value}
		{#if row.was}<span class="text-muted-foreground block">{t('dbreq_was', { value: row.was })}</span>{/if}
	</dd>
{/snippet}

<PageBody>
	<PageHeader title={request ? databaseRequestTitle(request) : t('dbreq_title')} subtitle={askedText(data.request, 'dbreq_about')} />
	<div id="database-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if outcome}
			<Notice tone="info">{outcome}</Notice>
		{/if}
		{#if approved && request}
			<Notice tone="success">{t(request.settings.schedule.every === 'off' ? 'dbreq_approved_off' : 'dbreq_approved', { name: request.name })}</Notice>
			<p class="text-sm">
				<a class="inline-flex min-h-11 items-center underline underline-offset-3 wrap-anywhere" href="/projects/{request.project_id}?tab=databases">{t('dbreq_open', { project: request.project_name })}</a>
			</p>
		{:else if declined}
			<Notice tone="info">{askedText(data.request, 'dbreq_declined_now')}</Notice>
		{/if}
	</div>

	{#if story && status && !open}<ApprovalStory class="mt-4" {story} {status} />{/if}

	{#if request && (open || approved) && request.missing.length > 0}
		<section class="mt-4 text-sm" aria-labelledby="database-missing">
			<h2 id="database-missing" class="font-medium">{t('dbreq_missing')}</h2>
			<ul class="mt-1 grid list-disc gap-1 pl-5">
				{#each request.missing as item (item.code)}<li class="break-words"><MessageText text={item.msg} /></li>{/each}
			</ul>
		</section>
	{/if}

	{#if open && request}
		{@const impact = actImpact('database')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={databaseWho(data, request)} {story} />
			<ApprovalEffects title={t('appr_does')} effects={databaseEffects(request)} />
			<dl class="grid gap-x-4 gap-y-0.5 text-sm max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2">
				{#each settingRows(request) as row (row.key)}
					{#if row.said}<ApprovalMore>{@render setting(row)}</ApprovalMore>{:else}{@render setting(row)}{/if}
				{/each}
				<ApprovalMore>
					<dt class="text-muted-foreground">{t('invite_expires')}</dt>
					<dd><LocalTime iso={request.expires_at} /></dd>
				</ApprovalMore>
			</dl>
			<ApprovalClaim text={request.reason} by={claimBy(request)} />
		</ApprovalView>
		<div class="mt-6 grid gap-4">
			<p class="text-muted-foreground text-sm">{askedText(data.request, 'dbreq_safety')}</p>
			{#if guarded}
				<PasskeyNote
					{step}
					{busy}
					asks={t('dbreq_asks_passkey')}
					needs={t('db_shorter_passkey')}
					onAdded={() => void tick().then(() => document.getElementById('database-approve')?.focus())}
				/>
			{/if}
			<div class="flex flex-wrap gap-2">
				<form method="POST" action="?/approve" use:enhance={approve}>
					<Button id="database-approve" type="submit" disabled={busy || (guarded && !step.ready)}>{t(request.current ? 'appr_db_button_change' : 'appr_db_button')}</Button>
				</form>
				<form method="POST" action="?/decline" use:enhance={decline}>
					<Button type="submit" variant="outline" disabled={busy}>{t('req_decline')}</Button>
				</form>
			</div>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
