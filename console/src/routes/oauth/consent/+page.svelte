<script lang="ts">
	import { fromAction } from 'svelte/attachments';
	import { enhance } from '$lib/forms';
	import { ConsentCard, ConsentUnavailable } from '@more-than-code/product-kit-web/consent';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { messageText, t, textParts } from '$lib/i18n';
	import { ApprovalEffects } from '@more-than-code/product-kit-web/approval';
	import { actImpact, appEffects } from '$lib/approval-pages';
	import { visibleName } from '$lib/request-shape';
	import { appWho } from '$lib/approval-who';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import { actionUrl } from '$lib/url';

	let { data, form } = $props();

	let busy = $state(false);
	const message = $derived.by(() => {
		const text = form?.message ?? data.message;
		return text ? messageText(text) : null;
	});
	const approveAction = $derived(data.request ? actionUrl('approve', { request: data.request.id }) : '');
	const denyAction = $derived(data.request ? actionUrl('deny', { request: data.request.id }) : '');
	// The console's enhance stops the kit card's own submit handler, so the submit callback disables the buttons
	// while the decision posts; an error answer frees them (a redirect leaves the page).
	const attach = fromAction(enhance, () => () => {
		busy = true;
		return async ({ update }) => {
			await update();
			busy = false;
		};
	});
</script>

<svelte:head>
	<title>{t('grant_title')} · Deploybot</title>
</svelte:head>

<PageBody width="narrow">
	{#if data.request}
		<ConsentCard
			title={t('grant_title')}
			unverified={!data.request.client.verified}
			returnsTo={data.request.redirect_host}
			who={appWho(data, data.request.client.name)}
			impact={actImpact('app')}
			allowLabel={t('appr_app_button')}
			error={message ?? undefined}
			bind:busy
			allowAction={approveAction}
			denyAction={denyAction}
			{attach}
		>
			{#snippet lead()}{#each textParts('grant_lead') as part, index (index)}{#if part.name}<strong class="text-foreground">{visibleName(data.request?.client.name ?? '')}</strong>{:else}{part.text}{/if}{/each}{/snippet}
			<Input type="hidden" name="request" value={data.request.id} />
			<ApprovalEffects title={t('appr_does_allow')} effects={appEffects(data.request.client.name, t('grant_about', { n: data.request.projects_count }))} />
		</ConsentCard>
	{:else}
		<ConsentUnavailable title={t('grant_unavailable')} message={message ?? ''} homeHref="/projects" homeLabel={t('back_to_projects')} />
	{/if}
	<ApproveLinks user={data.user} home={data.request !== null} />
</PageBody>
