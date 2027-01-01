<script lang="ts">
	import { browser } from '$app/environment';
	import { invalidate, invalidateAll } from '$app/navigation';
	import { askedMessage, askedText, claimBy } from '$lib/asked-by';
	import { applyAction, enhance } from '$lib/forms';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { tick } from 'svelte';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import HostRulesMissing from '$lib/components/HostRulesMissing.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import ProjectAccessFields from '$lib/components/ProjectAccessFields.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalStory, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { actImpact, hostEffects, requestStory } from '$lib/approval-pages';
	import { hostApprovalWho, requestOrgName } from '$lib/approval-who';
	import type { SetupStatus } from '$lib/setup-story';
	import { askedBy, HOST_APPROVAL_TEXT, hostApprovalTitle, itemFacts, itemName, itemNotes, proposedGrants, resultText, tickedAtLoad } from '$lib/host-approval';
	import { t } from '$lib/i18n';
	import { explainStepUp } from '$lib/passkey-gate';
	import { GRANT_FIELD, grantPasskeyCause, grantProjects, grantValue, namedGrants, rulesUnknown, sameGrants, type Grant } from '$lib/project-grants';

	let { data, form } = $props();

	const request = $derived(data.request && { ...data.request, org_name: requestOrgName(data, data.request) });
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(askedMessage(data.request, form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message));
	const open = $derived(data.view === 'form' && request != null && !declined);
	const outcome = $derived(declined || data.view === 'form' || data.view === 'error' || data.view === 'approved' ? null : askedText(data.request, HOST_APPROVAL_TEXT[data.view]));
	const added = $derived((request?.items ?? []).filter((item) => item.state === 'approved' || item.state === 'enrolled').length);

	// The person's ticks over the defaults. They stay when the page loads again; a machine that can no longer be added is left out.
	let changed = $state<Record<string, boolean>>({});
	const posted = $derived((request?.items ?? []).filter((item) => item.can_run && (changed[item.code] ?? tickedAtLoad(item))).map((item) => item.code));

	// The person's project access over what the agent proposed. A project that is gone when the page loads again is left out.
	const projects = $derived(request ? grantProjects(request.projects, data.projects) : []);
	let changedGrants = $state<Grant[] | null>(null);
	const proposed = $derived(request ? proposedGrants(request) : []);
	const grants = $derived(changedGrants?.filter((grant) => projects.some((project) => project.id === grant.project_id)) ?? proposed);
	const picked = $derived(namedGrants(grants, projects));
	const asProposed = $derived(proposed.length > 0 && sameGrants(grants, proposed));
	const deploys = $derived(grants.some((grant) => grant.level === 'deploy'));
	const cause = $derived(open ? grantPasskeyCause(grants, projects, data.projects) : null);
	// The passkey question names the protected project.
	$effect(() => explainStepUp(cause));

	const status = $derived<SetupStatus | null>(
		declined ? 'declined' : open ? 'pending' : data.view === 'approved' || data.view === 'declined' || data.view === 'expired' ? data.view : null
	);
	// Once approved, what the person picked is no longer on the page: the strip then says only what was added.
	const next = $derived(!open || grants.length === 0 ? null : t(grants.length > 1 ? 'appr_story_can_several' : deploys ? 'appr_story_can_deploy' : 'appr_story_can_see', { n: grants.length }));
	const story = $derived(status && request ? requestStory(status, t('appr_story_host', { count: open ? posted.length : added }), next, request.reason, request) : null);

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

	// An approved machine collects its credential on its next check (every 5 s), then reports the host's own rules:
	// reload for two minutes, until all have done both.
	const arriving = $derived((request?.items ?? []).some((item) => item.state === 'approved') || data.hosts.some(rulesUnknown));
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
	<PageHeader title={request ? hostApprovalTitle(request) : t('enrolls_title')} subtitle={askedText(data.request, 'remove_about')} />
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
			<Notice tone="info">{askedText(data.request, HOST_APPROVAL_TEXT.declinedNow)}</Notice>
		{/if}
	</div>

	{#if story && status && !open}<ApprovalStory class="mt-4" {story} {status} />{/if}

	{#if request && (open || data.view === 'approved')}
		{#if open}
			{@const impact = actImpact('host')}
			<ApprovalView class="mt-4" {impact}>
				<ApprovalGlance {impact} who={hostApprovalWho(data, request, picked.map((project) => project.name))} {story} />
				<ApprovalEffects title={t('appr_does')} effects={hostEffects(posted.length, request.org_name, picked)} />
				<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
					<dt class="text-muted-foreground">{t('enrolls_asked_by')}</dt>
					<!-- The connection gave itself this name: plain text. -->
					<dd class="wrap-anywhere" translate={request.assistant ? undefined : 'no'}>{askedBy(request)}</dd>
					<ApprovalMore>
						<dt class="text-muted-foreground">{t('invite_expires')}</dt>
						<dd><LocalTime iso={request.expires_at} /></dd>
					</ApprovalMore>
				</dl>
				<ApprovalClaim text={request.reason} by={claimBy(request)} />
			</ApprovalView>
		{:else if request.reason !== ''}<ApprovalClaim class="mt-6" text={request.reason} by={claimBy(request)} />{/if}

		{#if open}
			<div class="mt-6 grid gap-3">
				<ProjectAccessFields {projects} bind:grants={() => grants, (value) => (changedGrants = value)} disabled={sending} notes="enroll-access-notes" />
				<div id="enroll-access-notes" class="text-muted-foreground grid gap-1 text-sm empty:hidden">
					{#if asProposed}<p>{askedText(request, 'enrolls_proposed')}</p>{/if}
					{#if deploys}<p class="text-foreground">{t(grants.length > 1 ? 'enrolls_deploy_several' : 'enrolls_deploy')}</p>{/if}
				</div>
			</div>
		{/if}

		<ul class="mt-6 grid" aria-label={t('remove_hosts')}>
			{#each request.items as item (item.code)}
				{@const result = open ? null : resultText(item)}
				{@const host = open ? undefined : data.hosts.find((joined) => joined.id === item.host?.id)}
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
							{#if host}<HostRulesMissing {host} projects={data.projects} />{/if}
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
					{#each grants as grant (grant.project_id)}
						<Input type="hidden" name={GRANT_FIELD} value={grantValue(grant)} />
					{/each}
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
