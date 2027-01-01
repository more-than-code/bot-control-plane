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
	import { actImpact, restoreEffects } from '$lib/approval-pages';
	import { restoreWho } from '$lib/approval-who';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import DatabaseRunState from '$lib/components/DatabaseRunState.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import StopServices from '$lib/components/StopServices.svelte';
	import { backupText, runGoing } from '$lib/database-shape';
	import { formatAgo } from '$lib/format';
	import { applyAction, enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { PasskeyStep } from '$lib/passkey-step.svelte';
	import { canRestore, fromItself, fromProject, RESTORE_REQUEST_TEXT } from '$lib/restore-request';

	let { data, form } = $props();

	const request = $derived(data.request);
	const approved = $derived(form != null && 'approved' in form && form.approved === true);
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(askedMessage(data.request, form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message));
	const open = $derived(data.view === 'form' && request != null && !approved && !declined);
	const run = $derived(request?.run ?? null);
	const outcome = $derived(approved || declined || message || run || data.view === 'form' || data.view === 'error' ? null : askedText(data.request, RESTORE_REQUEST_TEXT[data.view]));
	// A safety copy put back in its own database also removes the schemas that its restore had added.
	const removes = $derived.by(() => {
		const backup = request?.backup;
		if (!request || backup?.kind !== 'restore' || !fromItself(request)) return '';
		const names = backup.other_schemas.join(t('common_list_separator'));
		const more = backup.other_schema_total - backup.other_schemas.length;
		if (more > 0) return t('restore_removes_more', { names, count: more });
		return names && t('restore_removes', { names });
	});
	const ready = $derived(request != null && canRestore(request));

	let typed = $state('');
	const named = $derived(request != null && typed.trim() === request.name);

	const step = new PasskeyStep();
	let sending = $state(false);
	const busy = $derived(step.waiting || sending);

	onMount(() => {
		if (open && ready) void step.start();
	});

	// A restore takes seconds to minutes, and services are stopped meanwhile: the page follows it to its end.
	const going = $derived(runGoing(run));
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
			document.getElementById('restore-result')?.focus();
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
	<title>{t('restore_title')} · Deploybot</title>
</svelte:head>

{#snippet problems(request: NonNullable<typeof data.request>)}
	{#if !request.target}
		<div class="mt-4"><Notice tone="error">{t('restore_no_target', { name: request.name })}</Notice></div>
	{:else if !request.backup}
		<div class="mt-4"><Notice tone="error">{t('restore_gone')}</Notice></div>
	{:else if request.missing.length > 0}
		<section class="mt-4" aria-labelledby="restore-missing">
			<Notice tone="error">
				<h2 id="restore-missing" class="font-medium">{t('restore_missing')}</h2>
				<ul class="mt-1 grid list-disc gap-1 pl-5">
					{#each request.missing as item (item.code)}<li class="break-words"><MessageText text={item.msg} /></li>{/each}
				</ul>
			</Notice>
		</section>
	{/if}
{/snippet}

<PageBody>
	<PageHeader title={request ? t('restore_title_name', { name: request.name, project: request.project_name }) : t('restore_title')} subtitle={askedText(data.request, 'restore_about')} />
	{#if open && request && !ready}<div data-problems>{@render problems(request)}</div>{/if}
	<div id="restore-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if outcome}
			<Notice tone="info">{outcome}</Notice>
		{/if}
		{#if approved}
			<Notice tone="info">{t('restore_started')}</Notice>
		{:else if declined}
			<Notice tone="info">{t('restore_declined_now')}</Notice>
		{/if}
	</div>

	{#if request && run && !open}
		<div class="mt-4 grid justify-items-start gap-2 text-sm" aria-live="polite">
			<DatabaseRunState {run} />
			<a class="inline-flex min-h-11 items-center underline underline-offset-3 wrap-anywhere" href="/projects/{request.project_id}?tab=databases">{t('dbreq_open', { project: request.project_name })}</a>
		</div>
	{/if}

	{#if open && request}
		{@const impact = actImpact('restore')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={restoreWho(data, request)} />
			{#if ready && request.backup}
				<ApprovalEffects title={t('appr_does')} effects={restoreEffects(request.name)} />
				<Notice tone="warning">{t('restore_warning', { name: request.name })} <LocalTime iso={request.backup.created_at} /></Notice>
			{/if}
			<dl class="grid gap-x-4 gap-y-0.5 text-sm max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2">
				{#if request.backup}
					<dt class="text-muted-foreground">{t('restore_backup')}</dt>
					<dd class="wrap-anywhere">
						<LocalTime iso={request.backup.created_at} /> <span class="font-medium">· {formatAgo(request.backup.created_at)}</span>
						<span class="text-muted-foreground block">{backupText(request.backup)}</span>
						{#if !fromItself(request)}
							<span class="block font-medium">{t('restore_from', { name: request.from_database, project: fromProject(request) })}</span>
						{/if}
					</dd>
				{/if}
				{#if request.target}
					<dt class="text-muted-foreground">{t('restore_replaces')}</dt>
					<dd class="wrap-anywhere">
						<span class="font-mono">{request.name}</span>{request.host_name ? ` · ${request.host_name}` : ''} · <span class="font-mono">{request.target.url_ref}</span>
						{#if removes}<span class="block font-medium">{removes}</span>{/if}
					</dd>
				{/if}
				<ApprovalMore>
					<dt class="text-muted-foreground">{t('invite_expires')}</dt>
					<dd><LocalTime iso={request.expires_at} /></dd>
				</ApprovalMore>
			</dl>
			<ApprovalClaim text={request.reason} by={claimBy(request)} />
		</ApprovalView>

		<form id="restore-form" method="POST" action="?/approve" class="mt-6 grid gap-4" use:enhance={approve}>
			{#if ready}
				<StopServices services={request.services} title={t('restore_services')} help={t('restore_services_help')} disabled={busy} />
				<div class="grid gap-1.5 sm:max-w-sm">
					<Label for="restore-name">{t('restore_type_name', { name: request.name })}</Label>
					<Input id="restore-name" name="name" bind:value={typed} required maxlength={24} autocomplete="off" autocapitalize="none" spellcheck="false" />
				</div>
				<PasskeyNote
					{step}
					{busy}
					asks={t('restore_asks_passkey')}
					needs={t('restore_needs_passkey')}
					onAdded={() => void tick().then(() => document.getElementById('restore-approve')?.focus())}
				/>
			{/if}
			<div class="flex flex-wrap gap-2">
				{#if ready}<Button id="restore-approve" type="submit" variant="destructive" disabled={busy || !named || !step.ready}>{t('db_restore')}</Button>{/if}
				<Button type="submit" form="restore-decline" variant="outline" disabled={busy}>{t('req_decline')}</Button>
			</div>
		</form>
		<form id="restore-decline" method="POST" action="?/decline" class="hidden" use:enhance={decline}></form>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
