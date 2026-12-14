<script lang="ts">
	import { enhance } from '$lib/forms';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Button } from '@more-than-code/product-kit-web/button';

	let { data, form } = $props();
	const state = $derived(form ?? data);
	const title = $derived(state.view === 'join' && state.projectName ? `Join ${state.projectName}?` : 'Invite');
</script>

<svelte:head>
	<title>{title} · Deploybot</title>
</svelte:head>

<PageHeader title={title}>
	{#snippet before()}<Breadcrumbs items={[{ label: 'Projects', href: '/projects' }, { label: 'Invite' }]} />{/snippet}
</PageHeader>

{#if state.view === 'error'}
	<Notice tone="error">{state.message ?? 'The API is unavailable.'}</Notice>
{:else if state.view === 'member' && state.projectId && state.projectName}
	<p>
		You're already a member of <a class="text-primary underline-offset-4 hover:underline" href="/projects/{state.projectId}"
			>{state.projectName}</a
		>.
	</p>
{:else if state.view === 'join' && state.projectName && state.role}
	<p class="mb-4">You'll join as {state.role}.</p>
	<form method="POST" action="?/accept" use:enhance>
		<Button type="submit">Join</Button>
	</form>
{:else}
	<Notice tone="error">
		This invite link is invalid, expired or already used.
		<a class="text-primary underline-offset-4 hover:underline" href="/projects">Back to projects</a>
	</Notice>
{/if}
