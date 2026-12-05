<script lang="ts">
	import { browser } from '$app/environment';
	import { invalidate } from '$app/navigation';
	import { enhance } from '$lib/forms';
	import Notice from '$lib/components/Notice.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import PageHeader from '$lib/components/PageHeader.svelte';
	import { actionUrl } from '$lib/url';
	import { Button } from '$lib/components/ui/button';
	import * as Card from '$lib/components/ui/card';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import * as Select from '$lib/components/ui/select';

	let { data, form } = $props();

	// api-v1 v1.70: only orgs the user owns or administers can take a host.
	const adminOrgs = $derived(data.orgs.filter((org) => org.role === 'owner' || org.role === 'admin'));
	let orgId = $state('');
	let projectId = $state('');
	let level = $state('deploy');
	const chosenOrg = $derived(orgId || (adminOrgs.length === 1 ? adminOrgs[0].id : ''));
	const orgProjects = $derived(data.projects.filter((project) => project.org_id === chosenOrg));

	const statusText: Record<string, string> = {
		approved: 'Approved. The host collects its credential in a few seconds.',
		consumed: 'This host is enrolled.',
		denied: 'This request was denied. To try again, run the enrol command on the host again.',
		expired: 'This request has expired. Run the enrol command on the host again to get a new link.'
	};

	// After approval the agent collects its credential on its next check (every 5 s): reload until it has.
	$effect(() => {
		if (!browser || data.request?.status !== 'approved') return;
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
	<title>Approve host · Deploybot</title>
</svelte:head>

<PageHeader title="Approve a host" />
{#if form?.message || data.message}
	<Notice kind="error">{form?.message ?? data.message}</Notice>
{/if}

{#if data.request && data.request.status === 'pending'}
	{@const request = data.request}
	<Card.Root class="mb-4">
		<Card.Content class="grid gap-3">
			<p class="font-medium">Approve only a host you are setting up right now.</p>
			<dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
				<dt class="text-muted-foreground">Host name</dt>
				<dd class="font-mono break-all">{request.hostname}</dd>
				<dt class="text-muted-foreground">System</dt>
				<dd>{request.os} {request.arch}</dd>
				<dt class="text-muted-foreground">Agent</dt>
				<dd>{request.agent_version || 'unknown'}</dd>
				<dt class="text-muted-foreground">Connected from</dt>
				<dd class="font-mono break-all">{request.remote_addr}</dd>
				<dt class="text-muted-foreground">Asked</dt>
				<dd>{#if request.created_at}<LocalTime iso={request.created_at} />{/if}</dd>
				<dt class="text-muted-foreground">Code</dt>
				<dd class="font-mono">{request.user_code}, expires <LocalTime iso={request.expires_at} /></dd>
			</dl>
		</Card.Content>
	</Card.Root>
	{#if adminOrgs.length === 0}
		<Notice kind="error">Only an organization owner or admin can approve a host. Ask one of them to open this link.</Notice>
	{:else}
		<form method="POST" action={actionUrl('approve', { code: data.code || undefined })} use:enhance class="mb-4 grid max-w-lg gap-3">
			<Input type="hidden" name="code" value={data.code} />
			<Label class="grid gap-1.5" for="enroll-org">
				Organization
				<Select.Root type="single" name="org_id" value={chosenOrg} onValueChange={(value) => ((orgId = value), (projectId = ''))}>
					<Select.Trigger id="enroll-org" class="w-full">
						{adminOrgs.find((org) => org.id === chosenOrg)?.name ?? 'Choose an organization'}
					</Select.Trigger>
					<Select.Content>
						{#each adminOrgs as org (org.id)}
							<Select.Item value={org.id} label={org.name}>{org.name}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</Label>
			<Label class="grid gap-1.5" for="enroll-name">
				Name
				<Input id="enroll-name" name="name" value={request.hostname} maxlength={63} autocomplete="off" autocapitalize="off" spellcheck="false" />
			</Label>
			<Label class="grid gap-1.5" for="enroll-project">
				Project access (optional)
				<Select.Root type="single" name="grant_project_id" bind:value={projectId}>
					<Select.Trigger id="enroll-project" class="w-full">
						{orgProjects.find((project) => project.id === projectId)?.name ?? 'No project'}
					</Select.Trigger>
					<Select.Content>
						<Select.Item value="" label="No project">No project</Select.Item>
						{#each orgProjects as project (project.id)}
							<Select.Item value={project.id} label={project.name}>{project.name}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</Label>
			{#if projectId !== ''}
				<Label class="grid gap-1.5" for="enroll-level">
					Access level
					<Select.Root type="single" name="grant_level" bind:value={level}>
						<Select.Trigger id="enroll-level" class="w-full">{level}</Select.Trigger>
						<Select.Content>
							<Select.Item value="deploy">deploy</Select.Item>
							<Select.Item value="metrics">metrics</Select.Item>
						</Select.Content>
					</Select.Root>
				</Label>
			{/if}
			<div>
				<Button type="submit" disabled={!chosenOrg}>Approve host</Button>
			</div>
		</form>
		<form method="POST" action={actionUrl('deny', { code: data.code || undefined })} use:enhance>
			<Input type="hidden" name="code" value={data.code} />
			<Button type="submit" variant="outline">Deny</Button>
		</form>
	{/if}
{:else if data.request}
	<p class="mb-2">{statusText[data.request.status] ?? 'This request cannot be used.'}</p>
	{#if data.request.host_id}
		<p><a class="text-primary underline-offset-4 hover:underline" href={`/hosts/${data.request.host_id}`}>Open the host</a></p>
	{/if}
{:else}
	<p class="mb-4">Enter the code the host printed after <code>install.sh enroll --approve</code>.</p>
	<Card.Root>
		<Card.Content>
			<form method="GET" class="grid gap-3">
				<Label class="grid gap-1.5" for="enroll-code">
					Code
					<Input id="enroll-code" class="font-mono" name="code" value={data.code} autocomplete="off" autocapitalize="off" spellcheck="false" required />
				</Label>
				<div>
					<Button type="submit">Continue</Button>
				</div>
			</form>
		</Card.Content>
	</Card.Root>
{/if}
