<script lang="ts">
	import { browser } from '$app/environment';
	import { invalidate, invalidateAll } from '$app/navigation';
	import { applyAction, enhance } from '$lib/forms';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { tick } from 'svelte';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalStory, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Select from '@more-than-code/product-kit-web/select';
	import { actImpact, hostEffects, requestStory } from '$lib/approval-pages';
	import { hostApprovalWho, requestOrgName } from '$lib/approval-who';
	import type { SetupStatus } from '$lib/setup-story';
	import { askedBy, HOST_APPROVAL_TEXT, hostApprovalTitle, itemFacts, itemName, itemNotes, proposedGrant, resultText, tickedAtLoad } from '$lib/host-approval';
	import { t } from '$lib/i18n';

	let { data, form } = $props();

	const request = $derived(data.request && { ...data.request, org_name: requestOrgName(data, data.request) });
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message);
	const open = $derived(data.view === 'form' && request != null && !declined);
	const outcome = $derived(declined || data.view === 'form' || data.view === 'error' || data.view === 'approved' ? null : t(HOST_APPROVAL_TEXT[data.view]));
	const added = $derived((request?.items ?? []).filter((item) => item.state === 'approved' || item.state === 'enrolled').length);

	// The person's ticks over the defaults. They stay when the page loads again; a machine that can no longer be added is left out.
	let changed = $state<Record<string, boolean>>({});
	const posted = $derived((request?.items ?? []).filter((item) => item.can_run && (changed[item.code] ?? tickedAtLoad(item))).map((item) => item.code));

	// The person's project access over what the agent proposed. '' is no project.
	let pickedProject = $state<string | null>(null);
	let pickedLevel = $state<string | null>(null);
	const proposed = $derived(request ? proposedGrant(request) : null);
	const project = $derived(request?.projects.find((item) => item.id === (pickedProject ?? proposed?.project_id)) ?? null);
	const level = $derived(pickedLevel ?? proposed?.level ?? 'deploy');
	const asProposed = $derived(proposed != null && project?.id === proposed.project_id && level === proposed.level);

	const status = $derived<SetupStatus | null>(
		declined ? 'declined' : open ? 'pending' : data.view === 'approved' || data.view === 'declined' || data.view === 'expired' ? data.view : null
	);
	// Once approved, what the person picked is no longer on the page: the strip then says only what was added.
	const next = $derived(open && project ? t(level === 'metrics' ? 'appr_story_can_see' : 'appr_story_can_deploy') : null);
	const story = $derived(status && request ? requestStory(status, t('appr_story_host', { count: open ? posted.length : added }), next, request.reason) : null);

	let sending = $state(false);

	/** Shows the answer, then loads the page again, which holds every machine's result. */
	const send: SubmitFunction = ({ cancel }) => {
		if (sending) return cancel();
		sending = true;
		return async ({ result }) => {
			await applyAction(result);
			if (result.type === 'success' || (result.type === 'failure' && result.data?.stale)) await invalidateAll();
			sending = false;
			await tick();
			document.getElementById('enroll-result')?.focus();
		};
	};

	// An approved machine collects its credential on its next check (every 5 s): reload for two minutes, until all have.
	const arriving = $derived((request?.items ?? []).some((item) => item.state === 'approved'));
	$effect(() => {
		if (!browser || !arriving) return;
		let left = 24;
		const timer = setInterval(() => {
			left -= 1;
			if (left <= 0) clearInterval(timer);
			void invalidate('enroll:request');
		}, 5000);
		return () => clearInterval(timer);
	});
</script>

<svelte:head>
	<title>{t('enrolls_title')} · Deploybot</title>
</svelte:head>

