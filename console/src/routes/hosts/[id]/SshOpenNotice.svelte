<script lang="ts">
	import Unplug from '@lucide/svelte/icons/unplug';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { page } from '$app/state';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { t, textParts } from '$lib/i18n';
	import { commandHeld } from '$lib/own-command';
	import { sessionActive, type SshAccess } from '$lib/ssh-access';
	import { terminalKey } from '$lib/terminal-key';
	import { actionUrlFrom } from '$lib/url';

	/** On every tab of the host while a session is open: whose it is, and End now. */
	let { ssh, hostName }: { ssh: SshAccess; hostName: string } = $props();
	const open = $derived(ssh.sessions.find(sessionActive));
	/** On Deploybot's own server: the command that runs or waits for the person. */
	const command = $derived(ssh.commands.find((row) => row.state === 'running' || commandHeld(row)));
</script>

{#if command}
	<div class="mb-4" data-ssh-open>
		<Notice tone={command.state === 'running' ? 'info' : 'warning'}>
			{t(command.state === 'running' ? 'cmd_run_notice' : 'cmd_wait_notice')}
			<a class="underline underline-offset-3" href="/host-command/{command.command_id}">{t('cmd_read')}</a>
		</Notice>
	</div>
{/if}
{#if open}
	<div class="mb-4 grid gap-2" data-ssh-open>
		<Notice tone="warning">
			{open.kind === 'terminal' ? t('term_open_by', { person: open.user_name || t('sql_by_gone') }) : t('ssh_open_by', { agent: open.client_name || t('prot_an_agent') })}
			{#if open.ends_at}{#each textParts('ssh_open_until') as part, index (index)}{#if part.name}<LocalTime iso={open.ends_at} />{:else}{part.text}{/if}{/each}{/if}
			{#if open.kind === 'terminal'}
				{#if terminalKey(open.session_id)}<a class="underline underline-offset-3" href="/host-session/{open.session_id}">{t('term_back')}</a>{:else}{t('term_only_tab')}{/if}
			{/if}
		</Notice>
		<div>
			<ConfirmAction
				id="end-ssh-session"
				action={actionUrlFrom(page.url, 'endHostSession')}
				label={t('ssh_end')}
				confirmLabel={t('ssh_end')}
				message={open.kind === 'terminal' ? t('term_end_about') : t('ssh_end_confirm', { host: hostName })}
				hidden={[{ name: 'session_id', value: open.session_id }]}
				icon={Unplug}
				destructive
			/>
		</div>
	</div>
{/if}
