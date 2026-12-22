<script lang="ts">
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import { t, textLang } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { buttonVariants } from '@more-than-code/product-kit-web/button';
	import type { HostPolicySnippet } from '$lib/settings-auto';
	import FieldsPost from './FieldsPost.svelte';

	/**
	 * Allow on host (api-v1 v1.29 item 8): the runner.toml lines and the install.sh command for the host's root,
	 * with Copy. Deploybot never edits runner.toml; the person passes this to whoever has root on the host.
	 */
	let {
		action,
		entry,
		hostId,
		hostName = null
	}: {
		/** `?/hostPolicySnippet`. */
		action: string;
		entry: string;
		hostId: string;
		hostName?: string | null;
	} = $props();

	// bot-agent reads runner.toml only at start (bot-agent docs/install.md), so the root checks the file and restarts it.
	const RESTART_COMMANDS = 'sudo bot-agent policy check /etc/bot-agent/runner.toml\nsudo systemctl restart bot-agent';

	let open = $state(false);
	let snippet = $state<HostPolicySnippet | null>(null);
	let message = $state<string | null>(null);
	let post = $state<FieldsPost | null>(null);

	$effect(() => {
		if (!open || snippet != null) return;
		message = null;
		post?.send({ entry, host_id: hostId });
	});

	function take(_fields: Record<string, string>, data: Record<string, unknown>) {
		const got = (data.hostPolicy as HostPolicySnippet | null | undefined) ?? null;
		snippet = got;
		message = got ? null : typeof data.hostPolicyMessage === 'string' ? data.hostPolicyMessage : t('snippet_failed');
	}
</script>

<FieldsPost bind:this={post} {action} onResult={take} />
<Dialog.Root bind:open>
	<Dialog.Trigger class={buttonVariants({ variant: 'outline', size: 'sm' })}>
		<ShieldCheck class="size-4" />
		{t('ready_fix_policy')}
	</Dialog.Trigger>
	<Dialog.Content class="flex max-h-[calc(100dvh-2rem)] flex-col overflow-y-auto sm:max-w-2xl">
		<Dialog.Header class="pr-8">
			<Dialog.Title>{hostName ? t('snippet_title', { host: hostName }) : t('snippet_title_unnamed')}</Dialog.Title>
			<Dialog.Description class="max-w-full min-w-0 break-words">
				{t('snippet_help')}
			</Dialog.Description>
		</Dialog.Header>
		<div class="grid min-w-0 gap-3">
			{#if message}
				<div class="max-w-full min-w-0 break-words">
					<Notice tone="error"><MessageText text={message} /></Notice>
				</div>
			{:else if snippet == null}
				<p class="text-muted-foreground text-sm">{t('snippet_loading')}</p>
			{:else}
				<p class="text-sm">{t('snippet_add')}</p>
				<CommandBlock command={snippet.toml} label={t('snippet_copy_lines')} ariaLabel={t('snippet_lines')} />
				<p class="text-sm">{t('snippet_restart')}</p>
				<CommandBlock command={RESTART_COMMANDS} label={t('snippet_copy_restart')} ariaLabel={t('snippet_restart_command')} />
				<p class="text-sm">{t('snippet_again')}</p>
				<p class="text-sm">{t('snippet_or_install')}</p>
				<CommandBlock command={snippet.command} label={t('snippet_copy_install')} ariaLabel={t('snippet_install')} />
				{#if snippet.note}
					<p class="text-muted-foreground text-sm break-words" lang={textLang(snippet.note)}>{snippet.note}</p>
				{/if}
			{/if}
		</div>
		<div>
			<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('run_close')}</Dialog.Close>
		</div>
	</Dialog.Content>
</Dialog.Root>
