<script lang="ts">
	import Power from '@lucide/svelte/icons/power';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { page } from '$app/state';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { t } from '$lib/i18n';
	import { SESSION_TONE, sessionBadgeText, sessionWhy, type SshAccess, type SshSession } from '$lib/ssh-access';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import SessionLog from './SessionLog.svelte';

	/** Who can get in to this host over SSH, and what was done (api-v1 v1.135). */
	let { ssh, message = null, hostName }: { ssh: SshAccess | null; message?: string | null; hostName: string } = $props();

	const columns = $derived<Column<SshSession>[]>([
		{ key: 'when', label: t('ssh_when'), sortable: true, value: (row) => row.created_at },
		{ key: 'state', label: t('common_status'), value: (row) => row.state, class: 'whitespace-normal break-words' },
		{ key: 'who', label: t('sql_who'), value: (row) => row.client_name, class: 'whitespace-normal break-words' },
		{ key: 'reason', label: t('ssh_reason'), value: (row) => row.reason, class: 'whitespace-normal break-words' },
		{ key: 'minutes', label: t('ssh_length'), value: (row) => row.minutes },
		{ key: 'actions', label: t('common_actions'), srLabel: true }
	]);
	const table = tableUrl('sshsessions');
</script>

<section class="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4" aria-labelledby="ssh-heading">
	<h2 id="ssh-heading" class="text-lg font-semibold tracking-tight">{t('ssh_heading')}</h2>
	<p class="text-muted-foreground max-w-prose text-sm">{t('ssh_about')}</p>
	{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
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
					message={t('ssh_turn_off_confirm', { host: hostName })}
					icon={Power}
					destructive
				/>
			</div>
		{:else if ssh.state === 'off'}
			<div class="grid min-w-0 gap-2">
				<p class="max-w-prose text-sm">{t('ssh_off_about')}</p>
				<CommandBlock command={ssh.removal} label={t('ssh_removal_copy')} ariaLabel={t('ssh_removal')} />
			</div>
		{/if}
		<h3 class="mt-2 font-semibold">{t('ssh_sessions')}</h3>
		{#if ssh.omitted > 0}<p class="text-muted-foreground text-sm">{t('common_rows_omitted', { count: ssh.omitted })}</p>{/if}
		<DataTable
			rows={ssh.sessions}
			{columns}
			label={t('ssh_sessions')}
			rowKey={(row) => row.session_id}
			pageSize={25}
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
					{t('sql_by_agent', { agent: row.client_name || t('prot_an_agent'), person: row.user_name || t('sql_by_gone') })}
				{:else if column.key === 'reason'}
					<bdi>{row.reason}</bdi>
				{:else if column.key === 'minutes'}
					{t('ssh_minutes', { minutes: row.minutes })}
				{:else if row.opened_at}
					<SessionLog session={row} />
				{/if}
			{/snippet}
		</DataTable>
	{/if}
</section>
