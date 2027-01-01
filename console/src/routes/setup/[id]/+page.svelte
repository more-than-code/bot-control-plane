<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { askedMessage, askedText, claimBy } from '$lib/asked-by';
	import { enhance } from '$lib/forms';
	import { explainStepUp } from '$lib/passkey-gate';
	import { tick, type Snippet } from 'svelte';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t, textParts } from '$lib/i18n';
	import { outcomeText } from '$lib/deploy-log';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalClaim, ApprovalEffects, ApprovalLevel, ApprovalMore, ApprovalStory, ApprovalTouches, ApprovalView, ApprovalWho } from '@more-than-code/product-kit-web/approval';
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
		canTick,
		isRetry,
		domainFact,
		edgeWaits,
		foldsRows,
		groupSentence,
		hostsOfSteps,
		isOpenStep,
		needsRoot,
		policyFacts,
		projectsToBe,
		rootSteps,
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
		waitingEdges,
		waitsForHost,
		waitsForProject,
		wideWarning,
		type SetupRequest,
		type SetupStep,
		type SeveralHost
	} from '$lib/setup-request';
	import { WITHDRAWN_MESSAGE } from '$lib/request-shape';
	import { sentences, setupEffects, setupImpact } from '$lib/approval-effects';
	import { hostFacts, passkeyCause, startsTicked, unlikeOthers } from '$lib/setup-hosts';
	import { setupAfter, type AfterRow } from '$lib/setup-after';
	import { setupStory, type SetupStatus } from '$lib/setup-story';
	import { requestOrgName, setupWho } from '$lib/approval-who';
	import { edgeAddresses, edgeResult, type EdgeAddresses } from '$lib/setup-edge';
	import { routeUrl } from '$lib/edge-routes';
	import { singleRefresh } from '$lib/page-refresh';

	let { data, form } = $props();

	const request = $derived(data.request && { ...data.request, org_name: requestOrgName(data, data.request) });
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	/** An Approve that failed on the way did some steps already: they stay, whatever happens to the link. */
	const partly = $derived((data.request?.steps ?? []).some((step) => step.state === 'done'));
	const refused = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message);
	const message = $derived(refused === WITHDRAWN_MESSAGE && partly ? askedText(data.request, SETUP_TEXT.withdrawnPartly) : askedMessage(data.request, refused));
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
		Object.fromEntries((request?.steps ?? []).map((step) => [step.id, changed[step.id] ?? (request ? startsTicked(step, request) : false)]))
	);
	// Several projects (api-v1 v1.100): the steps show in one group per kind.
	const several = $derived(request != null && request.projects.length > 1);
	// Several hosts (api-v1 v1.105): grouped too, with a row per host that says what it is and who uses it.
	const onHosts = $derived(request != null && request.hosts.length > 0);
	const grouped = $derived(several || onHosts);
	const retry = $derived(request != null && isRetry(request));

	// A step that needs a project waits for it: with no project yet and its Create unticked, it cannot run.
	const waits = (step: SetupStep) => request != null && waitsForProject(step, request, ticked);
	// The title, the level, the rows and the button all follow these steps (docs/spec-approval-effects.md, A1).
	const acting = $derived(request ? actingSteps(request, ticked) : []);
	const root = $derived(request ? rootSteps(request, ticked) : []);
	// An edge the host's root has to allow first (api-v1 v1.111): sent, so that it stays on the link.
	const waiting = $derived(request ? waitingEdges(request, ticked) : []);
	const sent = $derived((request?.steps ?? []).filter((step) => acting.includes(step) || root.includes(step) || waiting.includes(step)));
	const cause = $derived(open && request ? passkeyCause(sent, request) : null);
	// The passkey question names the same cause.
	$effect(() => explainStepUp(cause));
	const title = $derived(request ? setupTitle(open ? acting : settledSteps(request), request, root.length > 0 ? root : waiting) : t('setup_title'));
	const impact = $derived(open && request ? setupImpact(request, ticked) : null);
	const effects = $derived(impact && request ? setupEffects(request, ticked) : null);
	const after = $derived(open && request && data.after ? setupAfter(request, ticked, data.after, data.projects) : null);
	const addresses = $derived(request ? edgeAddresses(request, ticked, open) : []);
	// It stays after the answer, in its new state. An answer the API refused says nothing about where the request stands.
	const status = $derived<SetupStatus | null>(
		declined ? 'declined' : open ? 'pending' : data.view === 'approved' || data.view === 'declined' || data.view === 'expired' ? data.view : null
	);
	const story = $derived(status && request ? setupStory(request, ticked, status, data.after) : null);
	// One change that only touches Deploybot is all in the title and the rows. Lines for a host are always listed.
	const listed = $derived(!open || (request != null && (request.steps.length > 1 || acting.length === 0 || request.steps[0].step === 'host_policy')));
	// With several hosts the lines for a host's root have a box too: a host can be left out whole.
	const boxed = (step: SetupStep) => isOpenStep(step) && (onHosts || !needsRoot(step));
	const boxes = $derived(onHosts || (request?.steps ?? []).filter(boxed).length > 1);
	const existing = $derived((request?.projects ?? []).filter((project) => project.project_id != null));

	/** The edge needs the policy change beside it, and that one is not going to run: the box shows it as left out. */
	const heldBack = (step: SetupStep) => request != null && edgeWaits(step, request, ticked) === 'policy';
	/** Whether a step's own box can be ticked now. */
	const free = (step: SetupStep) => request != null && !heldBack(step) && (canTick(step, request) || (onHosts && needsRoot(step)));
	/** The steps a group's own checkbox ticks. */
	const choosable = (steps: SetupStep[]) => steps.filter((step) => boxed(step) && free(step));
	function tickAll(steps: SetupStep[], value: boolean) {
		changed = { ...changed, ...Object.fromEntries(choosable(steps).map((step) => [step.id, value])) };
	}

	/** The facts of a policy step for several projects: a project that will not be created is not added. */
	function severalPolicyFacts(step: SetupStep): string[] {
		if (!request) return [];
		const adds = isOpenStep(step) && step.projects.length > 0 ? projectsToBe(request, ticked).map((project) => project.slug) : step.projects;
		return policyFacts(step, adds);
	}
	let checking = $state(false);
	/** Reads the page again, and changes nothing. */
	const checkAgain = singleRefresh(() => invalidateAll(), (value) => (checking = value));
	const failed = $derived((request?.steps ?? []).some((step) => step.state === 'failed'));
	const showSteps = $derived(request != null && (data.view === 'form' || data.view === 'approved' || (data.view === 'withdrawn' && partly)) && !declined);

	const outcome = $derived.by(() => {
		if (declined || closed) return null;
		switch (data.view) {
			case 'approved':
				return { kind: 'success' as const, text: t(SETUP_TEXT.approved) };
			case 'withdrawn':
				return { kind: 'info' as const, text: askedText(data.request, partly ? SETUP_TEXT.withdrawnPartly : SETUP_TEXT.withdrawn) };
			case 'declined':
			case 'expired':
			case 'missing':
			case 'invalid':
				return { kind: 'info' as const, text: askedText(data.request, SETUP_TEXT[data.view]) };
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
	<Badge variant="outline" class="ms-1 align-middle font-normal">{t(step.step === 'host_policy' ? 'setup_tag_host' : step.step === 'host_edge' ? 'setup_tag_edge' : 'setup_tag_deploybot')}</Badge>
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

<!-- What a host is now, and why it starts unticked. Never folded: a host that matters must not hide among others. -->
{#snippet hostLines(host: SeveralHost)}
	{@const why = open && request ? unlikeOthers(host, request) : null}
	{#if why}
		<p class="text-warning flex items-start gap-1.5 font-medium" data-unlike={host.id}>
			<TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" /><span class="min-w-0 wrap-anywhere">{why}</span>
		</p>
	{/if}
	{#each hostFacts(host) as fact, index (index)}
		<p class="wrap-anywhere">{fact}</p>
	{/each}
{/snippet}

<!-- A box that ticks all of some steps. -->
{#snippet allBox(steps: SetupStep[], sentence: string, about: SetupStep | null)}
	{@const chosen = choosable(steps)}
	{@const on = chosen.filter((step) => ticked[step.id] === true).length}
	{#if open && chosen.length > 1}
		<Label class="flex min-h-11 items-center gap-2 font-medium">
			<Checkbox checked={on === chosen.length} indeterminate={on > 0 && on < chosen.length} onCheckedChange={(value) => tickAll(steps, value === true)} />
			<span class="min-w-0 leading-snug wrap-anywhere">{sentence}{#if about}{@render tag(about)}{/if}</span>
		</Label>
	{:else}
		{sentence}{#if about}{@render tag(about)}{/if}
	{/if}
{/snippet}

{#snippet stepRow(step: SetupStep, sentence: string, facts: string[], host: SeveralHost | null = null)}
	{@const result = stepResult(step)}
	{@const root = needsRoot(step)}
	{@const edge = edgeResult(step)}
	{@const edgeWait = open && request ? edgeWaits(step, request, ticked) : null}
	<!-- A row under a group's heading is lighter than the heading. -->
	{@const inGroup = grouped && step.step !== 'host_policy' && step.step !== 'host_edge'}
	{@const weight = inGroup ? 'font-normal' : 'font-medium'}
	{#if open && boxes && boxed(step)}
		<!-- The whole label row is the tap target: at least 44 px tall on a phone. -->
		<Label class="flex min-h-11 items-center gap-2 {weight}">
			<Checkbox
				id={`setup-step-${step.id}`}
				checked={ticked[step.id] === true && !heldBack(step)}
				disabled={!free(step)}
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
		{#if host}{@render hostLines(host)}{/if}
		{#snippet lines()}
			{#each facts as fact, index (index)}
				<p>{fact}</p>
			{/each}
		{/snippet}
		{#if facts.length > ROWS_SHOWN && !onHosts}{@render fold(t('setup_fold_lines', { count: facts.length }), lines)}{:else}{@render lines()}{/if}
		{#if step.step === 'host_policy' && step.images.length > 0}
			<ul class="font-mono text-xs break-all" translate="no">
				{#each step.images as image (image)}
					<li>{image}</li>
				{/each}
			</ul>
		{/if}
		{#if edgeWait === 'policy' && !step.occupied}
			<p>{t('setup_edge_needs_policy')}</p>
		{:else if edgeWait === 'root' && !step.occupied}
			<p class="text-foreground font-medium">{t('setup_edge_needs_root')}</p>
		{:else if edgeWait === 'host' && ticked[step.id]}
			<p class="text-foreground font-medium">{t(retry ? 'setup_host_waits_retry' : 'setup_host_waits')}</p>
		{:else if open && isOpenStep(step) && !step.can_run && step.reason && !root}
			{#if request && ticked[step.id] && waitsForHost(step, request)}
				<p class="text-foreground font-medium" data-waits={step.host}>{t(retry ? 'setup_host_waits_retry' : 'setup_host_waits')}</p>
			{:else}
				<p>{t('setup_cannot_run', { reason: step.reason })}</p>
			{/if}
		{/if}
		{#if open && waits(step) && isOpenStep(step) && step.can_run}
			<p>{t(several ? SETUP_TEXT.noProjectSeveral : SETUP_TEXT.noProject)}</p>
		{/if}
		{#if result}
			<p class="text-foreground">{result}</p>
		{/if}
		{#if edge}
			<div class="text-foreground grid gap-1" role="status" data-edge-result>
				<p>{edge.text}</p>
				{#if edge.detail}<p class="wrap-anywhere"><MessageText text={edge.detail} /></p>{/if}
			</div>
			{#if edge.again}
				<Button class="w-fit" variant="outline" onclick={checkAgain} disabled={checking} aria-busy={checking}>{checking ? t('common_refreshing') : t('setup_edge_again')}</Button>
			{/if}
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

<!-- Every address of the host's edge, also of projects this request is not about. -->
{#snippet liveOn(found: EdgeAddresses)}
	{@const n = found.routes?.length ?? 0}
	{#snippet list()}
		<ul class="mt-1 divide-y">
			{#each found.routes ?? [] as route, index (index)}
				<li class="py-2 wrap-anywhere">
					<span class="font-mono text-xs" translate="no">{routeUrl(route)}</span>
					<span class="text-muted-foreground block">{t('setup_live_row', { project: route.project, entry: route.entry })}</span>
				</li>
			{/each}
		</ul>
	{/snippet}
	<section class="mt-6 text-sm" aria-label={t(open ? 'setup_live' : 'setup_live_done', { host: found.host })} data-setup-live>
		<h2 class="font-medium wrap-anywhere">{t(open ? 'setup_live' : 'setup_live_done', { host: found.host })}</h2>
		{#if found.routes == null}
			<p class="mt-1">{t('appr_after_unread')}</p>
		{:else if n === 0}
			<p class="mt-1">{t('setup_live_none')}</p>
		{:else if n > ROWS_SHOWN}
			{@render fold(found.others > 0 ? t('setup_live_fold_others', { n, others: found.others }) : t('setup_live_fold', { n }), list)}
		{:else}
			{@render list()}
		{/if}
		<p class="text-muted-foreground mt-1">{t('setup_live_later')}</p>
	</section>
{/snippet}

<!-- What the request changes: the rows, the steps with their boxes, and the edge's addresses. -->
{#snippet changes(request: SetupRequest)}
	{#if effects}<ApprovalEffects class={open ? '' : 'mt-6'} title={t('appr_does')} {effects} />{/if}

	{#if listed}<h2 class="mt-6 text-sm font-medium">{t('setup_steps')}</h2>{/if}
	{#if listed && grouped}
		<div class="mt-3 grid gap-6">
			{#each stepGroups(request.steps) as group (group.step)}
				{@const on = choosable(group.steps).filter((step) => ticked[step.id] === true).length}
				{#if group.step === 'host_policy' || group.step === 'host_edge'}
					{#each group.steps as step (step.id)}
						<section class="grid min-w-0 gap-1 border-b pb-4 text-sm" aria-label={stepSentence(step, request)} data-setup-group={group.step}>
							{@render stepRow(step, stepSentence(step, request), step.step === 'host_policy' ? severalPolicyFacts(step) : [], request.hosts.find((host) => host.id === step.host))}
						</section>
					{/each}
				{:else}
					<section class="grid min-w-0 gap-1 border-b pb-4 text-sm" aria-label={groupSentence(group, request)} data-setup-group={group.step}>
						<h2 class="font-medium wrap-anywhere">{@render allBox(group.steps, groupSentence(group, request), group.steps[0])}</h2>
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
						{#if group.step === 'host_access' && onHosts}
							<ul class="grid min-w-0 gap-3 ps-6">
								{#each hostsOfSteps(group.steps, request) as host (host.id)}
									{@const steps = group.steps.filter((step) => step.host === host.id)}
									<li class="grid min-w-0 gap-1" data-setup-host={host.id}>
										{#if several}
											<div class="font-medium wrap-anywhere">{@render allBox(steps, t('setup_row_host', { host: host.name }), null)}</div>
											<div class="text-muted-foreground grid gap-1 break-words">{@render hostLines(host)}</div>
											<ul class="grid min-w-0 gap-1 ps-6">
												{#each steps as step (step.id)}
													<li class="grid min-w-0 gap-1">{@render stepRow(step, rowSentence(step, request), rowFacts(step))}</li>
												{/each}
											</ul>
										{:else}
											{@render stepRow(steps[0], t('setup_row_host', { host: host.name }), rowFacts(steps[0]), host)}
										{/if}
									</li>
								{/each}
							</ul>
						{:else if foldsRows(group.steps)}
							{@const n = group.steps.length}
							{#if open && on > 0 && group.steps.some(waits)}<p class="text-muted-foreground">{t(SETUP_TEXT.noProjectSeveral)}</p>{/if}
							{#if stepResult(group.steps[0])}<p>{stepResult(group.steps[0])}</p>{/if}
							{@render fold(open && on < n ? t('setup_fold_ticked', { n, on }) : t('setup_fold', { n }), list)}
						{:else}
							{@render list()}
						{/if}
					</section>
				{/if}
			{/each}
		</div>
	{:else if listed}
		<ol class="mt-3 grid gap-4" aria-label={t('setup_steps')}>
			{#each request.steps as step (step.id)}
				<li class="grid min-w-0 gap-1 border-b pb-4 text-sm">{@render stepRow(step, stepSentence(step, request), stepFacts(step, request))}</li>
			{/each}
		</ol>
	{/if}

	{#each addresses as found, index (index)}{@render liveOn(found)}{/each}
{/snippet}

<!-- What it makes possible. A line the person must see (`keep`) stays in the compact view; the rest comes with "Show everything". -->
{#snippet afterThat(after: NonNullable<ReturnType<typeof setupAfter>>)}
	<section class="mt-2 text-sm" aria-labelledby="setup-after">
		<h2 id="setup-after" class="font-medium wrap-anywhere">{after.title}</h2>
		<dl class="mt-1 divide-y">
			{#each after.rows as row (row.key)}
				{#if row.keep}{@render afterRow(row)}{:else}<ApprovalMore>{@render afterRow(row)}</ApprovalMore>{/if}
			{/each}
		</dl>
		{#if after.each.length > 0}
			{#snippet each()}<dl class="divide-y">{#each after?.each ?? [] as row (row.key)}{@render afterRow(row)}{/each}</dl>{/snippet}
			{@render fold(t('appr_after_fold', { n: after.each.length }), each)}
		{/if}
		{#if after.images.length > 0}
			{#snippet images()}<dl class="divide-y">{#each after?.images ?? [] as row (row.key)}{@render afterRow(row)}{/each}</dl>{/snippet}
			{@render fold(t('appr_after_images_fold', { n: after.images.length }), images)}
		{/if}
		<p class="text-muted-foreground mt-1 text-xs">{t('appr_after_source')}</p>
	</section>
{/snippet}

{#snippet waiting_view(request: SetupRequest)}
	<ApprovalView class="mt-4" impact={impact ?? { severity: 'low' }}>
		{#if impact}<ApprovalLevel {impact} />{/if}
		<ApprovalWho who={setupWho(data, { ...request, hosts: hostsOfSteps(sent, request) })} />
		{#if impact}<ApprovalTouches {impact} />{/if}
		{#if story}<ApprovalStory {story} status="pending" />{/if}
		{@render changes(request)}
		{#if after}
			{#if [...after.rows, ...after.each, ...after.images].some((row) => row.keep)}{@render afterThat(after)}{:else}<ApprovalMore>{@render afterThat(after)}</ApprovalMore>{/if}
		{/if}
		<ApprovalClaim text={request.reason} by={claimBy(request)} />
		<ApprovalMore>
			<p class="text-muted-foreground text-sm">
				{#each textParts('appr_link_until') as part, index (index)}{#if part.name}<LocalTime iso={request.expires_at} />{:else}{part.text}{/if}{/each}
				{#if boxes}{t('appr_untick')}{/if}
			</p>
		</ApprovalMore>
	</ApprovalView>
{/snippet}

<PageBody>
	<PageHeader {title} subtitle={askedText(data.request, 'setup_about')} />
	<div id="setup-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if outcome}
			<Notice tone={outcome.kind}>{outcome.text}</Notice>
		{/if}
		{#if data.view === 'approved' && request && (existing.length > 0 || request.host || onHosts)}
			<!-- The spec's "Done." with links to the project and the host (DD tb70). -->
			{#snippet links()}{#each existing as project (project.slug)}<a class="inline-flex min-h-11 items-center me-4 underline underline-offset-3" href="/projects/{project.project_id}">{t('hfile_open_row', { name: project.name })}</a>{/each}{/snippet}
			<div class="flex flex-wrap gap-x-4 text-sm" data-setup-done-links>
				{#if existing.length <= ROWS_SHOWN}{@render links()}{/if}
				{#if request.host}<a class="inline-flex min-h-11 items-center underline underline-offset-3" href="/hosts/{request.host.id}">{t('hfile_open_row', { name: request.host.name })}</a>{/if}
			</div>
			{#if existing.length > ROWS_SHOWN}{@render fold(t('setup_fold_projects', { n: existing.length }), links)}{/if}
			{#if onHosts}
				<div class="flex flex-wrap gap-x-4 text-sm">
					{#each hostsOfSteps(settledSteps(request), request).filter((host) => host.status !== 'removed') as host (host.id)}<a class="inline-flex min-h-11 items-center underline underline-offset-3" href="/hosts/{host.id}">{t('hfile_open_row', { name: host.name })}</a>{/each}
				</div>
			{/if}
		{/if}
		{#if declined}
			<Notice tone="info">{askedText(data.request, SETUP_TEXT.declinedNow)}</Notice>
		{/if}
		{#if open && failed}
			<Notice tone="error">{t(onHosts ? SETUP_TEXT.retryHosts : SETUP_TEXT.retry)}</Notice>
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
		{#if open}{@render waiting_view(request)}{:else}{@render changes(request)}{/if}
	{/if}

	{#if open && request}
		<div class="mt-4 grid gap-4">
			{#if cause}
				<p class="text-sm wrap-anywhere" data-passkey-cause>{sentences([t('setup_passkey_note'), cause])}</p>
			{/if}
			<div class="flex flex-wrap gap-2">
				<form method="POST" action="?/approve" use:enhance>
					{#each sent as step (step.id)}
						<Input type="hidden" name="step" value={step.id} />
					{/each}
					<Button type="submit" disabled={sent.length === 0}>{sent.length === 0 ? t('device_approve') : approveLabel(acting, request, root.length === 0 && waiting.length > 0)}</Button>
				</form>
				<form method="POST" action="?/decline" use:enhance>
					<Button type="submit" variant="outline">{t('req_decline')}</Button>
				</form>
			</div>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
