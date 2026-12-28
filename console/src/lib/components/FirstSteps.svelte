<script lang="ts">
	import { tick, type Snippet } from 'svelte';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import MessageCircle from '@lucide/svelte/icons/message-circle';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { page } from '$app/state';
	import type { Host } from '$lib/api-types';
	import AddHost from '$lib/components/AddHost.svelte';
	import CopyRow from '$lib/components/CopyRow.svelte';
	import StepList from '$lib/components/StepList.svelte';
	import { mcpAddCommand } from '$lib/first-steps';
	import { openHelp } from '$lib/help';
	import { t } from '$lib/i18n';

	/** The steps a new user takes, on /projects and then on the Hosts tab (docs/spec-first-steps.md). */
	let {
		project = null,
		host = null,
		hosts = [],
		adding = $bindable(false),
		canConnect = true,
		canDeploy = true,
		hasEntry = false,
		start
	}: {
		/** Null on /projects, before the first project. */
		project?: { id: string; name: string; slug: string } | null;
		/** The connected host (`connectedHost`), or null while there is none. */
		host?: Host | null;
		/** All of the project's hosts: Add a host ticks its last step when a new one joins. */
		hosts?: readonly Host[];
		/** The Add a host screen is open. Step 2 holds it, so step 2 stays until it is closed. */
		adding?: boolean;
		/** May add a host: owner or admin of the organization. */
		canConnect?: boolean;
		/** May add an app: owner of the project. */
		canDeploy?: boolean;
		/** An app is in the catalog, but not deployed yet. */
		hasEntry?: boolean;
		/** Step 1's action: New project, or who to ask. */
		start?: Snippet;
	} = $props();

	const now = $derived(!project ? 1 : !host || adding ? 2 : 3);
	let open = $state(false);
	let heading = $state<HTMLElement | null>(null);

	// Leaving the tab with the screen open (Back) closes it without onclosed.
	$effect(() => () => {
		adding = false;
	});

	async function added() {
		adding = false;
		if (!host) return;
		// The button that opened it leaves with step 2, and focus would fall to the page.
		await tick();
		heading?.focus();
	}
	/** The public demo on Deploybot's own server (demo/README.md): a way to try it before there is a server. */
	const DEMO_URL = 'https://demo.deploybot.dev/';
	const SERVER_QUESTION = 1;
	const mcpUrl = $derived((page.data.mcpUrl as string | null | undefined) ?? null);
	const answers = $derived([
		[t('steps_q_installs'), t('steps_a_installs')],
		[t('steps_q_server'), t('steps_a_server')],
		[t('steps_q_ports'), t('steps_a_ports')],
		[t('steps_q_can'), t('steps_a_can')],
		[t('steps_q_agent'), t('steps_a_agent')],
		[t('steps_q_undo'), t('steps_a_undo', { command: 'sudo ./install.sh remove' })]
	]);
</script>

{#snippet create()}
	<p class="text-muted-foreground text-sm">{t('welcome_project_about')}</p>
	<div class="mt-3">{@render start?.()}</div>
{/snippet}

{#snippet connect()}
	{#if !canConnect}
		<p class="text-muted-foreground text-sm">{t('steps_host_ask')}</p>
	{:else}
		<p class="text-muted-foreground text-sm">{t('steps_host_how')}</p>
		<div class="mt-3"><AddHost projects={project ? [project] : []} {hosts} bind:open={() => open, (next) => { open = next; if (next) adding = true; }} onclosed={added} /></div>
		<p class="text-muted-foreground mt-4 flex items-center gap-2 text-sm">
			<LoaderCircle class="size-4 shrink-0 motion-safe:animate-spin" aria-hidden="true" />{t('steps_waiting')}
		</p>
	{/if}
{/snippet}

{#snippet deploy()}
	{#if host && host.access_level !== 'deploy'}
		<p class="text-muted-foreground text-sm">{t('steps_host_metrics', { host: host.name })}</p>
		<div class="mt-3"><a class={buttonVariants()} href="/hosts/{host.id}">{t('steps_host_open')}</a></div>
	{:else if !canDeploy}
		<p class="text-muted-foreground text-sm">{t('steps_deploy_ask')}</p>
	{:else}
		<p class="text-muted-foreground text-sm">{t(hasEntry ? 'steps_deploy_entry' : 'steps_deploy_how', { host: host?.name ?? '' })}</p>
		<div class="mt-3"><a class={buttonVariants()} href="/projects/{project?.id}?tab=catalog">{t(hasEntry ? 'steps_deploy_open' : 'steps_deploy_add')}</a></div>
		{#if mcpUrl}
			<details class="mt-4" open>
				<summary class="cursor-pointer text-sm font-medium max-sm:py-3">{t('steps_deploy_agent')}</summary>
				<div class="mt-3 grid gap-4">
					<CopyRow label={t('agent_address')} value={mcpUrl} />
					<CopyRow label={t('agent_command')} value={mcpAddCommand(mcpUrl)} />
					<CopyRow label={t('steps_deploy_then')} value={t('steps_deploy_request', { project: project?.name ?? '' })} />
				</div>
			</details>
		{/if}
	{/if}
{/snippet}

<div class="mb-4 grid items-start gap-4 lg:grid-cols-[3fr_2fr]">
	<Card.Root>
		<Card.Header><Card.Title><h2 bind:this={heading} tabindex="-1" class="outline-none">{t('welcome_steps')}</h2></Card.Title></Card.Header>
		<Card.Content>
			<StepList
				{now}
				steps={[
					{ title: project ? t('steps_project_done', { project: project.name }) : t('welcome_project') },
					{ title: host ? t('steps_host_done', { host: host.name }) : t('welcome_host'), later: t('welcome_host_about') },
					{ title: t('welcome_deploy'), later: t('welcome_deploy_about') }
				]}
			>
				{#if now === 1}{@render create()}{:else if now === 2}{@render connect()}{:else}{@render deploy()}{/if}
			</StepList>
			<p class="sr-only" role="status">{host ? t('steps_host_done', { host: host.name }) : ''}</p>
			<div class="border-border mt-4 flex flex-wrap items-center gap-x-3 gap-y-2 border-t pt-4 text-sm">
				<p>{t('steps_stuck')}</p>
				<Button
					type="button"
					variant="outline"
					onclick={() => openHelp({ topic: now === 1 ? 'project' : now === 2 ? 'host' : 'deploy', projectId: project?.id })}
				>
					<MessageCircle class="size-4" aria-hidden="true" />{t('steps_help')}
				</Button>
			</div>
		</Card.Content>
	</Card.Root>
	{#if now < 3 && canConnect}
		<Card.Root>
			<Card.Header><Card.Title><h2>{t('steps_before')}</h2></Card.Title></Card.Header>
			<Card.Content>
				<div class="divide-border divide-y">
					{#each answers as [question, answer], index (index)}
						<details name="before-server" open={index === 0}>
							<summary class="cursor-pointer py-3 text-sm font-medium">{question}</summary>
							<div class="text-muted-foreground pb-3 text-sm">
								<p>{answer}</p>
								{#if index === SERVER_QUESTION}
									<p class="mt-2"><a class="text-primary underline-offset-4 hover:underline max-sm:inline-block max-sm:py-3" href={DEMO_URL} rel="noopener noreferrer" target="_blank">{t('steps_demo')}<span class="sr-only">{' '}{t('addhost_new_tab')}</span></a></p>
								{/if}
							</div>
						</details>
					{/each}
				</div>
			</Card.Content>
		</Card.Root>
	{/if}
</div>
