<script lang="ts">
	import { afterNavigate, invalidate, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { tick } from 'svelte';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { apiCall, failureMessage, isSignedOut } from '$lib/api';
	import { actImpact, commandEffects } from '$lib/approval-pages';
	import { sshWho } from '$lib/approval-who';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { t, textParts } from '$lib/i18n';
	import { commandHeld, commandIsFor, commandStateText, commandWhy, resultText } from '$lib/own-command';
	import { ownCommandPath } from '$lib/own-command-page';
	import { preparePrompt } from '$lib/passkey';
	import { PasskeyPrompt } from '$lib/passkey-step.svelte';
	import { signinLocation } from '$lib/safe-next';
	import { approvalFrom, approvalLink } from '$lib/ssh-access';
	import CommandText from './CommandText.svelte';

	let { data } = $props();

	const command = $derived(data.command);
	const path = $derived(ownCommandPath(page.params.id ?? ''));
	const pending = $derived(command?.state === 'pending');
	const mayApprove = $derived(pending && command?.blocked === '');
	const asleep = $derived(command?.relay.state === 'asleep');
	const held = $derived(command != null && commandHeld(command));
	const going = $derived(pending || command?.state === 'running');

	let sending = $state(false);
	let message = $state('');
	let forgetting = $state(false);

	// The page goes on by itself: the relay wakes up, the command ends.
	$effect(() => {
		if (!going) return;
		return startHostsRefresh({ doc: document, ms: 3_000, refresh: () => sending || invalidate('host:command') });
	});

	/** For Send: a passkey for this one result, prepared when the result is there to read. */
	const target = $derived(held && command ? `${command.command_id}/${command.output_hash}` : '');
	const prompt = $derived(target ? new PasskeyPrompt(() => preparePrompt('send_host_command', target)) : null);
	$effect(() => void prompt?.start());
	const busy = $derived(sending || prompt?.waiting === true);

	// After the first navigation, because the address can't be changed before it.
	afterNavigate(() => {
		if (!location.hash) return;
		const back = approvalFrom(location.hash);
		// The answer works once; a reload must not send it again.
		replaceState(location.pathname + location.search, {});
		if (!back || !command || !pending) return;
		if (commandIsFor(back.terms, command.command_id)) void send('approve', back);
		else message = t('cmd_other');
	});

	function failed(err: unknown) {
		if (isSignedOut(err)) location.assign(signinLocation(page.url));
		else message = failureMessage(err);
	}

	/** Sends the answer, then reads the page again, which shows what is true now. */
	async function send(step: 'approve' | 'decline' | 'send' | 'delete', body: object) {
		sending = true;
		message = '';
		try {
			await apiCall(fetch, `${path}/${step}`, { method: 'POST', body });
		} catch (err) {
			failed(err);
			if (step === 'send') void prompt?.start();
		}
		await invalidate('host:command');
		sending = false;
		await tick();
		document.getElementById('host-command-result')?.focus();
	}

	/** On to the page of its own where the passkey is asked for. */
	async function review() {
		if (sending || !command) return;
		sending = true;
		message = '';
		try {
			const link = approvalLink(await apiCall(fetch, `${path}/terms`, { method: 'POST', body: {} }), command.approve_at);
			if (link) return location.assign(link);
			message = t('ssh_bad_link');
		} catch (err) {
			failed(err);
		}
		sending = false;
	}

	async function sendOutput() {
		if (busy || !prompt || !command) return;
		// Read before the prompt: the passkey counts for the result that is shown now.
		const output_hash = command.output_hash;
		const credential = await prompt.ask();
		if (credential) await send('send', { output_hash, credential });
	}

	async function forget() {
		await send('delete', {});
		forgetting = false;
	}
</script>

<!-- Back from the approval page, a kept page starts over. -->
<svelte:window onpageshow={(event) => event.persisted && location.reload()} />

<svelte:head>
	<title>{t('cmd_title')} · Deploybot</title>
</svelte:head>

{#snippet facts(command: NonNullable<typeof data.command>)}
	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
		<dt class="text-muted-foreground">{t('ssh_address')}</dt>
		<dd class="font-mono wrap-anywhere" translate="no">{command.address}</dd>
		{#if command.client}
			<dt class="text-muted-foreground">{t('unlock_app')}</dt>
			<dd class="break-words" translate="no">{command.client.name}</dd>
			<dt class="text-muted-foreground">{t('unlock_connected')}</dt>
			<dd><LocalTime iso={command.client.connected_at} /></dd>
			<dt class="text-muted-foreground">{t('unlock_last_used')}</dt>
			<dd>{#if command.client.last_used_at}<LocalTime iso={command.client.last_used_at} />{:else}{t('unlock_never_used')}{/if}</dd>
		{/if}
		<dt class="text-muted-foreground">{t('invite_expires')}</dt>
		<dd><LocalTime iso={command.expires_at} /></dd>
	</dl>
{/snippet}

<PageBody>
	<PageHeader title={command ? t(pending ? 'cmd_title_host' : 'cmd_title_done', { host: command.host_name }) : t('cmd_title')} subtitle={t('cmd_page_about')} />
	<div id="host-command-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none" role="status">
		{#if message || data.message}
			<Notice tone="error"><MessageText text={message || (data.message ?? '')} /></Notice>
		{/if}
		{#if data.view === 'missing' || data.view === 'invalid'}
			<Notice tone="info">{t(data.view === 'missing' ? 'req_missing' : 'req_invalid')}</Notice>
		{:else if command && pending && command.blocked}
			<Notice tone="error"><MessageText text={command.blocked} /></Notice>
		{:else if command && mayApprove}
			{#if asleep}
				<Notice tone="warning">
					{t('cmd_asleep')}
					{#if command.relay.url}<a class="underline underline-offset-3" href={command.relay.url} target="_blank" rel="noreferrer">{t('ssh_asleep_link')}</a>{/if}
				</Notice>
			{/if}
			{#if command.client?.new}<Notice tone="warning">{t('unlock_new')}</Notice>{/if}
		{:else if command?.state === 'running'}
			<Notice tone="info">{t('cmd_running', { seconds: command.timeout_seconds })}</Notice>
		{:else if command}
			{#if command.changed.length > 0}
				<Notice tone="error">{t('cmd_changed')} <span class="font-mono wrap-anywhere" translate="no">{command.changed.join(', ')}</span></Notice>
			{/if}
			<Notice tone={command.state === 'failed' ? 'error' : held ? 'warning' : command.state === 'sent' ? 'success' : 'info'}>{commandStateText(command.state)} {commandWhy(command)}</Notice>
		{/if}
	</div>

	{#if command && pending}
		{@const impact = actImpact('command')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={sshWho(data, { ...command, projects: [] })} />
			{#if mayApprove}<ApprovalEffects title={t('appr_does')} effects={commandEffects(command)} />{/if}
			{#if mayApprove}<ApprovalMore>{@render facts(command)}</ApprovalMore>{:else}{@render facts(command)}{/if}
			<p class="text-muted-foreground text-sm">{t('unlock_own_words')}</p>
			<ApprovalClaim text={command.reason} />
		</ApprovalView>
	{/if}
	<!-- In full, always; the approval page shows it once more, and what is signed is the text there. -->
	{#if command?.command != null}<div class="mt-6"><CommandText id="cmd-text" label={t('cmd_command')} text={command.command} /></div>{/if}
	{#if command && pending}
		<section class="mt-6" aria-labelledby="cmd-code-label">
			<h2 id="cmd-code-label" class="text-sm font-medium">{t('unlock_code')}</h2>
			<p class="mt-1 font-mono text-2xl tracking-wider" translate="no">{command.code}</p>
			<p class="text-muted-foreground mt-1 text-sm">{t('unlock_code_help')}</p>
		</section>
		<div class="mt-6 grid gap-3">
			{#if mayApprove}<p class="text-muted-foreground text-sm">{t('ssh_review_about')}</p>{/if}
			<div class="flex flex-wrap gap-2">
				{#if mayApprove}<Button type="button" disabled={sending || asleep} onclick={review}>{t('ssh_review')}</Button>{/if}
				<Button type="button" variant="outline" disabled={sending} onclick={() => send('decline', {})}>{t('req_decline')}</Button>
			</div>
		</div>
	{/if}
	{#if command && !pending}
		<div class="mt-4 grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4">
			{#if command.result}
				<p class="text-sm font-medium">{resultText(command.result, command.timeout_seconds)}</p>
				{#if command.result.ended !== 'unknown' || command.result.stdout.head}<CommandText id="cmd-output" label={t('cmd_output')} text={command.result.stdout} />{/if}
				{#if command.result.stderr.head}<CommandText id="cmd-errors" label={t('cmd_errors')} text={command.result.stderr} />{/if}
			{/if}
			{#if held}
				<div class="grid gap-3">
					<p class="text-muted-foreground text-sm">{t('cmd_send_about')}</p>
					{#if command.delete_at}<p class="text-muted-foreground text-sm">{#each textParts('cmd_delete_at') as part, index (index)}{#if part.name}<LocalTime iso={command.delete_at} />{:else}{part.text}{/if}{/each}</p>{/if}
					{#if prompt}<PasskeyNote step={prompt} busy={sending} asks={t('cmd_send_asks')} needs={t('cmd_send_needs')} />{/if}
					<div class="flex flex-wrap gap-2">
						<Button type="button" disabled={busy || !prompt?.ready} onclick={sendOutput}>{t('cmd_send')}</Button>
						<Button type="button" variant="outline" disabled={busy} onclick={() => (forgetting = true)}>{t('cmd_delete')}</Button>
					</div>
					<Confirm bind:open={forgetting} title={t('cmd_delete_title')} message={t('cmd_delete_confirm')} confirmLabel={t('cmd_delete')} onconfirm={forget} />
				</div>
			{/if}
			<ApprovalClaim text={command.reason} />
		</div>
		<p class="mt-4 text-sm"><a class="underline underline-offset-3" href="/hosts/{command.host_id}?tab=ssh">{t('ssh_to_host')}</a></p>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
