<script lang="ts">
	import { enhance } from '$lib/forms';
	import { tick, type Snippet } from 'svelte';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t, textParts } from '$lib/i18n';
	import { outcomeText } from '$lib/deploy-log';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalClaim, ApprovalEffects, ApprovalLevel, ApprovalStory, ApprovalTouches, ApprovalWho } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import {
		actingSteps,
		approveLabel,
		domainFact,
		foldsRows,
		groupSentence,
		isOpenStep,
		needsRoot,
		policyFacts,
		projectsToBe,
		rowFacts,
		ROWS_SHOWN,
		rowSentence,
		settledSteps,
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
	import { setupEffects, setupImpact } from '$lib/approval-effects';
	import { setupAfter, type AfterRow } from '$lib/setup-after';
	import { setupStory, type SetupStatus } from '$lib/setup-story';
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
	// The title, the level, the rows and the button all follow these steps (docs/spec-approval-effects.md, A1).
	const acting = $derived(request ? actingSteps(request, ticked) : []);
	const posted = $derived((request?.steps ?? []).filter((step) => acting.includes(step) || needsRoot(step)).map((step) => step.id));
	const title = $derived(request ? setupTitle(open ? acting : settledSteps(request), request) : t('setup_title'));
	const impact = $derived(open && request ? setupImpact(request, ticked) : null);
	const effects = $derived(impact && request ? setupEffects(request, ticked) : null);
	const after = $derived(open && request && data.after ? setupAfter(request, ticked, data.after, data.projects) : null);
	// It stays after the answer, in its new state. An answer the API refused says nothing about where the request stands.
	const status = $derived<SetupStatus | null>(
		declined ? 'declined' : open ? 'pending' : data.view === 'approved' || data.view === 'declined' || data.view === 'expired' ? data.view : null
	);
	const story = $derived(status && request ? setupStory(request, ticked, status, data.after) : null);
	// One change that only touches Deploybot is all in the title and the rows. Lines for a host are always listed.
	const listed = $derived(!open || (request != null && (request.steps.length > 1 || acting.length === 0 || request.steps[0].step === 'host_policy')));
	const boxes = $derived((request?.steps ?? []).filter((step) => isOpenStep(step) && !needsRoot(step)).length > 1);
	const existing = $derived((request?.projects ?? []).filter((project) => project.project_id != null));

	/** The steps a group's own checkbox ticks: the open ones that can run now. */
	const choosable = (steps: SetupStep[]) => steps.filter((step) => isOpenStep(step) && step.can_run && !needsRoot(step));
	function tickAll(steps: SetupStep[], value: boolean) {
		changed = { ...changed, ...Object.fromEntries(choosable(steps).map((step) => [step.id, value])) };
	}

	/** The facts of a policy step for several projects: a project that will not be created is not added. */
	function severalPolicyFacts(step: SetupStep): string[] {
		if (!request) return [];
		const adds = isOpenStep(step) && step.projects.length > 0 ? projectsToBe(request, ticked).map((project) => project.slug) : step.projects;
		return policyFacts(step, adds);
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
	<title>{title} · Deploybot</title>
</svelte:head>

{#snippet tag(step: SetupStep)}
	<Badge variant="outline" class="ms-1 align-middle font-normal">{t(step.step === 'host_policy' ? 'setup_tag_host' : 'setup_tag_deploybot')}</Badge>
{/snippet}

{#snippet fold(label: string, body: Snippet)}
	<details class="group min-w-0">
		<summary class="text-muted-foreground hover:text-foreground flex min-h-11 w-fit cursor-pointer items-center gap-1 text-sm underline underline-offset-3">
			<ChevronRight class="size-4 shrink-0 group-open:rotate-90" aria-hidden="true" />{label}
		</summary>
		{@render body()}
	</details>
{/snippet}

{#snippet afterRow(row: AfterRow)}
	<div class="py-2 wrap-anywhere" data-after={row.key}>
		<dt class="inline font-semibold">{row.label}</dt>
		<dd class="inline">
			{row.text ?? ''}
			{#if row.code}
				<ul class="my-1 grid gap-0.5 font-mono text-xs">
					{#each row.code as line (line)}<li>{line}</li>{/each}
				</ul>
				{row.then ?? ''}
			{/if}
		</dd>
	</div>
{/snippet}

{#snippet stepRow(step: SetupStep, sentence: string, facts: string[])}
	{@const result = stepResult(step)}
	{@const root = needsRoot(step)}
	<!-- A row under a group's heading is lighter than the heading. -->
	{@const inGroup = several && step.step !== 'host_policy'}
	{@const weight = inGroup ? 'font-normal' : 'font-medium'}
	{#if open && boxes && isOpenStep(step) && !root}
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
			<span class="min-w-0 leading-snug wrap-anywhere">{sentence}{#if !inGroup}{@render tag(step)}{/if}</span>
		</Label>
	{:else}
		<p class="{weight} wrap-anywhere">{sentence}{#if !inGroup}{@render tag(step)}{/if}</p>
	{/if}
	<div id={`setup-step-${step.id}-facts`} class="text-muted-foreground grid gap-1 break-words">
		{#snippet lines()}
			{#each facts as fact, index (index)}
				<p>{fact}</p>
			{/each}
		{/snippet}
		{#if facts.length > ROWS_SHOWN}{@render fold(t('setup_fold_lines', { count: facts.length }), lines)}{:else}{@render lines()}{/if}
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
	<PageHeader {title} subtitle={t('setup_about')} />
	{#if open && request}
		<div class="grid gap-4">
			{#if impact}<ApprovalLevel {impact} />{/if}
			<ApprovalWho who={setupWho(data, request)} />
			{#if impact}<ApprovalTouches {impact} />{/if}
			{#if story}<ApprovalStory {story} status="pending" />{/if}
		</div>
	{/if}
	<div id="setup-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if outcome}
			<Notice tone={outcome.kind}>{outcome.text}</Notice>
		{/if}
		{#if data.view === 'approved' && request && (existing.length > 0 || request.host)}
			<!-- The spec's "Done." with links to the project and the host (DD tb70). -->
			{#snippet links()}{#each existing as project (project.slug)}<a class="inline-flex min-h-11 items-center me-4 underline underline-offset-3" href="/projects/{project.project_id}">{t('hfile_open_row', { name: project.name })}</a>{/each}{/snippet}
			<div class="flex flex-wrap gap-x-4 text-sm" data-setup-done-links>
				{#if existing.length <= ROWS_SHOWN}{@render links()}{/if}
				{#if request.host}<a class="inline-flex min-h-11 items-center underline underline-offset-3" href="/hosts/{request.host.id}">{t('hfile_open_row', { name: request.host.name })}</a>{/if}
			</div>
			{#if existing.length > ROWS_SHOWN}{@render fold(t('setup_fold_projects', { n: existing.length }), links)}{/if}
		{/if}
		{#if declined}
			<Notice tone="info">{t(SETUP_TEXT.declinedNow)}</Notice>
		{/if}
		{#if open && failed}
			<Notice tone="error">{t(SETUP_TEXT.retry)}</Notice>
		{/if}
	</div>

	{#if story && status && !open}<ApprovalStory class="mt-4" {story} {status} />{/if}

	{#if request && showSteps}
		{#if !open}
			<!-- While it waits, the three lines and the title name them. -->
			<dl class="mt-4 grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
				<dt class="text-muted-foreground">{t('common_organization')}</dt>
				<dd class="break-words">{request.org_name}</dd>
				{#if request.host}
					<dt class="text-muted-foreground">{t('catalog_host')}</dt>
					<dd class="break-words">{request.host.name} · {outcomeText(request.host.status)}</dd>
				{/if}
			</dl>
		{/if}
		{#if effects}<ApprovalEffects class="mt-6" title={t('appr_does')} {effects} />{/if}

		{#if listed}<h2 class="mt-6 text-sm font-medium">{t('setup_steps')}</h2>{/if}
		{#if listed && several}
			<div class="mt-3 grid gap-6">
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
										<span class="min-w-0 leading-snug wrap-anywhere">{groupSentence(group, request)}{@render tag(group.steps[0])}</span>
									</Label>
								{:else}
									{groupSentence(group, request)}{@render tag(group.steps[0])}
								{/if}
							</h2>
							{#if group.step === 'domain'}
								<p class="text-muted-foreground break-words">{domainFact(group.steps[0])}</p>
							{/if}
							{#snippet list()}
								<ul class="grid min-w-0 gap-1 ps-6">
									{#each group.steps as step (step.id)}
										<li class="grid min-w-0 gap-1">{@render stepRow(step, rowSentence(step, request), rowFacts(step))}</li>
									{/each}
								</ul>
							{/snippet}
							{#if foldsRows(group.steps)}
								{@const n = group.steps.length}
								{#if open && on > 0 && group.steps.some(waits)}<p class="text-muted-foreground">{t(SETUP_TEXT.noProjectSeveral)}</p>{/if}
								{#if stepResult(group.steps[0])}<p>{stepResult(group.steps[0])}</p>{/if}
								{@render fold(open && on < n ? t('setup_fold_ticked', { n, on }) : t('setup_fold', { n }), list)}
							{:else}
								{@render list()}
							{/if}
						{/if}
					</section>
				{/each}
			</div>
		{:else if listed}
			<ol class="mt-3 grid gap-4" aria-label={t('setup_steps')}>
				{#each request.steps as step (step.id)}
					<li class="grid min-w-0 gap-1 border-b pb-4 text-sm">{@render stepRow(step, stepSentence(step, request), stepFacts(step, request))}</li>
				{/each}
			</ol>
		{/if}

		{#if after}
			<section class="mt-6 text-sm" aria-labelledby="setup-after">
				<h2 id="setup-after" class="font-medium wrap-anywhere">{after.title}</h2>
				<dl class="mt-1 divide-y">
					{#each after.rows as row (row.key)}{@render afterRow(row)}{/each}
				</dl>
				{#if after.each.length > 0}
					{#snippet each()}<dl class="divide-y">{#each after?.each ?? [] as row (row.key)}{@render afterRow(row)}{/each}</dl>{/snippet}
					{@render fold(t('appr_after_fold', { n: after.each.length }), each)}
				{/if}
				<p class="text-muted-foreground mt-1 text-xs">{t('appr_after_source')}</p>
			</section>
		{/if}
		<ApprovalClaim class="mt-6" text={request.reason} />
	{/if}

	{#if open && request}
		<div class="mt-6 grid gap-4">
			<p class="text-muted-foreground text-sm">
				{#each textParts('appr_link_until') as part, index (index)}{#if part.name}<LocalTime iso={request.expires_at} />{:else}{part.text}{/if}{/each}
				{#if boxes}{t('appr_untick')}{/if}
			</p>
			<div class="flex flex-wrap gap-2">
				<form method="POST" action="?/approve" use:enhance>
					{#each posted as name (name)}
						<Input type="hidden" name="step" value={name} />
					{/each}
					<Button type="submit" disabled={posted.length === 0}>{posted.length === 0 ? t('device_approve') : approveLabel(acting)}</Button>
				</form>
				<form method="POST" action="?/decline" use:enhance>
					<Button type="submit" variant="outline">{t('req_decline')}</Button>
				</form>
			</div>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
