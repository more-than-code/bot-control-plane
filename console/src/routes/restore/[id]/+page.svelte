<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { onMount, tick } from 'svelte';
	import { ApprovalWho } from '@more-than-code/product-kit-web/approval';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { restoreWho } from '$lib/approval-who';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import DatabaseRunState from '$lib/components/DatabaseRunState.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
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
	const message = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message);
	const open = $derived(data.view === 'form' && request != null && !approved && !declined);
	const run = $derived(request?.run ?? null);
	const outcome = $derived(approved || declined || message || run || data.view === 'form' || data.view === 'error' ? null : t(RESTORE_REQUEST_TEXT[data.view]));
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

	// Starts with what the request suggests and what takes the connection URL. A change stays when the page loads again.
	let changed = $state<Record<string, boolean>>({});
	const ticked = $derived((request?.services ?? []).filter((service) => changed[service.name] ?? (service.uses || service.suggested)).map((service) => service.name));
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

<PageBody>
	<PageHeader title={request ? t('restore_title_name', { name: request.name, project: request.project_name }) : t('restore_title')} subtitle={t('restore_about')} />
	{#if open && request}<ApprovalWho who={restoreWho(data, request)} />{/if}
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
		<dl class="mt-4 grid gap-x-4 gap-y-0.5 text-sm max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2">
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
			<dt class="text-muted-foreground">{t('invite_expires')}</dt>
			<dd><LocalTime iso={request.expires_at} /></dd>
		</dl>
		{#if request.reason !== ''}
			<section class="mt-4" aria-labelledby="restore-reason-label">
				<h2 id="restore-reason-label" class="text-sm font-medium">{t('req_agent_note')}</h2>
				<!-- Plain text: Svelte escapes it, and it is never a link. -->
				<p class="text-muted-foreground mt-1 text-sm break-words whitespace-pre-wrap">{request.reason}</p>
			</section>
		{/if}

		{#if !request.target}
			<div class="mt-4"><Notice tone="error">{t('restore_no_target', { name: request.name })}</Notice></div>
		{:else if !request.backup}
			<div class="mt-4"><Notice tone="error">{t('restore_gone')}</Notice></div>
		{:else if request.missing.length > 0}
			<section class="mt-4 text-sm" aria-labelledby="restore-missing">
				<h2 id="restore-missing" class="font-medium">{t('restore_missing')}</h2>
				<ul class="mt-1 grid list-disc gap-1 pl-5">
					{#each request.missing as item (item.code)}<li class="break-words"><MessageText text={item.msg} /></li>{/each}
				</ul>
			</section>
		{:else}
			<div class="mt-4 grid gap-2">
				<Notice tone="warning">{t('restore_warning', { name: request.name })} <LocalTime iso={request.backup.created_at} /></Notice>
				<p class="text-muted-foreground text-sm">{t('restore_safety')}</p>
			</div>
		{/if}

		<form id="restore-form" method="POST" action="?/approve" class="mt-6 grid gap-4" use:enhance={approve}>
			{#if ready}
				<div class="grid gap-1" role="group" aria-labelledby="restore-services" aria-describedby="restore-services-help">
					<h2 id="restore-services" class="text-sm font-medium">{t('restore_services')}</h2>
					<p id="restore-services-help" class="text-muted-foreground text-sm">{t(request.services.length > 0 ? 'restore_services_help' : 'restore_services_none')}</p>
					{#each request.services as service (service.name)}
						<Label class="flex min-h-11 min-w-0 items-center gap-2 font-normal">
							<Checkbox checked={ticked.includes(service.name)} disabled={busy} onCheckedChange={(on) => (changed[service.name] = on === true)} />
							<span class="min-w-0 wrap-anywhere">
								<span class="font-mono">{service.name}</span>
								<span class="text-muted-foreground"> · {service.hosts.join(t('common_list_separator'))}{service.uses ? ` · ${t('restore_uses')}` : ''}</span>
							</span>
						</Label>
					{/each}
					{#each ticked as name (name)}<Input type="hidden" name="service" value={name} />{/each}
				</div>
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
