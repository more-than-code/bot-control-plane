<script lang="ts">
	import { enhance } from '$lib/forms';
	import { tick } from 'svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { outcomeText } from '$lib/deploy-log';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalWho } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import {
		domainFact,
		groupSentence,
		isOpenStep,
		needsRoot,
		policyFacts,
		projectsToBe,
		rowFacts,
		rowSentence,
		SETUP_TEXT,
		setupTitle,
		stepFacts,
		stepGroups,
		stepResult,
		stepSentence,
		tickedAtLoad,
		waitsForProject,
		wideWarning,
		type SetupStep
	} from '$lib/setup-request';
	import { setupWho } from '$lib/approval-who';

	let { data, form } = $props();

	const request = $derived(data.request);
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message);
	// An Approve or Decline the API refused for good (approved, declined, expired, not found): the buttons go.
	const closed = $derived(form != null && 'closed' in form && form.closed === true);
	const open = $derived(data.view === 'form' && request != null && !declined && !closed);

	// The person's ticks over the defaults; cleared each time the page data loads (after Approve, with the results).
	let changed = $state<Record<string, boolean>>({});
	$effect(() => {
		void request;
		changed = {};
	});
	const ticked = $derived<Record<string, boolean>>(
		Object.fromEntries((request?.steps ?? []).map((step) => [step.id, changed[step.id] ?? tickedAtLoad(step)]))
	);
	// Several projects (api-v1 v1.100): the steps show in one group per kind.
	const several = $derived(request != null && request.projects.length > 1);

	// A step that needs a project waits for it: with no project yet and its Create unticked, it cannot run.
	const waits = (step: SetupStep) => request != null && waitsForProject(step, request, ticked);
	const posted = $derived((request?.steps ?? []).filter((step) => (ticked[step.id] === true && !waits(step)) || needsRoot(step)).map((step) => step.id));
	const existing = $derived((request?.projects ?? []).filter((project) => project.project_id != null));

	/** The steps a group's own checkbox ticks: the open ones that can run now. */
	const choosable = (steps: SetupStep[]) => steps.filter((step) => isOpenStep(step) && step.can_run && !needsRoot(step));
	function tickAll(steps: SetupStep[], value: boolean) {
		changed = { ...changed, ...Object.fromEntries(choosable(steps).map((step) => [step.id, value])) };
	}

	/** The facts of a policy step for several projects: a project that will not be created is not added. */
	function severalPolicyFacts(step: SetupStep): string[] {
		if (!request) return [];
		const open = isOpenStep(step) ? projectsToBe(request, ticked).map((project) => project.slug) : step.projects;
		return policyFacts(step, step.projects.filter((slug) => open.includes(slug)));
	}
	const failed = $derived((request?.steps ?? []).some((step) => step.state === 'failed'));
	const showSteps = $derived(request != null && (data.view === 'form' || data.view === 'approved') && !declined);

	const outcome = $derived.by(() => {
		if (declined || closed) return null;
		switch (data.view) {
			case 'approved':
				return { kind: 'success' as const, text: t(SETUP_TEXT.approved) };
			case 'declined':
			case 'expired':
			case 'missing':
			case 'invalid':
				return { kind: 'info' as const, text: t(SETUP_TEXT[data.view]) };
			default:
				return null;
		}
	});

	const failedMessage = $derived(form != null && 'message' in form && typeof form.message === 'string');
	$effect(() => {
		if (declined || closed || failedMessage) {
			void tick().then(() => document.getElementById('setup-result')?.focus());
		}
	});
</script>

<svelte:head>
	<title>{t('setup_title')} · Deploybot</title>
</svelte:head>

