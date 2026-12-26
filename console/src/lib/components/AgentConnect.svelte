<script lang="ts">
	import * as Card from '@more-than-code/product-kit-web/card';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { t } from '$lib/i18n';

	/** How to connect an AI agent over MCP, and what to ask it (docs/spec-new-user-page.md). */
	let {
		title,
		url,
		class: className
	}: {
		title: string;
		/** The server's MCP address, already checked by `acceptedMcpUrl`: it goes into a command people paste. */
		url: string;
		class?: string;
	} = $props();

	const asks = $derived([t('agent_ask_host'), t('agent_ask_deploy'), t('agent_ask_problems')]);
</script>

{#snippet copyRow(label: string, value: string)}
	<div class="grid gap-1" role="group" aria-label={label}>
		<p class="text-muted-foreground text-sm">{label}</p>
		<div class="bg-muted flex min-w-0 flex-wrap items-center gap-2 rounded-lg py-1 pr-1 pl-3">
			<code class="min-w-0 flex-1 text-xs break-all" translate="no">{value}</code>
			<CopyButton {value} label={t('common_copy')} />
		</div>
	</div>
{/snippet}

<Card.Root class={className}>
	<Card.Header>
		<Card.Title><h2>{title}</h2></Card.Title>
		<Card.Description>{t('agent_about')}</Card.Description>
	</Card.Header>
	<Card.Content class="grid gap-4">
		{@render copyRow(t('agent_address'), url)}
		{@render copyRow(t('agent_command'), `claude mcp add --transport http deploybot ${url}`)}
		<div>
			<p class="text-muted-foreground text-sm">{t('agent_ask')}</p>
			<ul class="divide-border divide-y">
				{#each asks as ask (ask)}
					<li>
						<div class="flex flex-wrap items-center gap-2 py-1" role="group" aria-label={ask}>
							<span class="min-w-0 flex-1 text-sm">{ask}</span>
							<CopyButton value={ask} label={t('common_copy')} />
						</div>
					</li>
				{/each}
			</ul>
		</div>
	</Card.Content>
</Card.Root>
