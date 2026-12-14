<script lang="ts">
	import { enhance } from '$lib/forms';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { actionUrl } from '$lib/url';

	let { data, form } = $props();

	const message = $derived(form?.message ?? data.message);
	const approveAction = $derived(data.request ? actionUrl('approve', { request: data.request.id }) : '');
	const denyAction = $derived(data.request ? actionUrl('deny', { request: data.request.id }) : '');
</script>

<svelte:head>
	<title>Allow access? · Deploybot</title>
</svelte:head>

<PageHeader title="Allow access?" />
{#if message}
	<Notice tone="error">{message}</Notice>
{/if}
{#if data.request}
	<p class="mb-2 flex flex-wrap items-center gap-2">
		<strong>{data.request.client.name}</strong>
		{#if !data.request.client.verified}
			<Badge variant="outline" class="text-status-unknown">Unverified app</Badge>
		{/if}
	</p>
	<p class="mb-2 font-mono text-sm break-all">{data.request.redirect_host}</p>
	<p class="mb-4">acts as you, with your role in each of your {data.request.projects_count} projects (as an organization admin, that includes your organization's projects). It cannot change organizations, members or host access, or approve a new host.</p>
	<form method="POST" class="flex flex-wrap gap-2" use:enhance>
		<Input type="hidden" name="request" value={data.request.id} />
		<Button type="submit" formaction={approveAction}>Allow</Button>
		<Button type="submit" variant="outline" formaction={denyAction}>Deny</Button>
	</form>
{/if}