<PageBody>
	<PageHeader title={request ? hostApprovalTitle(request) : t('enrolls_title')} subtitle={t('remove_about')} />
	<div id="enroll-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if outcome}
			<Notice tone="info">{outcome}</Notice>
		{/if}
		{#if data.view === 'approved'}
			<Notice tone={added > 0 ? 'success' : 'info'}>{added > 0 ? t('enrolls_added', { count: added }) : t('enrolls_none')}</Notice>
		{/if}
		{#if declined}
			<Notice tone="info">{t(HOST_APPROVAL_TEXT.declinedNow)}</Notice>
		{/if}
	</div>

	{#if story && status && !open}<ApprovalStory class="mt-4" {story} {status} />{/if}

	{#if request && (open || data.view === 'approved')}
		{#if open}
			{@const impact = actImpact('host')}
			<ApprovalView class="mt-4" {impact}>
				<ApprovalGlance {impact} who={hostApprovalWho(data, request, project?.name ?? null)} {story} />
				<ApprovalEffects title={t('appr_does')} effects={hostEffects(posted.length, request.org_name, project && { name: project.name, level })} />
				<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
					<dt class="text-muted-foreground">{t('enrolls_asked_by')}</dt>
					<!-- The connection gave itself this name: plain text. -->
					<dd class="wrap-anywhere" translate="no">{askedBy(request)}</dd>
					<ApprovalMore>
						<dt class="text-muted-foreground">{t('invite_expires')}</dt>
						<dd><LocalTime iso={request.expires_at} /></dd>
					</ApprovalMore>
				</dl>
				<ApprovalClaim text={request.reason} />
			</ApprovalView>
		{:else if request.reason !== ''}<ApprovalClaim class="mt-6" text={request.reason} />{/if}

		{#if open}
			<div class="mt-6 grid gap-3">
				<div class="grid gap-1.5">
					<Label for="enroll-project">{t('enroll_project_access')}</Label>
					<Select.Root type="single" disabled={sending} bind:value={() => project?.id ?? '', (value) => (pickedProject = value)}>
						<Select.Trigger id="enroll-project" class="w-full" aria-describedby="enroll-access-notes">
							<span class="truncate">{project?.name ?? t('enroll_no_project')}</span>
						</Select.Trigger>
						<Select.Content>
							<Select.Item value="" label={t('enroll_no_project')}>{t('enroll_no_project')}</Select.Item>
							{#each request.projects as item (item.id)}
								<Select.Item value={item.id} label={item.name}>{item.name}</Select.Item>
							{/each}
						</Select.Content>
					</Select.Root>
				</div>
				{#if project}
					<div class="grid gap-1.5">
						<Label for="enroll-level">{t('enroll_access_level')}</Label>
						<Select.Root type="single" disabled={sending} bind:value={() => level, (value) => (pickedLevel = value)}>
							<Select.Trigger id="enroll-level" class="w-full" aria-describedby="enroll-access-notes">{level === 'metrics' ? t('access_metrics') : t('access_deploy')}</Select.Trigger>
							<Select.Content>
								<Select.Item value="deploy" label={t('access_deploy')}>{t('access_deploy')}</Select.Item>
								<Select.Item value="metrics" label={t('access_metrics')}>{t('access_metrics')}</Select.Item>
							</Select.Content>
						</Select.Root>
					</div>
				{/if}
				<div id="enroll-access-notes" class="text-muted-foreground grid gap-1 text-sm empty:hidden">
					{#if asProposed}<p>{t('enrolls_proposed')}</p>{/if}
					{#if project && level === 'deploy'}<p class="text-foreground">{t('enrolls_deploy')}</p>{/if}
				</div>
			</div>
		{/if}

		<ul class="mt-6 grid" aria-label={t('remove_hosts')}>
			{#each request.items as item (item.code)}
				{@const result = open ? null : resultText(item)}
				<li class="grid min-w-0 border-b py-2 text-sm">
					{#if open}
						<!-- The whole label row is the tap target: at least 44 px tall on a phone. -->
						<Label class="flex min-h-11 items-center gap-2 font-medium">
							<Checkbox
								checked={posted.includes(item.code)}
								disabled={!item.can_run || sending}
								aria-describedby="enroll-facts-{item.code}"
								onCheckedChange={(value) => (changed[item.code] = value === true)}
							/>
							<span class="min-w-0 leading-snug wrap-anywhere" translate="no">{itemName(item)}</span>
							<span class="text-muted-foreground ml-auto shrink-0 font-mono font-normal" translate="no">{item.machine ? item.code : ''}</span>
						</Label>
					{:else}
						<p class="flex items-center gap-2 font-medium">
							{#if item.host}
								<a class="text-primary inline-flex min-h-11 min-w-0 items-center wrap-anywhere underline-offset-4 hover:underline" href={`/hosts/${item.host.id}`} translate="no">{item.host.name}</a>
							{:else}
								<span class="min-w-0 py-1 wrap-anywhere" translate="no">{itemName(item)}</span>
							{/if}
							<span class="text-muted-foreground ml-auto shrink-0 font-mono font-normal" translate="no">{itemName(item) === item.code ? '' : item.code}</span>
						</p>
					{/if}
					<div id="enroll-facts-{item.code}" class={['text-muted-foreground grid gap-1 pb-1 wrap-anywhere', open && 'pl-6']}>
						{#if result}
							<p class="text-foreground">{result}</p>
						{:else}
							{#each itemNotes(item) as note (note)}<p class="text-foreground">{note}</p>{/each}
							{#each itemFacts(item) as fact (fact)}<p>{fact}</p>{/each}
						{/if}
					</div>
				</li>
			{/each}
		</ul>
	{/if}

	{#if open}
		<div class="mt-6 grid gap-4">
			<p class="text-sm">{t('enrolls_safety')}</p>
			<div class="flex flex-wrap gap-2">
				<form method="POST" action="?/approve" use:enhance={send}>
					{#each posted as code (code)}
						<Input type="hidden" name="item" value={code} />
					{/each}
					{#if project}
						<Input type="hidden" name="grant_project_id" value={project.id} />
						<Input type="hidden" name="grant_level" value={level} />
					{/if}
					<Button type="submit" disabled={sending || posted.length === 0}>{t('enrolls_approve', { count: posted.length })}</Button>
				</form>
				<form method="POST" action="?/decline" use:enhance={send}>
					<Button type="submit" variant="outline" disabled={sending}>{t('req_decline')}</Button>
				</form>
			</div>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
