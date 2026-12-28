<script lang="ts">
	import { enhance } from '$lib/forms';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t, textParts } from '$lib/i18n';
	import { roleName } from '$lib/roles';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Button } from '@more-than-code/product-kit-web/button';

	let { data, form } = $props();
	const state = $derived(form ?? data);
	const title = $derived(state.view === 'join' && state.projectName ? t('join_title', { project: state.projectName }) : t('join_invite'));
</script>

<svelte:head>
	<title>{title} · Deploybot</title>
</svelte:head>

<PageHeader title={title}>
	{#snippet before()}<Breadcrumbs items={[{ label: t('shell_projects'), href: '/projects' }, { label: t('join_invite') }]} />{/snippet}
</PageHeader>

{#if state.view === 'error'}
	<Notice tone="error"><MessageText text={state.message ?? t('api_unavailable')} /></Notice>
{:else if state.view === 'member' && state.projectId && state.projectName}
	<p>
		{#each textParts('join_member') as part, index (index)}{#if part.name}<a
					class="text-primary underline-offset-4 hover:underline"
					href="/projects/{state.projectId}">{state.projectName}</a
				>{:else}{part.text}{/if}{/each}
	</p>
{:else if state.view === 'join' && state.projectName && state.role}
	<p class="mb-4 break-words">{t('join_role', { role: roleName(state.role) })}</p>
	{#if state.joins}<p class="mb-4 break-words">{t('join_org', { org: state.joins })}</p>{/if}
	<form method="POST" action="?/accept" use:enhance>
		<Button type="submit">{t('join_button')}</Button>
	</form>
{:else}
	<Notice tone="error">
		{t('join_invalid')}
		<a class="text-primary underline-offset-4 hover:underline" href="/projects">{t('back_to_projects')}</a>
	</Notice>
{/if}
