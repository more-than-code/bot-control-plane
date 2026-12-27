<script lang="ts">
	import { untrack, type Snippet } from 'svelte';
	import Check from '@lucide/svelte/icons/check';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Select from '@more-than-code/product-kit-web/select';
	import * as ToggleGroup from '@more-than-code/product-kit-web/toggle-group';
	import { page } from '$app/state';
	import { addHostSteps, agentPrompt, chosenImages, enrolCommand, IMAGE_SOURCES, installCommand, MAX_IMAGES, UNPACK_COMMAND, type AddHostWay, type ImageChoice, type ImageSource } from '$lib/add-host';
	import type { Host } from '$lib/api-types';
	import CopyRow from '$lib/components/CopyRow.svelte';
	import StepList from '$lib/components/StepList.svelte';
	import { connectedHost } from '$lib/first-steps';
	import { t, textParts } from '$lib/i18n';

	const RELEASES = 'https://github.com/more-than-code/bot-agent/releases/latest';
	const GUIDE = 'https://github.com/more-than-code/bot-agent/blob/main/docs/install.md';

	/** What the Add a host dialog holds: every step in sight, one open, and commands that need no editing. */
	let {
		projects,
		hosts,
		done,
		cancel,
		at = $bindable(0),
		way = $bindable('agent'),
		choice = $bindable({ sources: ['official'], github: '', hub: '', other: '' })
	}: {
		projects: readonly { name: string; slug: string }[];
		hosts: readonly Host[];
		done: () => void;
		cancel: Snippet;
		/** The current step, from 0. */
		at?: number;
		way?: AddHostWay;
		/** What the host may run. */
		choice?: ImageChoice;
	} = $props();

	const uid = $props.id();
	// The enrol server URL from /v1/me (api-v1 v1.71); null on an older API, which shows a placeholder.
	const server = $derived((page.data.agentServerUrl as string | null | undefined) ?? null);
	let chosen = $state('');
	const project = $derived(projects.length === 1 ? projects[0] : (projects.find((item) => item.slug === chosen) ?? null));
	const steps = $derived(addHostSteps(projects.length, way));
	const step = $derived(steps[at]);
	const last = $derived(at === steps.length - 1);

	const picked = $derived(chosenImages(choice));
	// Only once they leave the field: half a name is not a mistake yet.
	let typing = $state(false);
	const blocked = $derived((step === 'project' && !project) || (step === 'install' && !picked.images));
	const FIELDS = { github: 'you', hub: 'you', other: 'registry.example.com/you/app' };

	// A host that was not there when this opened is the one being added.
	const before = untrack(() => new Set(hosts.map((host) => host.id)));
	const joined = $derived(connectedHost(hosts.filter((host) => !before.has(host.id))));

	const wayName = $derived(t(way === 'agent' ? 'steps_way_agent' : 'steps_way_self'));
	const titles = $derived(
		steps.map((key, index) => ({
			title:
				index < at && key === 'project'
					? t('addhost_t_project_done', { project: project?.name ?? '' })
					: index < at && key === 'way'
						? t('addhost_t_way_done', { way: wayName })
						: t(`addhost_t_${key}`)
		}))
	);
</script>

