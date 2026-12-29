<script lang="ts">
	import { browser } from '$app/environment';
	import { invalidate } from '$app/navigation';
	import { decidedEnrollText } from '$lib/enroll-page';
	import { enhance } from '$lib/forms';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t, textParts } from '$lib/i18n';
	import { orgInWords } from '$lib/org-name';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { ApprovalEffects, ApprovalMore, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { actionUrl } from '$lib/url';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Select from '@more-than-code/product-kit-web/select';
	import { actImpact, hostEffects } from '$lib/approval-pages';
	import { enrollWho } from '$lib/approval-who';

	let { data, form } = $props();
	const message = $derived(form?.message || data.message);

	// api-v1 v1.70: only orgs the user owns or administers can take a host.
	const adminOrgs = $derived(data.orgs.filter((org) => org.role === 'owner' || org.role === 'admin').map((org) => ({ id: org.id, name: orgInWords(org) })));
	let orgId = $state('');
	let projectId = $state('');
	let level = $state('deploy');
	const chosenOrg = $derived(orgId || (adminOrgs.length === 1 ? adminOrgs[0].id : ''));
	const orgProjects = $derived(data.projects.filter((project) => project.org_id === chosenOrg));

	const project = $derived(orgProjects.find((item) => item.id === projectId) ?? null);
	const who = $derived(enrollWho(data, chosenOrg, project?.name ?? null));
	const effects = $derived(hostEffects(1, adminOrgs.find((org) => org.id === chosenOrg)?.name ?? null, project && { name: project.name, level }));

	// After approval the agent collects its credential on its next check (every 5 s): reload until it has.
	$effect(() => {
		if (!browser || data.request?.status !== 'approved' || !data.request.org_id) return;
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
	<title>{t('enroll_page')} · Deploybot</title>
</svelte:head>

<!-- The machine that asks. Its name and code are what the person compares with their terminal. -->
{#snippet machine(request: NonNullable<typeof data.request>)}
	<Card.Root>
		<Card.Content class="grid gap-3">
			<p class="font-medium">{t('enroll_warning')}</p>
			<dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
				<dt class="text-muted-foreground">{t('enroll_host_name')}</dt>
				<dd class="font-mono break-all">{request.hostname}</dd>
				<dt class="text-muted-foreground">{t('enroll_system')}</dt>
				<dd>{request.os} {request.arch}</dd>
				<ApprovalMore>
					<dt class="text-muted-foreground">{t('enroll_agent')}</dt>
					<dd>{request.agent_version || t('status_unknown')}</dd>
				</ApprovalMore>
				<dt class="text-muted-foreground">{t('enroll_from')}</dt>
				<dd class="font-mono break-all">{request.remote_addr}</dd>
				<ApprovalMore>
					<dt class="text-muted-foreground">{t('enroll_asked')}</dt>
					<dd>{#if request.created_at}<LocalTime iso={request.created_at} />{/if}</dd>
				</ApprovalMore>
				<dt class="text-muted-foreground">{t('enroll_code')}</dt>
				<dd class="font-mono">{#each textParts('enroll_code_expires', { code: request.user_code }) as part, index (index)}{#if part.name}<LocalTime iso={request.expires_at} />{:else}{part.text}{/if}{/each}</dd>
			</dl>
		</Card.Content>
	</Card.Root>
{/snippet}

<PageBody>
	<PageHeader title={t('enroll_title')} />
	{#if message}
		<Notice tone="error"><MessageText text={message} /></Notice>
	{/if}

	{#if data.request && data.request.status === 'pending'}
		{@const request = data.request}
		{#if adminOrgs.length === 0}
			<div class="mb-4">{@render machine(request)}</div>
			<Notice tone="error">{t('enroll_admin_only')}</Notice>
		{:else}
			{@const impact = actImpact('host')}
			<ApprovalView class={message ? 'mt-4' : ''} {impact}>
				<ApprovalGlance {impact} {who} />
				{@render machine(request)}
				<ApprovalEffects title={t('appr_does')} {effects} />
			</ApprovalView>
			<form method="POST" action={actionUrl('approve', { code: data.code || undefined })} use:enhance class="my-4 grid gap-3">
				<Input type="hidden" name="code" value={data.code} />
				<Label class="grid min-w-0 gap-1.5" for="enroll-org">
					{t('common_organization')}
					<Select.Root type="single" name="org_id" value={chosenOrg} onValueChange={(value) => ((orgId = value), (projectId = ''))}>
						<Select.Trigger id="enroll-org" class="w-full min-w-0"><span class="truncate">{adminOrgs.find((org) => org.id === chosenOrg)?.name ?? t('shell_choose_org')}</span></Select.Trigger>
						<Select.Content class="max-w-[calc(100vw-2rem)]">
							{#each adminOrgs as org (org.id)}
								<Select.Item value={org.id} label={org.name}><span class="min-w-0 break-words whitespace-normal">{org.name}</span></Select.Item>
							{/each}
						</Select.Content>
					</Select.Root>
				</Label>
				<Label class="grid gap-1.5" for="enroll-name">
					{t('common_name')}
					<Input id="enroll-name" name="name" value={request.hostname} maxlength={63} autocomplete="off" autocapitalize="off" spellcheck="false" />
				</Label>
				<Label class="grid gap-1.5" for="enroll-project">
					{t('enroll_project_access')}
					<Select.Root type="single" name="grant_project_id" bind:value={projectId}>
						<Select.Trigger id="enroll-project" class="w-full">
							{orgProjects.find((project) => project.id === projectId)?.name ?? t('enroll_no_project')}
						</Select.Trigger>
						<Select.Content>
							<Select.Item value="" label={t('enroll_no_project')}>{t('enroll_no_project')}</Select.Item>
							{#each orgProjects as project (project.id)}
								<Select.Item value={project.id} label={project.name}>{project.name}</Select.Item>
							{/each}
						</Select.Content>
					</Select.Root>
				</Label>
				{#if projectId !== ''}
					<Label class="grid gap-1.5" for="enroll-level">
						{t('enroll_access_level')}
						<Select.Root type="single" name="grant_level" bind:value={level}>
							<Select.Trigger id="enroll-level" class="w-full">{level === 'metrics' ? t('access_metrics') : t('access_deploy')}</Select.Trigger>
							<Select.Content>
								<Select.Item value="deploy" label={t('access_deploy')}>{t('access_deploy')}</Select.Item>
								<Select.Item value="metrics" label={t('access_metrics')}>{t('access_metrics')}</Select.Item>
							</Select.Content>
						</Select.Root>
					</Label>
				{/if}
				<div>
					<Button type="submit" disabled={!chosenOrg}>{t('enroll_approve')}</Button>
				</div>
			</form>
			<form method="POST" action={actionUrl('deny', { code: data.code || undefined })} use:enhance>
				<Input type="hidden" name="code" value={data.code} />
				<Button type="submit" variant="outline">{t('enroll_deny')}</Button>
			</form>
		{/if}
	{:else if data.request}
		<p class="mb-2">{decidedEnrollText(data.request)}</p>
		{#if data.request.host_id}
			<p><a class="text-primary underline-offset-4 hover:underline" href={`/hosts/${data.request.host_id}`}>{t('enroll_open_host')}</a></p>
		{/if}
	{:else}
		<p class="mb-4">{#each textParts('enroll_enter_code') as part, index (index)}{#if part.name}<code>install.sh enroll --approve</code>{:else}{part.text}{/if}{/each}</p>
		<Card.Root>
			<Card.Content>
				<form method="GET" class="grid gap-3">
					<Label class="grid gap-1.5" for="enroll-code">
						{t('enroll_code')}
						<Input id="enroll-code" class="font-mono" name="code" value={data.code} autocomplete="off" autocapitalize="off" spellcheck="false" required />
					</Label>
					<div>
						<Button type="submit">{t('enroll_continue')}</Button>
					</div>
				</form>
			</Card.Content>
		</Card.Root>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
