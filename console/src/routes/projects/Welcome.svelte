<script lang="ts">
	import type { Snippet } from 'svelte';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import AgentConnect from '$lib/components/AgentConnect.svelte';
	import { t, textParts } from '$lib/i18n';
	import { SITE_URL, SUPPORT_EMAIL } from '$lib/site-url';

	/** /projects for a person with no projects (docs/spec-new-user-page.md). */
	let {
		mcpUrl,
		emails,
		start
	}: {
		/** Null hides the agent part: the server names no MCP address. */
		mcpUrl: string | null;
		/** Whether this server sends emails about host problems. */
		emails: boolean;
		/** Step 1's action: New project, or who to ask. */
		start: Snippet;
	} = $props();

	const LINK = 'text-primary underline-offset-4 hover:underline';
</script>

{#snippet step(n: number, title: string, text: string, action?: Snippet)}
	<li class="flex gap-3 py-4 first:pt-0 last:pb-0">
		<span class="border-border mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-full border text-sm font-medium" aria-hidden="true">{n}</span>
		<div class="min-w-0 flex-1">
			<h3 class="font-medium">{title}</h3>
			<p class="text-muted-foreground text-sm">{text}</p>
			{#if action}<div class="mt-3">{@render action()}</div>{/if}
		</div>
	</li>
{/snippet}

{#snippet tip(title: string, text: string, href?: string, link?: string)}
	<li>
		<h3 class="font-medium">{title}</h3>
		<p class="text-muted-foreground text-sm">{text}{#if href}{' '}<a class={LINK} {href}>{link}</a>{/if}</p>
	</li>
{/snippet}

<PageHeader title={t('welcome_title')} subtitle={t('welcome_about')} />
<div class="grid items-start gap-4 lg:grid-cols-2">
	<Card.Root class={mcpUrl ? undefined : 'lg:col-span-2'}>
		<Card.Header><Card.Title><h2>{t('welcome_steps')}</h2></Card.Title></Card.Header>
		<Card.Content>
			<ol class="divide-border divide-y">
				{@render step(1, t('welcome_project'), t('welcome_project_about'), start)}
				{@render step(2, t('welcome_host'), t('welcome_host_about'))}
				{@render step(3, t('welcome_deploy'), t('welcome_deploy_about'))}
			</ol>
		</Card.Content>
	</Card.Root>
	{#if mcpUrl}<AgentConnect title={t('agent_or_title')} url={mcpUrl} />{/if}
	<Card.Root class="lg:col-span-2">
		<Card.Header><Card.Title><h2>{t('welcome_tips')}</h2></Card.Title></Card.Header>
		<Card.Content>
			<ul class="grid gap-x-8 gap-y-4 sm:grid-cols-2">
				{@render tip(t('welcome_team'), t('welcome_team_about'))}
				{#if emails}{@render tip(t('welcome_emails'), t('welcome_emails_about'), '/account/emails', t('welcome_emails_link'))}{/if}
				{@render tip(t('welcome_passkey'), t('welcome_passkey_about'), '/account/passkeys', t('welcome_passkey'))}
				<li>
					<h3 class="font-medium">{t('welcome_help')}</h3>
					<p class="text-muted-foreground text-sm">
						{#each textParts('welcome_help_about') as part, index (index)}{#if part.name === 'docs'}<a class={LINK} href="{SITE_URL}/docs">{t('welcome_docs')}</a>{:else if part.name === 'email'}<a class={LINK} href="mailto:{SUPPORT_EMAIL}">{SUPPORT_EMAIL}</a>{:else}{part.text}{/if}{/each}
					</p>
				</li>
			</ul>
		</Card.Content>
	</Card.Root>
</div>