{#snippet out(href: string, text: string)}<a class="text-primary underline-offset-4 hover:underline" {href} rel="noopener noreferrer" target="_blank">{text}<span class="sr-only">{' '}{t('addhost_new_tab')}</span></a>{/snippet}

{#snippet waiting()}
	<p class="mt-4 flex items-center gap-2 text-sm" role="status">
		{#if joined}
			<Check class="text-primary size-4 shrink-0" aria-hidden="true" />{t('addhost_joined', { host: joined.name })}
		{:else}
			<LoaderCircle class="text-muted-foreground size-4 shrink-0 motion-safe:animate-spin" aria-hidden="true" /><span class="text-muted-foreground">{t('addhost_waiting')}</span>
		{/if}
	</p>
{/snippet}

{#if projects.length === 0}
	<p class="mb-4 text-sm">{t('addhost_project_first')}</p>
	{@render cancel()}
{:else}
	<p class="sr-only" role="status">{t('addhost_step_of', { n: at + 1, total: steps.length, title: titles[at].title })}</p>
	<StepList steps={titles} now={joined && last ? steps.length + 1 : at + 1} heading="p">
		<div class="mt-2 text-sm">
			{#if step === 'project'}
				<Label for="{uid}-project" class="sr-only">{t('common_project')}</Label>
				<Select.Root type="single" bind:value={chosen}>
					<Select.Trigger id="{uid}-project" class="w-full min-w-0"><Select.Value>{project?.name ?? t('route_choose')}</Select.Value></Select.Trigger>
					<Select.Content>
						<!-- Two projects can share a name, so the slug is always there. -->
						{#each projects as item (item.slug)}
							<Select.Item value={item.slug} label={item.name}>{item.name} <span class="text-muted-foreground">{item.slug}</span></Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			{:else if step === 'way'}
				<ToggleGroup.Root type="single" variant="outline" class="max-w-full" aria-label={t('steps_way')} bind:value={() => way, (next) => next && (way = next as AddHostWay)}>
					<ToggleGroup.Item value="agent">{t('steps_way_agent')}</ToggleGroup.Item>
					<ToggleGroup.Item value="self">{t('steps_way_self')}</ToggleGroup.Item>
				</ToggleGroup.Root>
				<p class="mt-3">{t(way === 'agent' ? 'steps_agent_about' : 'addhost_self_about')}</p>
			{:else if step === 'ask' && project}
				<p class="mb-3">{t('addhost_ask_about')}</p>
				<CopyButton value={agentPrompt(project.slug, server)} label={t('addhost_copy_prompt')} class="h-auto py-1 text-left whitespace-normal" />
			{:else if step === 'approve'}
				<p>{t('addhost_approve_about')}</p>
				{@render waiting()}
			{:else if step === 'download'}
				<p class="mb-3">{#each textParts('addhost_step_get') as part, index (index)}{#if part.name}{@render out(RELEASES, t('addhost_release'))}{:else}{part.text}{/if}{/each}</p>
				<CopyRow label={t('addhost_step_unpack')} value={UNPACK_COMMAND} />
			{:else if step === 'install' && project}
				<p class="mb-2">{t('addhost_images')}</p>
				<ToggleGroup.Root
					type="multiple"
					variant="outline"
					spacing={2}
					class="mb-3 max-w-full flex-wrap"
					aria-label={t('addhost_images')}
					bind:value={() => [...choice.sources], (next) => (choice = { ...choice, sources: next as ImageSource[] })}
				>
					{#each IMAGE_SOURCES as source (source)}<ToggleGroup.Item value={source}>{t(`addhost_from_${source}`)}</ToggleGroup.Item>{/each}
				</ToggleGroup.Root>
				{#each ['github', 'hub', 'other'] as const as source (source)}
					{#if choice.sources.includes(source)}
						{@const wrong = !typing && picked.wrong.includes(source)}
						<div class="mb-3 grid gap-1.5">
							<Label for="{uid}-{source}">{t(`addhost_name_${source}`)}</Label>
							<Input
								id="{uid}-{source}"
								bind:value={() => choice[source], (next) => (choice = { ...choice, [source]: next })}
								oninput={() => (typing = true)}
								onblur={() => (typing = false)}
								placeholder={FIELDS[source]}
								autocapitalize="none"
								autocomplete="off"
								spellcheck={false}
								translate="no"
								aria-describedby={wrong ? `${uid}-${source}-wrong` : undefined}
								aria-invalid={wrong}
							/>
							{#if wrong}
								<p id="{uid}-{source}-wrong" class="text-destructive">{source === 'other' ? t('addhost_images_bad', { image: picked.bad ?? '' }) : t('addhost_name_bad')}</p>
							{/if}
						</div>
					{/if}
				{/each}
				<CopyRow
					label={t('addhost_step_install')}
					value={picked.images ? installCommand(project.slug, picked.images) : null}
					missing={picked.many ? t('addhost_images_many', { n: MAX_IMAGES }) : t(choice.sources.length === 0 ? 'addhost_images_pick' : 'addhost_images_first')}
				/>
			{:else if step === 'connect'}
				<CopyRow label={t('addhost_step_connect')} value={enrolCommand(server)} />
				{@render waiting()}
			{/if}
		</div>
	</StepList>
	{#if joined && last}{@render waiting()}{/if}
	<div class="mt-5 flex flex-wrap items-center gap-2">
		{#if last}
			<Button type="button" onclick={done}>{t('addhost_finish')}</Button>
		{:else}
			<Button type="button" disabled={blocked} onclick={() => (at += 1)}>{t('addhost_next')}</Button>
		{/if}
		{#if joined && last}
			<!-- Nothing left to go back for. -->
		{:else if at > 0}
			<Button type="button" variant="outline" onclick={() => (at -= 1)}>{t('addhost_back')}</Button>
		{:else}
			{@render cancel()}
		{/if}
		{#if way === 'self' && at > 0}<span class="ml-auto text-sm">{@render out(GUIDE, t('addhost_guide'))}</span>{/if}
	</div>
{/if}
