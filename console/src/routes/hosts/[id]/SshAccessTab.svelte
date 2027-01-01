<script lang="ts">
	import ArrowRight from '@lucide/svelte/icons/arrow-right';
	import Power from '@lucide/svelte/icons/power';
	import SquareTerminal from '@lucide/svelte/icons/square-terminal';
	import { tick } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import { afterNavigate, invalidateAll, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { apiCall, failureMessage, isSignedOut } from '$lib/api';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { formatWhen } from '$lib/format';
	import { t } from '$lib/i18n';
	import { COMMAND_TONE, commandHeld, commandWhy } from '$lib/own-command';
	import type { OwnCommand } from '$lib/own-command-shape';
	import { signinLocation } from '$lib/safe-next';
	import { approvalFrom, approvalLink, parseSshAccess, relayNeedsFile, sessionActive, SESSION_TONE, sessionBadgeText, sessionWhy, turnOnIsFor, type SshAccess, type SshSession } from '$lib/ssh-access';
	import { terminalKey } from '$lib/terminal-key';
	import { tableUrl } from '$lib/table-url';
	import { timeZoneSource } from '$lib/time-zone';
	import { actionUrlFrom } from '$lib/url';
	import OpenTerminal from './OpenTerminal.svelte';
	import SessionLog from './SessionLog.svelte';

	/** Who can get in to this host over SSH, and what was done (api-v1 v1.135). */
	let { ssh, message = null, hostId, hostName }: { ssh: SshAccess | null; message?: string | null; hostId: string; hostName: string } = $props();

	const path = $derived(`/v1/hosts/${hostId}/ssh-access`);
	const turnOn = $derived(ssh?.state === 'off' ? ssh.turn_on : null);
	const asleep = $derived(ssh?.relay.state === 'asleep');
	let sending = $state(false);
	let result = $state<{ tone: 'error' | 'info'; text: string } | null>(null);

	const terminal = $derived(ssh?.state === 'on' && ssh.terminal?.allowed ? ssh.terminal : null);
	// With a sleeping relay the page goes on by itself once it is awake.
	$effect(() => {
		if (!(turnOn?.allowed || terminal) || !asleep) return;
		return startHostsRefresh({
			doc: document,
			ms: 5_000,
			refresh: async () => {
				if (!sending && parseSshAccess(await apiCall(fetch, path))?.relay.state === 'awake') await invalidateAll();
			}
		});
	});

	// Back from the approval page, after the first navigation, because the address can't be changed before it.
	afterNavigate(() => {
		const back = approvalFrom(location.hash);
		if (!back) return;
		// The answer works once; a reload must not send it again.
		replaceState(location.pathname + location.search, {});
		if (turnOnIsFor(back.terms, hostId)) void send(back);
		else result = { tone: 'error', text: t('ssh_other_host') };
	});

	function failed(err: unknown) {
		if (isSignedOut(err)) location.assign(signinLocation(page.url));
		else result = { tone: 'error', text: failureMessage(err) };
	}

	/** Passes the answer on, then reads the page again, which shows what is true now. */
	async function send(back: object) {
		sending = true;
		result = null;
		try {
			await apiCall(fetch, `${path}/on`, { method: 'POST', body: back });
			result = { tone: 'info', text: t('ssh_turned_on') };
		} catch (err) {
			failed(err);
		}
		await invalidateAll();
		sending = false;
		await tick();
		document.getElementById('ssh-result')?.focus();
	}

	/** On to the page of its own where the passkey is asked for. */
	async function approve() {
		if (sending || !turnOn) return;
		sending = true;
		result = null;
		try {
			const link = approvalLink(await apiCall(fetch, `${path}/on/terms`, { method: 'POST', body: {} }), turnOn.approve_at);
			if (link) return location.assign(link);
			result = { tone: 'error', text: t('ssh_bad_link') };
		} catch (err) {
			failed(err);
		}
		sending = false;
		await tick();
		document.getElementById('ssh-result')?.focus();
	}

	const columns = $derived<Column<SshSession>[]>([
		{ key: 'when', label: t('ssh_when'), sortable: true, value: (row) => row.created_at },
		{ key: 'state', label: t('common_status'), value: (row) => row.state, class: 'whitespace-normal break-words' },
		{ key: 'who', label: t('sql_who'), value: (row) => row.client_name, class: 'whitespace-normal break-words' },
		{ key: 'reason', label: t('ssh_reason'), value: (row) => row.reason, class: 'whitespace-normal break-words' },
		{ key: 'minutes', label: t('ssh_length'), value: (row) => row.minutes },
		{ key: 'actions', label: t('common_actions'), srLabel: true }
	]);
	const table = tableUrl('sshsessions');
	/** The newest few, which the API lists first; a button opens the whole list. What goes on or waits stays in view. */
	const FIRST_ROWS = 3;
	const PAGE_ROWS = 10;
	const commandGoes = (row: OwnCommand) => row.state === 'running' || commandHeld(row);
	const sessionWaitsOrGoes = (row: SshSession) => row.state === 'pending' || sessionActive(row);
	const zones = timeZoneSource();
	const commandColumns = $derived<Column<OwnCommand>[]>([
		{ key: 'when', label: t('ssh_when'), sortable: true, value: (row) => row.created_at },
		{ key: 'state', label: t('common_status'), value: (row) => row.state, class: 'whitespace-normal break-words' },
		{ key: 'who', label: t('sql_who'), value: (row) => row.client_name, class: 'whitespace-normal break-words' },
		{ key: 'reason', label: t('ssh_reason'), value: (row) => row.reason, class: 'whitespace-normal break-words' },
		{ key: 'actions', label: t('common_actions'), srLabel: true }
	]);
</script>

<!-- Back from the approval page, a kept page starts over. -->
<svelte:window onpageshow={(event) => event.persisted && location.reload()} />

<section class="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4" aria-labelledby="ssh-heading">
	<h2 id="ssh-heading" class="text-lg font-semibold tracking-tight">{t('ssh_heading')}</h2>
	<p class="text-muted-foreground max-w-prose text-sm">{t(ssh?.one_command ? 'cmd_about' : 'ssh_about')}</p>
	{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
	<div id="ssh-result" tabindex="-1" class="rounded-md outline-none empty:hidden" role="status">{#if result}<Notice tone={result.tone}><MessageText text={result.text} /></Notice>{/if}</div>
	{#if ssh}
		<div class="flex flex-wrap items-center gap-2" role="status">
			<StatusBadge status={ssh.state === 'on' ? 'up' : 'stopped'} text={t(`ssh_access_${ssh.state}`)} />
			{#if ssh.since}<span class="text-muted-foreground text-sm">{t('ssh_since')} <LocalTime iso={ssh.since} /></span>{/if}
		</div>
		{#if ssh.problem}<Notice tone="error"><MessageText text={ssh.problem} /></Notice>{/if}
		{#if ssh.state === 'not_set_up'}
			<p class="text-sm">{t('ssh_not_set_up_about')}</p>
		{:else}
			<dl class="grid gap-x-4 gap-y-0.5 text-sm max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2">
				<dt class="text-muted-foreground">{t('ssh_last_login')}</dt>
				<dd>{#if ssh.last_login_at}<LocalTime iso={ssh.last_login_at} />{:else}{t('ssh_never')}{/if}</dd>
				<dt class="text-muted-foreground">{t('ssh_address')}</dt>
				<dd class="font-mono break-all" translate="no">{ssh.address}</dd>
				<dt class="text-muted-foreground">{t('ssh_key')}</dt>
				<dd class="font-mono break-all" translate="no">{ssh.fingerprint}</dd>
				<dt class="text-muted-foreground">{t('ssh_from')}</dt>
				<dd class="font-mono break-all" translate="no">{ssh.relay_address}</dd>
				<dt class="text-muted-foreground">{t('ssh_relay')}</dt>
				<dd>{t(`ssh_relay_${ssh.relay.state}`)}</dd>
			</dl>
			<p class="text-muted-foreground max-w-prose text-sm">{t('ssh_last_login_about')}</p>
		{/if}
		{#if ssh.state === 'on'}
			<div>
				<ConfirmAction
					id="ssh-off"
					action={actionUrlFrom(page.url, 'sshAccessOff')}
					label={t('ssh_turn_off')}
					confirmLabel={t('ssh_turn_off')}
					message={t(relayNeedsFile(ssh.relay) ? 'ssh_turn_off_confirm_file' : 'ssh_turn_off_confirm', { host: hostName })}
					icon={Power}
					destructive
				/>
			</div>
		{:else if ssh.state === 'off'}
			<p class="max-w-prose text-sm">{t('ssh_off_about')}</p>
			{#if !turnOn}
				<p class="max-w-prose text-sm">{t('ssh_turn_on_file')}</p>
			{:else if !turnOn.allowed}
				<p class="max-w-prose text-sm">{t('ssh_turn_on_owner')}</p>
			{:else}
				{#if asleep}
					<Notice tone="warning">
						{t('ssh_turn_on_asleep')}
						{#if ssh.relay.url}<a class="underline underline-offset-3" href={ssh.relay.url} target="_blank" rel="noreferrer">{t('ssh_asleep_link')}</a>{/if}
					</Notice>
				{:else if turnOn.blocked}
					<Notice tone="error"><MessageText text={turnOn.blocked} /></Notice>
				{/if}
				<div class="grid gap-2">
					<div>
						<Button type="button" variant="outline" size="sm" disabled={sending || asleep || turnOn.blocked !== ''} onclick={approve}><Power class="size-4" />{t(sending ? 'ssh_turning_on' : 'ssh_turn_on')}</Button>
					</div>
					<p class="text-muted-foreground max-w-prose text-sm">{t('ssh_turn_on_about')}</p>
				</div>
			{/if}
			<div class="grid min-w-0 gap-2">
				<p class="max-w-prose text-sm">{t('ssh_removal_about')}</p>
				<CommandBlock command={ssh.removal} label={t('ssh_removal_copy')} ariaLabel={t('ssh_removal')} />
			</div>
		{/if}
		{#if terminal}<OpenTerminal {hostId} {terminal} relay={ssh.relay} />{/if}
		<h3 class="mt-2 font-semibold">{t(ssh.one_command ? 'cmd_list' : 'ssh_sessions')}</h3>
		{#if ssh.omitted > 0}<p class="text-muted-foreground text-sm">{t('common_rows_omitted', { count: ssh.omitted })}</p>{/if}
		{#if ssh.one_command}
			<DataTable
				rows={ssh.commands}
				columns={commandColumns}
				label={t('cmd_list')}
				rowKey={(row) => row.command_id}
				limit={FIRST_ROWS}
				keep={commandGoes}
				pageSize={PAGE_ROWS}
				bind:sort={() => table.sort, (next) => (table.sort = next)}
				bind:page={() => table.page, (next) => (table.page = next)}
			>
				{#snippet empty()}{t('cmd_list_none')}{/snippet}
				{#snippet cell(row, column)}
					{#if column.key === 'when'}
						<LocalTime iso={row.started_at ?? row.created_at} />
					{:else if column.key === 'state'}
						<StatusBadge status={COMMAND_TONE[row.state]} text={t(`cmd_badge_${row.state}`)} />
						{#if commandWhy(row)}<span class="text-muted-foreground block text-sm">{commandWhy(row)}</span>{/if}
					{:else if column.key === 'who'}
						{t('sql_by_agent', { agent: row.client_name || t('prot_an_agent'), person: row.user_name || t('sql_by_gone') })}
					{:else if column.key === 'reason'}
						<bdi>{row.reason}</bdi>
					{:else}
						<RowAction label={t('cmd_open', { time: formatWhen(row.started_at ?? row.created_at, zones?.current) })} icon={ArrowRight} href="/host-command/{row.command_id}" />
					{/if}
				{/snippet}
			</DataTable>
		{:else}
			<DataTable
				rows={ssh.sessions}
				{columns}
				label={t('ssh_sessions')}
				rowKey={(row) => row.session_id}
				limit={FIRST_ROWS}
				keep={sessionWaitsOrGoes}
				pageSize={PAGE_ROWS}
				bind:sort={() => table.sort, (next) => (table.sort = next)}
				bind:page={() => table.page, (next) => (table.page = next)}
			>
				{#snippet empty()}{t('ssh_sessions_none')}{/snippet}
				{#snippet cell(row, column)}
					{#if column.key === 'when'}
						<LocalTime iso={row.opened_at ?? row.created_at} />
					{:else if column.key === 'state'}
						<StatusBadge status={SESSION_TONE[row.state]} text={sessionBadgeText(row.state)} />
						{#if sessionWhy(row)}<span class="text-muted-foreground block text-sm">{sessionWhy(row)}</span>{/if}
					{:else if column.key === 'who'}
						{#if row.kind === 'terminal'}<bdi>{row.user_name || t('sql_by_gone')}</bdi>{:else}{t('sql_by_agent', { agent: row.client_name || t('prot_an_agent'), person: row.user_name || t('sql_by_gone') })}{/if}
					{:else if column.key === 'reason'}
						{#if row.kind === 'terminal'}{t('term_kind')}{:else}<bdi>{row.reason}</bdi>{/if}
					{:else if column.key === 'minutes'}
						{t('ssh_minutes', { minutes: row.minutes })}
					{:else if row.opened_at && row.kind === 'agent'}
						<SessionLog session={row} />
					{:else if row.kind === 'terminal' && sessionWaitsOrGoes(row) && terminalKey(row.session_id)}
						<RowAction label={t('term_back')} icon={SquareTerminal} href="/host-session/{row.session_id}" />
					{/if}
				{/snippet}
			</DataTable>
		{/if}
	{/if}
</section>
