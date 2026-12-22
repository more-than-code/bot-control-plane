<script lang="ts">
	import { untrack } from 'svelte';
	import { page } from '$app/state';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { agentPrompt, enrolCommand, sshEnrolCommand } from '$lib/add-host';
	import { t, textParts } from '$lib/i18n';
	import * as Card from '@more-than-code/product-kit-web/card';

	const RELEASES = 'https://github.com/more-than-code/bot-agent/releases/latest';
	const GUIDE = 'https://github.com/more-than-code/bot-agent/blob/main/docs/install.md';

	/** `slug` null: the org page, where the person picks the project when approving the host. */
	let { slug, open }: { slug: string | null; open: boolean } = $props();
	// Initial state only: a later host count change must not collapse or expand it.
	const startOpen = untrack(() => open);
	// <pattern> stays for the admin to fill in.
	// The enrol server URL from /v1/me (api-v1 v1.71); null on an older API, which keeps the placeholder.
	const server = $derived((page.data.agentServerUrl as string | null | undefined) ?? null);
	const policyFlags = $derived(`--runner --project ${slug ?? "'<project slug>'"} --image '<pattern>' --enable`);
</script>

<Card.Root class="mb-4">
	<details class="grid gap-3 px-(--card-spacing)" open={startOpen}>
		<summary class="cursor-pointer text-base leading-snug font-medium">{t('addhost_title')}</summary>
		<p>{t('addhost_intro')}</p>
		{#if slug}
			<p>{t('addhost_joins_project')}</p>
		{:else}
			<p>{t('addhost_joins_org')}</p>
		{/if}
		<div>
			<CopyButton value={agentPrompt(slug, server)} label={t('addhost_copy_prompt')} class="h-auto py-1 text-left whitespace-normal" />
		</div>
		<ol class="list-decimal pl-5 [&_li+li]:mt-3">
			<li>
				{#each textParts('addhost_download') as part, index (index)}{#if part.name}<a class="text-primary underline-offset-4 hover:underline" href={RELEASES} rel="noopener noreferrer" target="_blank">{t('addhost_release')}<span class="sr-only">{' '}{t('addhost_new_tab')}</span></a>{:else}{part.text}{/if}{/each}
			</li>
			<li>
				<p>{t('addhost_pattern')}</p>
				<CommandBlock command={`sudo ./install.sh check ${policyFlags}`} label={t('addhost_check_copy')} ariaLabel={t('addhost_check')} />
			</li>
			<li>
				<CommandBlock command={`sudo ./install.sh install ${policyFlags}`} label={t('addhost_install_copy')} ariaLabel={t('addhost_install')} />
			</li>
			<li>{t('addhost_programs')}</li>
			<li>
				<p>{#each textParts('addhost_enrol') as part, index (index)}{#if part.name}<code>{part.name}:</code>{:else}{part.text}{/if}{/each}</p>
				<CommandBlock command={enrolCommand(server)} label={t('addhost_enrol_copy')} ariaLabel={t('addhost_enrol_command')} />
				<p class="text-muted-foreground mt-2 text-sm">{t('addhost_ssh')}</p>
				<CommandBlock command={sshEnrolCommand(server)} label={t('addhost_ssh_copy')} ariaLabel={t('addhost_ssh_command')} />
			</li>
			<li>{t('addhost_appears')}</li>
		</ol>
		<p>
			<a class="text-primary underline-offset-4 hover:underline" href={GUIDE} rel="noopener noreferrer" target="_blank">{t('addhost_guide')}<span class="sr-only">{' '}{t('addhost_new_tab')}</span></a>
		</p>
	</details>
</Card.Root>
