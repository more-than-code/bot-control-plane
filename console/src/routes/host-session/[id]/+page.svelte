<script lang="ts">
	import { afterNavigate, invalidate, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { tick } from 'svelte';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { apiCall, failureMessage, isSignedOut } from '$lib/api';
	import { actImpact, sshEffects } from '$lib/approval-pages';
	import { sshWho } from '$lib/approval-who';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { hostSessionPath } from '$lib/host-session-page';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { t, textParts } from '$lib/i18n';
	import { signinLocation } from '$lib/safe-next';
	import { forgetTerminal, terminalKey } from '$lib/terminal-key';
	import HostTerminal from './HostTerminal.svelte';
	import SessionMonitor from './SessionMonitor.svelte';
	import { approvalFrom, approvalIsFor, approvalLink, sessionActive, sessionStateText, sessionWhy } from '$lib/ssh-access';

	let { data } = $props();

	const session = $derived(data.session);
	const path = $derived(hostSessionPath(page.params.id ?? ''));
	const pending = $derived(session?.state === 'pending');
	/** The person types here themselves (api-v1 v1.155), only in the tab that asked for it. */
	const terminal = $derived(session?.kind === 'terminal');
	let refused = $state(false);
	const key = $derived(terminal && !refused && session ? terminalKey(session.session_id) : null);
	/** Once this tab has shown the terminal, it stays to read after the end. */
	let shown = $state(false);
	$effect(() => {
		if (key && session?.state === 'open') shown = true;
	});
	const mayApprove = $derived(pending && session?.blocked === '' && (!terminal || key !== null));
	const asleep = $derived(session?.relay.state === 'asleep');
	/** The monitor reads for itself once the session is open. */
	const going = $derived(pending || session?.state === 'opening');

	let sending = $state(false);
	let message = $state('');

	// The page goes on by itself: the relay wakes up, the login is done, the session ends.
	$effect(() => {
		if (!going) return;
		return startHostsRefresh({ doc: document, ms: 3_000, refresh: () => sending || invalidate('host:session') });
	});

	// After the first navigation, because the address can't be changed before it.
	afterNavigate(() => {
		if (!location.hash) return;
		const back = approvalFrom(location.hash);
		// The answer works once; a reload must not send it again.
		replaceState(location.pathname + location.search, {});
		if (!back || !session || !pending) return;
		if (!approvalIsFor(back.terms, session.session_id)) message = t('ssh_other_session');
		// In another tab than the one that asked, the page says so itself.
		else if (!terminal || key) void send('approve', back);
	});

	function failed(err: unknown) {
		if (isSignedOut(err)) location.assign(signinLocation(page.url));
		else message = failureMessage(err);
	}

	/** Sends the answer, then reads the page again, which shows what is true now. */
	async function send(step: 'approve' | 'decline' | 'end', body: object) {
		sending = true;
		message = '';
		try {
			await apiCall(fetch, `${path}/${step}`, { method: 'POST', body, sessionKey: step === 'approve' ? (key ?? undefined) : undefined });
		} catch (err) {
			failed(err);
		}
		await invalidate('host:session');
		sending = false;
		await tick();
		document.getElementById('host-session-result')?.focus();
	}

	/** On to the page of its own where the passkey is asked for. */
	async function review() {
		if (sending || !session) return;
		sending = true;
		message = '';
		try {
			const link = approvalLink(await apiCall(fetch, `${path}/terms`, { method: 'POST', body: {}, sessionKey: key ?? undefined }), session.approve_at);
			if (link) return location.assign(link);
			message = t('ssh_bad_link');
		} catch (err) {
			failed(err);
		}
		sending = false;
	}
</script>

<!-- Back from the approval page, a kept page starts over. -->
<svelte:window onpageshow={(event) => event.persisted && location.reload()} />

<svelte:head>
	<title>{terminal && session ? t('term_title', { host: session.host_name }) : t('ssh_title')} · Deploybot</title>
</svelte:head>

{#snippet facts(session: NonNullable<typeof data.session>)}
	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
		<dt class="text-muted-foreground">{t('ssh_address')}</dt>
		<dd class="font-mono wrap-anywhere" translate="no">{session.address}</dd>
		{#if session.client}
			<dt class="text-muted-foreground">{t('unlock_app')}</dt>
			<dd class="break-words" translate="no">{session.client.name}</dd>
			<dt class="text-muted-foreground">{t('unlock_connected')}</dt>
			<dd><LocalTime iso={session.client.connected_at} /></dd>
			<dt class="text-muted-foreground">{t('unlock_last_used')}</dt>
			<dd>{#if session.client.last_used_at}<LocalTime iso={session.client.last_used_at} />{:else}{t('unlock_never_used')}{/if}</dd>
		{/if}
		<dt class="text-muted-foreground">{t('invite_expires')}</dt>
		<dd><LocalTime iso={session.expires_at} /></dd>
	</dl>
{/snippet}

{#snippet answers()}
	<div class="flex flex-wrap gap-2">
		{#if mayApprove}<Button type="button" disabled={sending || asleep} onclick={review}>{t('ssh_review')}</Button>{/if}
		<Button type="button" variant="outline" disabled={sending} onclick={() => send('decline', {})}>{t('req_decline')}</Button>
	</div>
{/snippet}

{#if session && key && (shown || session.state === 'open')}
	{#key session.session_id}
		<HostTerminal
			{session}
			sessionKey={key}
			disabled={sending}
			{message}
			onend={() => send('end', {})}
			onrefused={() => {
				forgetTerminal(session.session_id);
				refused = true;
			}}
		/>
	{/key}
{:else}
<PageBody>
	<PageHeader title={session ? t(terminal ? 'term_title' : pending ? 'ssh_title_host' : 'ssh_title_monitor', { host: session.host_name }) : t('ssh_title')} subtitle={t(terminal ? 'term_about' : 'ssh_page_about')} />
	<div id="host-session-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none" role="status">
		{#if message || data.message}
			<Notice tone="error"><MessageText text={message || (data.message ?? '')} /></Notice>
		{/if}
		{#if data.view === 'missing' || data.view === 'invalid'}
			<Notice tone="info">{t(data.view === 'missing' ? 'req_missing' : 'req_invalid')}</Notice>
		{:else if session && pending && terminal && !key}
			<Notice tone="info">{t('term_other_pending')}</Notice>
		{:else if session && pending && session.blocked}
			<Notice tone="error"><MessageText text={session.blocked} /></Notice>
		{:else if session && mayApprove}
			{#if asleep}
				<Notice tone="warning">
					{t('ssh_asleep')}
					{#if session.relay.url}<a class="underline underline-offset-3" href={session.relay.url} target="_blank" rel="noreferrer">{t('ssh_asleep_link')}</a>{/if}
				</Notice>
			{/if}
			{#if session.client?.new}<Notice tone="warning">{t('unlock_new')}</Notice>{/if}
		{:else if session?.state === 'opening'}
			<Notice tone="info">{t('ssh_opening')}</Notice>
		{:else if session?.state === 'open'}
			<Notice tone="warning">{#each textParts('ssh_open_until') as part, index (index)}{#if part.name}<LocalTime iso={session.ends_at} />{:else}{part.text}{/if}{/each}</Notice>
			{#if terminal}
				<Notice tone="info">{t('term_other_open')}</Notice>
				{#if session.away_until}<Notice tone="info">{#each textParts('term_away') as part, index (index)}{#if part.name}<LocalTime iso={session.away_until} />{:else}{part.text}{/if}{/each}</Notice>{/if}
			{/if}
		{:else if session}
			<Notice tone={session.state === 'failed' ? 'error' : 'info'}>{sessionStateText(session.state)} {sessionWhy(session)}</Notice>
		{/if}
	</div>

	{#if session && terminal && !pending}
		<div class="mt-4 grid min-w-0 gap-3">
			{#if sessionActive(session)}
				<div><Button type="button" variant="destructive" disabled={sending} onclick={() => send('end', {})}>{t('ssh_end')}</Button></div>
				<p class="text-muted-foreground text-sm">{t('term_end_about')}</p>
			{/if}
		</div>
	{:else if session && !pending}
		<div class="mt-4 grid min-w-0 gap-4">
			{#if session.opened_at || session.state === 'opening'}
				{#key session.session_id}<SessionMonitor id={page.params.id ?? ''} {session} disabled={sending} onend={() => send('end', {})} onchanged={() => invalidate('host:session')} />{/key}
			{/if}
			{#if sessionActive(session)}<p class="text-muted-foreground text-sm">{t('ssh_end_about')}</p>{/if}
			<ApprovalClaim text={session.reason} />
		</div>
	{/if}

	{#if session && terminal && pending}
		<div class="mt-4 grid gap-4">
			{@render facts(session)}
			{#if mayApprove}<p class="text-muted-foreground text-sm">{t('ssh_review_about')}</p>{/if}
			{@render answers()}
		</div>
	{:else if session && pending}
		{@const impact = actImpact('ssh')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={sshWho(data, session)} />
			{#if mayApprove}<ApprovalEffects title={t('appr_does')} effects={sshEffects(session)} />{/if}
			{#if mayApprove}<ApprovalMore>{@render facts(session)}</ApprovalMore>{:else}{@render facts(session)}{/if}
			<p class="text-muted-foreground text-sm">{t('unlock_own_words')}</p>
			<ApprovalClaim text={session.reason} />
		</ApprovalView>
		<section class="mt-6" aria-labelledby="ssh-code-label">
			<h2 id="ssh-code-label" class="text-sm font-medium">{t('unlock_code')}</h2>
			<p class="mt-1 font-mono text-2xl tracking-wider" translate="no">{session.code}</p>
			<p class="text-muted-foreground mt-1 text-sm">{t('unlock_code_help')}</p>
		</section>
		<div class="mt-6 grid gap-3">
			{#if mayApprove}<p class="text-muted-foreground text-sm">{t('ssh_review_about')}</p>{/if}
			{@render answers()}
		</div>
	{/if}
	{#if session && !pending}
		<p class="mt-4 text-sm"><a class="underline underline-offset-3" href="/hosts/{session.host_id}?tab=ssh">{t('ssh_to_host')}</a></p>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
{/if}