{#snippet stepRow(step: SetupStep, sentence: string, facts: string[])}
	{@const result = stepResult(step)}
	{@const root = needsRoot(step)}
	<!-- A row under a group's heading is lighter than the heading. -->
	{@const weight = several && step.step !== 'host_policy' ? 'font-normal' : 'font-medium'}
	{#if open && isOpenStep(step) && !root}
		<!-- The whole label row is the tap target: at least 44 px tall on a phone. -->
		<Label class="flex min-h-11 items-center gap-2 {weight}">
			<Checkbox
				id={`setup-step-${step.id}`}
				checked={ticked[step.id] === true}
				disabled={!step.can_run}
				aria-describedby={`setup-step-${step.id}-facts`}
				onCheckedChange={(value) => {
					changed = { ...changed, [step.id]: value === true };
				}}
			/>
			<span class="min-w-0 leading-snug wrap-anywhere">{sentence}</span>
		</Label>
	{:else}
		<p class="{weight} wrap-anywhere">{sentence}</p>
	{/if}
	<div id={`setup-step-${step.id}-facts`} class="text-muted-foreground grid gap-1 break-words">
		{#each facts as fact, index (index)}
			<p>{fact}</p>
		{/each}
		{#if step.step === 'host_policy' && step.images.length > 0}
			<ul class="font-mono text-xs break-all" translate="no">
				{#each step.images as image (image)}
					<li>{image}</li>
				{/each}
			</ul>
		{/if}
		{#if open && isOpenStep(step) && !step.can_run && step.reason && !root}
			<p>{t('setup_cannot_run', { reason: step.reason })}</p>
		{/if}
		{#if open && waits(step) && isOpenStep(step) && step.can_run}
			<p>{t(several ? SETUP_TEXT.noProjectSeveral : SETUP_TEXT.noProject)}</p>
		{/if}
		{#if result}
			<p class="text-foreground">{result}</p>
		{/if}
	</div>
	{#if isOpenStep(step) || step.state === 'needs_root'}
		{#each step.wide as pattern (pattern)}
			<Notice tone="warning">{wideWarning(pattern)}</Notice>
		{/each}
	{/if}
	{#if step.snippet && (root || step.state === 'needs_root')}
		<p class="text-muted-foreground">{t(SETUP_TEXT.rootNote)}</p>
		<CommandBlock command={step.snippet} label={t('setup_copy_lines')} ariaLabel={t('setup_lines')} />
	{/if}
{/snippet}

<PageBody>
	<PageHeader title={request ? setupTitle(request) : t('setup_title')} subtitle={t('setup_about')} />
	{#if open && request}<ApprovalWho who={setupWho(data, request)} />{/if}
	<div id="setup-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if outcome}
			<Notice tone={outcome.kind}>{outcome.text}</Notice>
		{/if}
		{#if data.view === 'approved' && request && (existing.length > 0 || request.host)}
			<!-- The spec's "Done." with links to the project and the host (DD tb70). -->
			<p class="flex flex-wrap gap-x-4 text-sm" data-setup-done-links>
				{#each existing as project (project.slug)}<a class="inline-flex min-h-11 items-center underline underline-offset-3" href="/projects/{project.project_id}">{t('hfile_open_row', { name: project.name })}</a>{/each}
				{#if request.host}<a class="inline-flex min-h-11 items-center underline underline-offset-3" href="/hosts/{request.host.id}">{t('hfile_open_row', { name: request.host.name })}</a>{/if}
			</p>
		{/if}
		{#if declined}
			<Notice tone="info">{t(SETUP_TEXT.declinedNow)}</Notice>
		{/if}
		{#if open && failed}
			<Notice tone="error">{t(SETUP_TEXT.retry)}</Notice>
		{/if}
	</div>

	{#if request && showSteps}
		<dl class="mt-4 grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
			{#if !open}
				<!-- While it waits, the three lines name it. -->
				<dt class="text-muted-foreground">{t('common_organization')}</dt>
				<dd class="break-words">{request.org_name}</dd>
			{/if}
			{#if request.host}
				<dt class="text-muted-foreground">{t('catalog_host')}</dt>
				<dd class="break-words">{request.host.name} · {outcomeText(request.host.status)}</dd>
			{/if}
			{#if open}
				<dt class="text-muted-foreground">{t('invite_expires')}</dt>
				<dd><LocalTime iso={request.expires_at} /></dd>
			{/if}
		</dl>
		{#if request.reason !== ''}
			<section class="mt-4" aria-labelledby="setup-reason-label">
				<h2 id="setup-reason-label" class="text-sm font-medium">{t('req_agent_note')}</h2>
				<!-- Plain text: Svelte escapes it, and it is never a link. -->
				<p class="text-muted-foreground mt-1 text-sm break-words whitespace-pre-wrap">{request.reason}</p>
			</section>
		{/if}

		{#if several}
			<div class="mt-6 grid gap-6">
				{#each stepGroups(request.steps) as group (group.step)}
					{@const steps = choosable(group.steps)}
					{@const on = steps.filter((step) => ticked[step.id] === true).length}
					<section class="grid min-w-0 gap-1 border-b pb-4 text-sm" aria-label={groupSentence(group, request)} data-setup-group={group.step}>
						{#if group.step === 'host_policy'}
							{#each group.steps as step (step.id)}
								{@render stepRow(step, groupSentence(group, request), severalPolicyFacts(step))}
							{/each}
						{:else}
							<h2 class="font-medium wrap-anywhere">
								{#if open && steps.length > 1}
									<Label class="flex min-h-11 items-center gap-2 font-medium">
										<Checkbox checked={on === steps.length} indeterminate={on > 0 && on < steps.length} onCheckedChange={(value) => tickAll(group.steps, value === true)} />
										<span class="min-w-0 leading-snug wrap-anywhere">{groupSentence(group, request)}</span>
									</Label>
								{:else}
									{groupSentence(group, request)}
								{/if}
							</h2>
							{#if group.step === 'domain'}
								<p class="text-muted-foreground break-words">{domainFact(group.steps[0])}</p>
							{/if}
							<ul class="grid min-w-0 gap-1 ps-6">
								{#each group.steps as step (step.id)}
									<li class="grid min-w-0 gap-1">{@render stepRow(step, rowSentence(step, request), rowFacts(step))}</li>
								{/each}
							</ul>
						{/if}
					</section>
				{/each}
			</div>
		{:else}
			<ol class="mt-6 grid gap-4" aria-label={t('setup_steps')}>
				{#each request.steps as step (step.id)}
					<li class="grid min-w-0 gap-1 border-b pb-4 text-sm">{@render stepRow(step, stepSentence(step, request), stepFacts(step, request))}</li>
				{/each}
			</ol>
		{/if}
	{/if}

	{#if open}
		<div class="mt-6 grid gap-4">
			<p class="text-muted-foreground text-sm">{t(SETUP_TEXT.safety)}</p>
			<div class="flex flex-wrap gap-2">
				<form method="POST" action="?/approve" use:enhance>
					{#each posted as name (name)}
						<Input type="hidden" name="step" value={name} />
					{/each}
					<Button type="submit" disabled={posted.length === 0}>{t('device_approve')}</Button>
				</form>
				<form method="POST" action="?/decline" use:enhance>
					<Button type="submit" variant="outline">{t('req_decline')}</Button>
				</form>
			</div>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
