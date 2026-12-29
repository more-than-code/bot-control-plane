<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount, tick } from 'svelte';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalStory, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { apiCall, ApiError, failureMessage, isSignedOut } from '$lib/api';
	import { actImpact, requestStory, sqlEffects } from '$lib/approval-pages';
	import { sqlWho } from '$lib/approval-who';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { t, textParts, type TextKey } from '$lib/i18n';
	import { prepareAssertion } from '$lib/passkey';
	import { PasskeyPrompt } from '$lib/passkey-step.svelte';
	import { signinLocation } from '$lib/safe-next';
	import type { SetupStatus } from '$lib/setup-story';
	import { sqlRequestTitle, type SqlRequestView } from '$lib/sql-request';
	import { sqlRequestPath } from '$lib/sql-request-page';

	let { data } = $props();

	const request = $derived(data.request);
	const path = $derived(sqlRequestPath(page.params.id ?? ''));
	const open = $derived(data.view === 'form' && request != null);
	const mayApprove = $derived(open && request?.blocked === '');

	const status = $derived<SetupStatus | null>(open ? 'pending' : data.view === 'approved' || data.view === 'declined' || data.view === 'expired' ? data.view : null);
	const story = $derived(status && request ? requestStory(status, t('appr_story_sql', { minutes: request.minutes }), t('appr_story_can_read'), request.reason) : null);

	const OUTCOMES: Partial<Record<SqlRequestView, TextKey>> = {
		ended: 'sqlreq_ended',
		declined: 'sqlreq_declined',
		expired: 'setup_expired',
		missing: 'req_missing',
		invalid: 'req_invalid'
	};
	const outcome = $derived(OUTCOMES[data.view]);

	const prompt = new PasskeyPrompt(() => prepareAssertion(`${path}/challenge`));
	let sending = $state(false);
	let message = $state('');
	const busy = $derived(sending || prompt.waiting);

	onMount(() => {
		if (mayApprove) void prompt.start();
	});

	/** Sends the answer, then reads the page again, which shows what is true now. */
	async function send(step: 'approve' | 'decline', body: object) {
		sending = true;
		message = '';
		try {
			await apiCall(fetch, `${path}/${step}`, { method: 'POST', body });
			await invalidateAll();
		} catch (err) {
			if (isSignedOut(err)) return location.assign(signinLocation(page.url));
			message = failureMessage(err);
			if (err instanceof ApiError && (err.code === 'conflict' || err.code === 'not_found')) await invalidateAll();
			else void prompt.start();
		} finally {
			sending = false;
		}
		await tick();
		document.getElementById('sql-request-result')?.focus();
	}

	async function approve() {
		if (busy) return;
		const credential = await prompt.ask();
		if (credential) await send('approve', { credential });
	}
</script>

<svelte:head>
	<title>{t('sqlreq_title')} · Deploybot</title>
</svelte:head>

{#snippet app(request: NonNullable<typeof data.request>)}
	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
		<!-- The app chose its name: Svelte escapes it, and it is never a link. -->
		<dt class="text-muted-foreground">{t('sql_login')}</dt>
		<dd class="wrap-anywhere">{t(request.login.which === 'read' ? 'sql_login_read' : 'sql_login_full', { ref: request.login.ref })}</dd>
		<dt class="text-muted-foreground">{t('unlock_app')}</dt>
		<dd class="break-words" translate="no">{request.client.name}</dd>
		<dt class="text-muted-foreground">{t('unlock_connected')}</dt>
		<dd><LocalTime iso={request.client.connected_at} /></dd>
		<dt class="text-muted-foreground">{t('unlock_last_used')}</dt>
		<dd>{#if request.client.last_used_at}<LocalTime iso={request.client.last_used_at} />{:else}{t('unlock_never_used')}{/if}</dd>
		<dt class="text-muted-foreground">{t('invite_expires')}</dt>
		<dd><LocalTime iso={request.expires_at} /></dd>
	</dl>
{/snippet}

<PageBody>
	<PageHeader title={request ? sqlRequestTitle(request) : t('sqlreq_title')} subtitle={t('unlock_about')} />
	<div id="sql-request-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message || data.message}
			<Notice tone="error"><MessageText text={message || (data.message ?? '')} /></Notice>
		{/if}
		{#if data.view === 'approved' && request}
			<Notice tone="success">{#each textParts('sqlreq_approved') as part, index (index)}{#if part.name}<LocalTime iso={request.until} />{:else}{part.text}{/if}{/each}</Notice>
		{:else if outcome}
			<Notice tone="info">{t(outcome)}</Notice>
		{:else if open && request?.blocked}
			<Notice tone="error"><MessageText text={request.blocked} /></Notice>
		{/if}
		{#if mayApprove}
			<Notice tone="warning">{t('sqlreq_sees')}</Notice>
		{/if}
		{#if mayApprove && request?.client.new}
			<Notice tone="warning">{t('unlock_new')}</Notice>
		{/if}
	</div>

	{#if story && status && !open}<ApprovalStory class="mt-4" {story} {status} />{/if}

	{#if request && open}
		{@const impact = actImpact('sql')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={sqlWho(data, request)} {story} />
			{#if mayApprove}<ApprovalEffects title={t('appr_does')} effects={sqlEffects(request)} />{/if}
			<!-- Who may only decline has these facts to go by; the rows are not shown to them. -->
			{#if mayApprove}<ApprovalMore>{@render app(request)}</ApprovalMore>{:else}{@render app(request)}{/if}
			<p class="text-muted-foreground text-sm">{t('unlock_own_words')}</p>
			<ApprovalClaim text={request.reason} />
		</ApprovalView>
		<section class="mt-6" aria-labelledby="sql-code-label">
			<h2 id="sql-code-label" class="text-sm font-medium">{t('unlock_code')}</h2>
			<p class="mt-1 font-mono text-2xl tracking-wider" translate="no">{request.code}</p>
			<p class="text-muted-foreground mt-1 text-sm">{t('unlock_code_help')}</p>
		</section>
		<div class="mt-6 grid gap-4">
			{#if mayApprove}
				<PasskeyNote step={prompt} busy={sending} asks={t('bstore_asks_passkey')} needs={t('unlock_needs')} />
			{/if}
			<div class="flex flex-wrap gap-2">
				{#if mayApprove}
					<Button type="button" disabled={busy || !prompt.ready} onclick={approve}>{t('sqlreq_approve', { minutes: request.minutes })}</Button>
				{/if}
				<Button type="button" variant="outline" disabled={busy} onclick={() => send('decline', {})}>{t('req_decline')}</Button>
			</div>
		</div>
	{/if}
	{#if request && (data.view === 'approved' || data.view === 'ended')}
		<p class="mt-4 text-sm"><a class="underline underline-offset-3" href="/projects/{request.project_id}/databases/{request.database}/sql">{t('sqlreq_open')}</a></p>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
