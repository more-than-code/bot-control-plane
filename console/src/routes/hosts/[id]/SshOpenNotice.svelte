<script lang="ts">
	import Unplug from '@lucide/svelte/icons/unplug';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { page } from '$app/state';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { t, textParts } from '$lib/i18n';
	import { sessionActive, type SshAccess } from '$lib/ssh-access';
	import { actionUrlFrom } from '$lib/url';

	/** On every tab of the host while a session is open: whose it is, and End now. */
	let { ssh, hostName }: { ssh: SshAccess; hostName: string } = $props();
	const open = $derived(ssh.sessions.find(sessionActive));
</script>

{#if open}
	<div class="mb-4 grid gap-2" data-ssh-open>
		<Notice tone="warning">
			{t('ssh_open_by', { agent: open.client_name || t('prot_an_agent') })}
			{#if open.ends_at}{#each textParts('ssh_open_until') as part, index (index)}{#if part.name}<LocalTime iso={open.ends_at} />{:else}{part.text}{/if}{/each}{/if}
		</Notice>
		<div>
			<ConfirmAction
				id="end-ssh-session"
				action={actionUrlFrom(page.url, 'endHostSession')}
				label={t('ssh_end')}
				confirmLabel={t('ssh_end')}
				message={t('ssh_end_confirm', { host: hostName })}
				hidden={[{ name: 'session_id', value: open.session_id }]}
				icon={Unplug}
				destructive
			/>
		</div>
	</div>
{/if}
